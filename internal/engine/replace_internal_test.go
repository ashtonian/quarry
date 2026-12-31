//go:build unit

package engine_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/alloctest"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/quarryerr"
)

// A held member carries the stored value when its column would compare
// the two equal, whatever the JSON spelling a client sends it back in.
func TestSameStoredValue_ComparesAsTheColumnDoes(t *testing.T) {
	typeOf := func(v any) core.TypeInfo {
		info := core.TypeOf(reflect.TypeOf(v))
		return info
	}
	for _, tc := range []struct {
		name         string
		t            core.TypeInfo
		stored, sent string
		same         bool
	}{
		{"text, as stored", typeOf(""), `"a"`, `"a"`, true},
		{"text, escaped", typeOf(""), `"A"`, `"A"`, true},
		{"text, in another case", typeOf(""), `"a"`, `"A"`, false},
		{"a boolean", typeOf(false), `true`, `true`, true},
		{"another boolean", typeOf(false), `true`, `false`, false},
		{"an integer, as stored", typeOf(int64(0)), `5`, `5`, true},
		{"an integer with a fraction of zero", typeOf(int64(0)), `5`, `5.0`, true},
		{"an integer in an exponent", typeOf(int64(0)), `5`, `50e-1`, true},
		{"an integer past a float's precision", typeOf(int64(0)), `9007199254740993`, `9007199254740992`, false},
		{"an integer spelled as a string", typeOf(int64(0)), `"5"`, `5`, true},
		{"an integer as text that is no number", typeOf(int64(0)), `5`, `"5/1"`, false},
		{"another integer", typeOf(int64(0)), `5`, `6`, false},
		{"a float with a fraction of zero", typeOf(float64(0)), `1`, `1.0`, true},
		{"a float in an exponent", typeOf(float64(0)), `150`, `1.5e2`, true},
		{"another float", typeOf(float64(0)), `1.5`, `1.25`, false},
		{"a number for text", typeOf(""), `"5"`, `5`, false},
		{"a decimal at another scale", typeOf(decimal.Decimal{}), `"1.50"`, `"1.5"`, true},
		{"a UUID in upper case", typeOf(uuid.UUID{}), `"0b5d0c4e-1a2b-4c3d-8e9f-0a1b2c3d4e5f"`, `"0B5D0C4E-1A2B-4C3D-8E9F-0A1B2C3D4E5F"`, true},
		{"another UUID", typeOf(uuid.UUID{}), `"0b5d0c4e-1a2b-4c3d-8e9f-0a1b2c3d4e5f"`, `"1b5d0c4e-1a2b-4c3d-8e9f-0a1b2c3d4e5f"`, false},
		{"a timestamp in another offset", typeOf(time.Time{}), `"2026-11-20T09:00:00Z"`, `"2026-11-20T10:00:00+01:00"`, true},
		{"another instant", typeOf(time.Time{}), `"2026-11-20T09:00:00Z"`, `"2026-11-20T09:00:01Z"`, false},
		{"a timestamp that is none", typeOf(time.Time{}), `"2026-11-20T09:00:00Z"`, `"yesterday"`, false},
		{"a document with its members in another order", typeOf(map[string]any{}), `{"a":1,"b":[true,null]}`, `{ "b": [true, null], "a": 1 }`, true},
		{"a document with a number at another scale", typeOf(map[string]any{}), `{"a":1}`, `{"a":1.0}`, true},
		{"another document", typeOf(map[string]any{}), `{"a":1}`, `{"a":2}`, false},
		{"an array of UUIDs in upper case", typeOf([]uuid.UUID{}), `["0b5d0c4e-1a2b-4c3d-8e9f-0a1b2c3d4e5f"]`, `["0B5D0C4E-1A2B-4C3D-8E9F-0A1B2C3D4E5F"]`, true},
		{"an array in another order", typeOf([]string{}), `["a","b"]`, `["b","a"]`, false},
		{"null for a value", typeOf(""), `"a"`, `null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			same, err := engine.SameStoredValue(tc.t, []byte(tc.stored), []byte(tc.sent))
			require.NoError(t, err)
			assert.Equal(t, tc.same, same)
		})
	}
}

// A sent number's exponent costs its spelling, not its digits.
func TestSameStoredValue_ComparesALargeExponentInItsLength(t *testing.T) {
	for _, tc := range []struct {
		name   string
		t      core.TypeInfo
		stored string
	}{
		{"an integer", core.TypeOf(reflect.TypeFor[int64]()), `5`},
		{"a float", core.TypeOf(reflect.TypeFor[float64]()), `5`},
		{"a decimal", core.TypeOf(reflect.TypeFor[decimal.Decimal]()), `"5"`},
		{"a document", core.TypeOf(reflect.TypeFor[map[string]any]()), `{"n":5}`},
	} {
		for _, sent := range []string{`1e999999`, `"1e999999"`, `-1e999999`, `1e-999999`, `{"n":1e999999}`} {
			t.Run(tc.name+", "+sent, func(t *testing.T) {
				var same bool
				var err error
				allocated := alloctest.Bytes(func() { same, err = engine.SameStoredValue(tc.t, []byte(tc.stored), []byte(sent)) })

				require.NoError(t, err)
				assert.False(t, same)
				assert.Less(t, allocated, uint64(32<<10))
			})
		}
	}
}

// A stored value that is no JSON is the provider's defect, not the
// request's: it fails the comparison rather than refusing the body.
func TestSameStoredValue_RefusesAStoredValueThatIsNoJSON(t *testing.T) {
	_, err := engine.SameStoredValue(core.TypeOf(reflect.TypeFor[string]()), []byte(`{`), []byte(`"a"`))
	require.Error(t, err)
}

// ledger is a row whose entries its patches append to and nothing else
// writes (patch_ops), so no create or replace body writes them.
type ledger struct {
	ID      string   `json:"id"      db:"id"`
	Name    string   `json:"name"    db:"name"    quarry:"filter,patch"`
	Entries []string `json:"entries" db:"entries" quarry:"filter,patch" patch_ops:"array_append"`
}

// requiredLedger is a ledger whose entries a body must name and none may.
type requiredLedger struct {
	ID      string   `json:"id"      db:"id"`
	Entries []string `json:"entries" db:"entries" quarry:"patch" required:"create,replace" patch_ops:"array_append"`
}

// A member whose operations allow no replace is written by the patches
// that may and by no body: a create naming it is E2091; a replace holds
// it, carried as read or left out and kept; the server's create and
// replace leave it as stored. The schema document says so: the create
// refuses it, the replace holds it and the update alone writes its field.
// A field a body must name that none may is refused when it is declared.
func TestBodies_LeaveAMemberOnlyItsPatchesWrite(t *testing.T) {
	ctx := t.Context()
	p := newTestProvider(t, sqlexec.Config{Name: "postgres", Dialect: filtersql.Postgres(filtersql.PostgresConfig{})})
	r, err := quarry.New[ledger](p, "ledgers", quarry.ClientKeys())
	require.NoError(t, err)
	refusedAs := func(t *testing.T, err error, code quarryerr.Code, field string) {
		t.Helper()
		pe, ok := errors.AsType[*quarryerr.Error](err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, code.String(), pe.Code, pe.Message)
		assert.Equal(t, field, pe.Details[quarryerr.DetailField])
	}
	writtenPaths := func(t *testing.T, req *quarry.ReplaceRequest) []string {
		t.Helper()
		composed, err := engine.ComposeReplace(ctx, engine.Of(r.Table()).Core, (*engine.ReplaceRequest)(req))
		require.NoError(t, err)
		var paths []string
		for _, op := range composed.Operations() {
			paths = append(paths, op.Path)
		}
		return paths
	}

	_, err = r.Table().ParseCreate([]byte(`{"id":"l1","name":"a"}`))
	require.NoError(t, err)
	_, err = r.Table().ParseCreate([]byte(`{"id":"l1","name":"a","entries":["e"]}`))
	refusedAs(t, err, quarryerr.CodeMemberNotWritable, "entries")
	_, err = r.ServerCreate(ledger{ID: "l1", Name: "a", Entries: []string{"e"}})
	require.NoError(t, err)
	_, err = r.Table().ServerCreateMap(map[string]any{"id": "l1", "name": "a", "entries": []any{"e"}})
	refusedAs(t, err, quarryerr.CodeMemberNotWritable, "entries")

	for _, body := range []string{`{"name":"a"}`, `{"id":"l1","name":"a","entries":["e"]}`} {
		req, err := r.Table().ParseReplace([]byte(body))
		require.NoError(t, err, body)
		assert.Equal(t, []string{"/name"}, writtenPaths(t, req), body)
	}
	server, err := r.ServerReplace(ledger{Name: "b", Entries: []string{"e"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"/name"}, writtenPaths(t, server))
	_, err = r.Table().ParsePatch([]byte(`[{"op":"array_append","path":"/entries","value":"e"}]`))
	require.NoError(t, err)

	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, r))
	doc := reg.SchemaFor("ledgers")
	require.NotNil(t, doc.Create)
	require.NotNil(t, doc.Replace)
	assert.Equal(t, []string{"entries"}, doc.Create.Refused)
	assert.NotContains(t, doc.Create.Fields, "entries")
	assert.Equal(t, []string{"entries", "id"}, doc.Replace.Held)
	assert.NotContains(t, doc.Replace.Fields, "entries")
	assert.Equal(t, []string{"update"}, doc.Filter.Fields["entries"].Writable)

	_, err = quarry.New[requiredLedger](p, "required_ledgers")
	require.ErrorContains(t, err, "path /entries is required on create, but its operations [array_append] allow no replace, so no create body can write it")
}

// escapedNames are required members whose keys sort apart from their
// names: "a/b" is key /a~1b, after /ab.
type escapedNames struct {
	ID    string `json:"id"  db:"id"`
	AB    string `json:"ab"  db:"ab"  quarry:"patch" required:"create,replace"`
	ASlab string `json:"a/b" db:"a_b" quarry:"patch" required:"create,replace"`
}

// A create and a replace that leave out required members name the first
// by member name, as the clients' validators do, not by its key's order.
func TestBodies_NameTheFirstMissingMemberByName(t *testing.T) {
	p := newTestProvider(t, sqlexec.Config{Name: "postgres", Dialect: filtersql.Postgres(filtersql.PostgresConfig{})})
	r, err := quarry.New[escapedNames](p, "escaped", quarry.ClientKeys())
	require.NoError(t, err)
	_, err = r.Table().ParseCreate([]byte(`{"id":"e1"}`))
	pe, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, quarryerr.CodeRequiredMember.String(), pe.Code)
	assert.Equal(t, "a/b", pe.Details[quarryerr.DetailField])
	_, err = r.Table().ParseReplace([]byte(`{}`))
	pe, ok = errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, quarryerr.CodeRequiredMember.String(), pe.Code)
	assert.Equal(t, "a/b", pe.Details[quarryerr.DetailField])
}
