//go:build unit

package write_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// issues is the issue resource on PostgreSQL's compiler, declared with
// fixture.IssueOptions and opts.
func issues(t *testing.T, opts ...quarry.Option) *quarry.Resource[fixture.Issue] {
	t.Helper()
	all := slices.Concat(fixture.NewOptions(fixture.IssueOptions()...), opts)
	r, err := quarry.New[fixture.Issue](fixture.OnPostgres, "tickets", all...)
	require.NoError(t, err)
	return r
}

// codedError is err, which fixture.RequireFieldCode holds to code and
// field, as its *quarryerr.Error.
func codedError(t *testing.T, err error, code quarryerr.Code, field string) *quarryerr.Error {
	t.Helper()
	fixture.RequireFieldCode(t, err, code, field)
	pe, _ := errors.AsType[*quarryerr.Error](err)
	return pe
}

// A create body names its members as a merge patch does, each held to what
// a merge patch of its field takes. A member the client does not write on
// a create is E2091 naming it, one no field has E2076, and a member the
// body must name and leaves out E2090.
func TestParseCreate_HoldsTheBodyToTheCreateSchema(t *testing.T) {
	r := issues(t)
	_, err := r.Table().ParseCreate([]byte(`{"id":"i1","title":"one","kind":"bug","state":"open","note":null}`))
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		body  string
		code  quarryerr.Code
		field string
	}{
		{"a required member left out", `{"id":"i1"}`, quarryerr.CodeRequiredMember, "title"},
		{"the client's key left out", `{"title":"one"}`, quarryerr.CodeRequiredMember, "id"},
		{"a server field", `{"id":"i1","title":"one","secret":"s"}`, quarryerr.CodeMemberNotWritable, "secret"},
		{"a read-only field", `{"id":"i1","title":"one","serial":3}`, quarryerr.CodeMemberNotWritable, "serial"},
		{"the tenant", `{"id":"i1","title":"one","tenant_id":"t2"}`, quarryerr.CodeMemberNotWritable, "tenant_id"},
		{"a lifecycle column", `{"id":"i1","title":"one","created_at":"2026-01-01T00:00:00Z"}`, quarryerr.CodeMemberNotWritable, "created_at"},
		{"the soft-delete column", `{"id":"i1","title":"one","deleted_at":null}`, quarryerr.CodeMemberNotWritable, "deleted_at"},
		{"a member no field has", `{"id":"i1","title":"one","colour":"red"}`, quarryerr.CodePatchFieldNotFound, ""},
		{"a value its field does not take", `{"id":"i1","title":5}`, quarryerr.CodePatchValueInvalid, "title"},
		{"not an object", `["i1"]`, quarryerr.CodeInvalidJSON, ""},
		{"null", `null`, quarryerr.CodeInvalidJSON, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.Table().ParseCreate([]byte(tc.body))
			fixture.RequireFieldCode(t, err, tc.code, tc.field)
		})
	}
}

// A body the decoder refuses, such as one cut short or naming a member
// twice, is E2137, and one that is another JSON value E2086, each under the
// message that says which.
func TestParseCreateAndReplace_SayWhyABodyIsNotRead(t *testing.T) {
	r := issues(t)
	const invalid = "invalid JSON syntax in a %s body"
	const notAnObject = "a %s body is a JSON object"
	for _, tc := range []struct {
		name string
		body string
		want string
		code quarryerr.Code
	}{
		{"cut short", `{"id":"i1","title":"one"`, invalid, quarryerr.CodeBodyMalformed},
		{"a member named twice", `{"id":"i1","title":"one","title":"two"}`, invalid, quarryerr.CodeBodyMalformed},
		{"data after the object", `{"id":"i1","title":"one"} {}`, invalid, quarryerr.CodeBodyMalformed},
		{"an array", `["i1"]`, notAnObject, quarryerr.CodeInvalidJSON},
		{"a string", `"i1"`, notAnObject, quarryerr.CodeInvalidJSON},
		{"null", `null`, notAnObject, quarryerr.CodeInvalidJSON},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.Table().ParseCreate([]byte(tc.body))
			created := codedError(t, err, tc.code, "")
			assert.Equal(t, fmt.Sprintf(tc.want, "create"), created.Message)
			_, err = r.Table().ParseReplace([]byte(tc.body))
			replaced := codedError(t, err, tc.code, "")
			assert.Equal(t, fmt.Sprintf(tc.want, "replace"), replaced.Message)
		})
	}
}

// The key source decides the key's member: a body must name it under
// ClientKeys, may under ClientOrGeneratedKeys, and may not under
// GeneratedKeys or DatabaseKeys.
func TestParseCreate_TheKeySourceDecidesTheKeyMember(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []quarry.Option
	}{
		{"generated", []quarry.Option{quarry.GeneratedKeys(), quarry.WithKeyGenerator(fixture.IssueKeys{})}},
		{"database", []quarry.Option{quarry.DatabaseKeys()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := issues(t, tc.keys...)
			_, err := r.Table().ParseCreate([]byte(`{"title":"one"}`))
			require.NoError(t, err)
			_, err = r.Table().ParseCreate([]byte(`{"id":"i1","title":"one"}`))
			fixture.RequireFieldCode(t, err, quarryerr.CodeMemberNotWritable, "id")
		})
	}
	t.Run("client or generated", func(t *testing.T) {
		r := issues(t, quarry.ClientOrGeneratedKeys(), quarry.WithKeyGenerator(fixture.IssueKeys{}))
		_, err := r.Table().ParseCreate([]byte(`{"title":"one"}`))
		require.NoError(t, err, "the KeyGenerator's key")
		_, err = r.Table().ParseCreate([]byte(`{"id":"i1","title":"one"}`))
		require.NoError(t, err, "the body's key")
		_, err = r.Table().ParseCreate([]byte(`{"id":"..","title":"one"}`))
		fixture.RequireFieldCode(t, err, quarryerr.CodePatchValueInvalid, "id")
	})
}

// countedKeys numbers the keys it makes from one, counting the calls.
type countedKeys struct{ n int }

func (k *countedKeys) NewKey(context.Context) (quarry.Key, error) {
	k.n++
	key := quarry.Key{fmt.Sprintf("auto-%d", k.n)}
	return key, nil
}

// pairKeys makes the two-column keys of stock rows, the same each call.
type pairKeys struct{}

func (pairKeys) NewKey(context.Context) (quarry.Key, error) {
	key := quarry.Key{"w0", "made"}
	return key, nil
}

// Under ClientOrGeneratedKeys a row's key is its body's, or the
// KeyGenerator's for a body that names none, one batch mixing both, and a
// body names the whole key or none of it. Two rows naming one key are the
// request's E2097, a generated key equal to a named one the server's
// error. The server's own create takes the key its row holds, or the
// generator's for a row whose key is its zero value.
func TestPlanCreate_TakesTheKeyANamedRowGivesOrTheGenerators(t *testing.T) {
	ctx := t.Context()
	t1 := quarry.Scope{Tenant: "t1"}
	keys := &countedKeys{}
	r := issues(t, quarry.ClientOrGeneratedKeys(), quarry.WithKeyGenerator(keys))
	// build is the keys of the rows rows' insert writes, in order: the
	// PostgreSQL insert binds its rows as one JSON array.
	build := func(t *testing.T, r *quarry.Resource[fixture.Issue], rows []*quarry.CreateRequest) []string {
		t.Helper()
		plan, err := quarryplan.Create(ctx, r.Table(), rows, t1)
		require.NoError(t, err)
		require.Len(t, plan.Inserts, 1)
		args := plan.Inserts[0].Args
		require.Len(t, args, 1, "the rows as one JSON array")
		text, ok := args[0].(string)
		require.True(t, ok, "%T", args[0])
		var inserted []struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal([]byte(text), &inserted))
		ids := make([]string, 0, len(inserted))
		for _, row := range inserted {
			ids = append(ids, row.ID)
		}
		return ids
	}

	rows, err := r.Table().ParseCreateBatch([]byte(`[{"title":"one"},{"id":"named","title":"two"},{"title":"three"}]`))
	require.NoError(t, err)
	assert.Equal(t, []string{"auto-1", "named", "auto-2"}, build(t, r, rows), "the rows' keys in order")
	assert.Equal(t, 2, keys.n, "a key for each row that names none")

	dup, err := r.Table().ParseCreateBatch([]byte(`[{"id":"x","title":"one"},{"title":"two"},{"id":"x","title":"three"}]`))
	require.NoError(t, err)
	_, err = quarryplan.Create(ctx, r.Table(), dup, t1)
	pe := codedError(t, err, quarryerr.CodeDuplicateBatchRows, "")
	assert.Equal(t, []int{0, 2}, pe.Details[quarryerr.DetailRows])

	clashing := issues(t, quarry.ClientOrGeneratedKeys(), quarry.WithKeyGenerator(fixture.IssueKeys{}))
	clash, err := clashing.Table().ParseCreateBatch([]byte(`[{"id":"t-1","title":"one"},{"title":"two"}]`))
	require.NoError(t, err)
	_, err = quarryplan.Create(ctx, clashing.Table(), clash, t1)
	require.ErrorContains(t, err, "KeyGenerator gave create row 1 the key create row 0 names")
	_, isParse := errors.AsType[*quarryerr.Error](err)
	assert.False(t, isParse, "the server's error, not the request's")

	made := keys.n
	zero, err := r.ServerCreate(fixture.Issue{Title: "server", State: "open"})
	require.NoError(t, err)
	build(t, r, []*quarry.CreateRequest{zero})
	assert.Equal(t, made+1, keys.n, "a zero key is the generator's")
	held, err := r.ServerCreate(fixture.Issue{ID: "kept", Title: "server", State: "open"})
	require.NoError(t, err)
	assert.Equal(t, []string{"kept"}, build(t, r, []*quarry.CreateRequest{held}))
	assert.Equal(t, made+1, keys.n, "a key the row holds is its own")

	stock, err := quarry.New[fixture.StockRow](fixture.OnPostgres, "stock_rows", quarry.PrimaryKey("warehouse_id", "sku"),
		quarry.TenantColumn("tenant_id"), quarry.ClientOrGeneratedKeys(), quarry.WithKeyGenerator(pairKeys{}),
		quarry.Unique("stock_sku", "sku"))
	require.NoError(t, err)
	unnamed, err := stock.Table().ParseCreate([]byte(`{"qty":1}`))
	require.NoError(t, err)
	_, err = quarryplan.Create(ctx, stock.Table(), []*quarry.CreateRequest{unnamed}, t1, quarry.OnConflict("stock_sku", quarry.SkipExisting()))
	fixture.RequireFieldCode(t, err, quarryerr.CodeConflictTargetUnscoped, "")
	_, err = stock.Table().ParseCreate([]byte(`{"warehouse_id":"w1","sku":"a","qty":1}`))
	require.NoError(t, err)
	_, err = stock.Table().ParseCreate([]byte(`{"warehouse_id":"w1","qty":1}`))
	fixture.RequireFieldCode(t, err, quarryerr.CodeRequiredMember, "sku")
	_, err = stock.Table().ServerCreateMap(map[string]any{"sku": "a", "qty": 1})
	fixture.RequireFieldCode(t, err, quarryerr.CodeRequiredMember, "warehouse_id")
}

// A client's create names only keys an item path carries: URL parsing
// drops a "", "." or ".." segment from a path, so a create naming one is
// E2077 on its member, in a batch with its row's index. Other texts are
// keys like any other, and the server's own create names any key.
func TestParseCreate_RefusesAKeyNoItemPathCarries(t *testing.T) {
	r := issues(t)
	body := func(id string) []byte {
		b := []byte(`{"id":` + strconv.Quote(id) + `,"title":"one"}`)
		return b
	}
	for _, id := range []string{"", ".", ".."} {
		_, err := r.Table().ParseCreate(body(id))
		pe := codedError(t, err, quarryerr.CodePatchValueInvalid, "id")
		assert.Equal(t, "/id", pe.Path, "%q", id)
		assert.Nil(t, pe.Index, "%q", id)
	}
	for _, id := range []string{"...", " ", "a/b", ".a"} {
		_, err := r.Table().ParseCreate(body(id))
		require.NoError(t, err, "%q", id)
	}
	_, err := r.Table().ParseCreateBatch([]byte(`[{"id":"a","title":"one"},{"id":"..","title":"two"}]`))
	pe := codedError(t, err, quarryerr.CodePatchValueInvalid, "id")
	require.NotNil(t, pe.Index)
	assert.Equal(t, 1, *pe.Index, "the batch row")
	_, err = r.Table().ServerCreateMap(map[string]any{"id": "", "title": "server"})
	require.NoError(t, err, "the server's own create")
}

// A create batch is a JSON array of create bodies, each refused as one
// body is with its index; one more element than MaxRows is E2096, which
// also matches ErrTooManyRows.
func TestParseCreateBatch_RefusesARowWithItsIndex(t *testing.T) {
	r := issues(t, quarry.WriteLimits(quarry.Limits{MaxRows: 2}))
	rows, err := r.Table().ParseCreateBatch([]byte(` [{"id":"a","title":"one"}, {"id":"b","title":"two"}] `))
	require.NoError(t, err)
	assert.Len(t, rows, 2)
	none, err := r.Table().ParseCreateBatch([]byte(`[]`))
	require.NoError(t, err)
	assert.Empty(t, none)

	_, err = r.Table().ParseCreateBatch([]byte(`[{"id":"a","title":"one"},{"id":"b"}]`))
	pe := codedError(t, err, quarryerr.CodeRequiredMember, "title")
	require.NotNil(t, pe.Index)
	assert.Equal(t, 1, *pe.Index)

	_, err = r.Table().ParseCreateBatch([]byte(`[{"id":"a","title":"one"},{"id":"b","title":"two"},{"id":"c","title":"three"}]`))
	pe = codedError(t, err, quarryerr.CodeTooManyCreateRows, "")
	require.NotNil(t, pe.Index)
	assert.Equal(t, 2, *pe.Index, "the first row past the bound")
	require.ErrorIs(t, err, quarry.ErrTooManyRows)

	for _, tc := range []struct {
		name, body string
		code       quarryerr.Code
	}{
		{"an object", `{"id":"a","title":"one"}`, quarryerr.CodeInvalidJSON},
		{"an element no body", `[{"id":"a","title":"one"},3]`, quarryerr.CodeInvalidJSON},
		{"an object cut short", `{"id":"a"`, quarryerr.CodeBodyMalformed},
		{"data after it", `[] []`, quarryerr.CodeBodyMalformed},
		{"unterminated", `[{"id":"a","title":"one"}`, quarryerr.CodeBodyMalformed},
		{"a member named twice", `[{"id":"a","id":"b","title":"one"}]`, quarryerr.CodeBodyMalformed},
		{"nothing", ``, quarryerr.CodeBodyMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.Table().ParseCreateBatch([]byte(tc.body))
			fixture.RequireFieldCode(t, err, tc.code, "")
		})
	}
}

// A create request's body is one row's create body or a batch, as its
// first token says, and only JSON.
func TestParseCreateRequest_ReadsARowOrABatch(t *testing.T) {
	r := issues(t)
	rows, err := r.Table().ParseCreateRequest("application/json; charset=utf-8", strings.NewReader(`{"id":"a","title":"one"}`))
	require.NoError(t, err)
	assert.Len(t, rows, 1)
	rows, err = r.Table().ParseCreateRequest("application/json", strings.NewReader("\n [{\"id\":\"a\",\"title\":\"one\"},{\"id\":\"b\",\"title\":\"two\"}]"))
	require.NoError(t, err)
	assert.Len(t, rows, 2)

	_, err = r.Table().ParseCreateRequest("text/plain", strings.NewReader(`{"id":"a","title":"one"}`))
	pe := codedError(t, err, quarryerr.CodeUnsupportedMediaType, "")
	assert.Equal(t, []string{"application/json"}, pe.Details[quarryerr.DetailAccept])
}

// The server's create writes what a create body writes and the fields only
// the server writes, each value held to what its field takes; a member no
// write sets is E2091, and one the create must name E2090 as in a body.
func TestServerCreate_WritesTheServersFields(t *testing.T) {
	r := issues(t)
	_, err := r.ServerCreate(fixture.Issue{ID: "i1", Title: "one", State: "open", Secret: "s"})
	require.NoError(t, err)
	_, err = r.ServerCreate(fixture.Issue{ID: "i1", Title: "one", State: "lost"})
	fixture.RequireFieldCode(t, err, quarryerr.CodePatchValueInvalid, "state")

	_, err = r.Table().ServerCreateMap(map[string]any{"id": "i1", "title": "one", "secret": "s"})
	require.NoError(t, err)
	_, err = r.Table().ServerCreateMap(map[string]any{"id": "i1", "title": "one", "serial": 3})
	fixture.RequireFieldCode(t, err, quarryerr.CodeMemberNotWritable, "serial")
	_, err = r.Table().ServerCreateMap(map[string]any{"id": "i1", "secret": "s"})
	fixture.RequireFieldCode(t, err, quarryerr.CodeRequiredMember, "title")
}

// memberProfile is a typed document whose members a create defaults and
// requires.
type memberProfile struct {
	Name   string `json:"name" required:"create"`
	Status string `json:"status" default:"draft" default_on:"create"`
}

// memberRow holds a typed document, a quoted integer, a timestamp and a
// field only the server writes.
type memberRow struct {
	ID      string        `json:"id"           db:"id"      quarry:"filter"`
	Count   int64         `json:"count,string" db:"count"   quarry:"patch"`
	Due     *time.Time    `json:"due"          db:"due"     quarry:"patch"`
	Profile memberProfile `json:"profile"      db:"profile" quarry:"patch"`
	Secret  string        `json:"secret"       db:"secret"  quarry:"server"`
}

// A request's Members are what its write writes, as the row's JSON holds
// them: a typed document resolved for the write, and a scalar normalized
// from any spelling the parse reads, a quoted number a JSON string, so they
// decode into the row's type where the body does not. A server's create
// gives its Go values in the same form. A replace's Members carry a member
// it holds to the stored row as the body gave it, and leave out a member
// it resets.
func TestMembers_AreWhatTheWriteWritesAsTheRowsJSONHoldsIt(t *testing.T) {
	r, err := quarry.New[memberRow](fixture.OnPostgres, "member_rows", quarry.ClientKeys(), quarry.ColumnType("profile", core.SQLJSONB))
	require.NoError(t, err)
	due := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)

	body := []byte(`{"id":"a","count":"1e3","due":"2026-03-01T10:00:00+02:00","profile":{"name":"n"}}`)
	var row memberRow
	require.Error(t, json.Unmarshal(body, &row), "encoding/json reads no quoted 1e3, which the create takes")
	req, err := r.Table().ParseCreate(body)
	require.NoError(t, err)
	members, err := req.Members()
	require.NoError(t, err)
	var written map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(members, &written))
	assert.JSONEq(t, `"1000"`, string(written["count"]))
	assert.JSONEq(t, `{"name":"n","status":"draft"}`, string(written["profile"]))
	assert.NotContains(t, written, "secret", "a member the body leaves out")
	row = memberRow{}
	require.NoError(t, json.Unmarshal(members, &row))
	assert.Equal(t, int64(1000), row.Count)
	require.NotNil(t, row.Due)
	assert.True(t, due.Equal(*row.Due), "%v", row.Due)

	reqs, err := r.Table().ParseCreateBatch([]byte(`[{"id":"b","count":"2","profile":{"name":"m","status":"set"}}]`))
	require.NoError(t, err)
	members, err = reqs[0].Members()
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"b","count":"2","profile":{"name":"m","status":"set"}}`, string(members))

	made, err := r.Table().ServerCreateMap(map[string]any{"id": "c", "count": int64(7), "profile": memberProfile{Name: "n"}, "secret": "s"})
	require.NoError(t, err)
	members, err = made.Members()
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"c","count":"7","profile":{"name":"n","status":""},"secret":"s"}`, string(members),
		"a Go value takes no default")

	replace, err := r.Table().ParseReplace([]byte(`{"id":"a","count":"5.0","profile":{"name":"n"}}`))
	require.NoError(t, err)
	members, err = replace.Members()
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"a","count":"5","profile":{"name":"n","status":""}}`, string(members),
		"the key as given, and no due, which the replace resets")
	replaced, err := r.ServerReplace(memberRow{Count: 5, Profile: memberProfile{Name: "n"}, Secret: "s"})
	require.NoError(t, err)
	members, err = replaced.Members()
	require.NoError(t, err)
	assert.JSONEq(t, `{"count":"5","due":null,"profile":{"name":"n","status":""},"secret":"s"}`, string(members))
	mapped, err := r.Table().ServerReplaceMap(map[string]any{"id": "a", "count": "5.0", "profile": map[string]any{"name": "n"}, "secret": "s"})
	require.NoError(t, err)
	members, err = mapped.Members()
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"a","count":"5","profile":{"name":"n","status":""},"secret":"s"}`, string(members),
		"the members it names, as ParseReplace's request gives a body's, and a server member")
}

// A create of no rows makes nothing and reaches no database: its result
// holds no rows as an empty slice, as a create's result always holds its
// rows, never nil.
func TestCreate_OfNoRowsHoldsAnEmptyResult(t *testing.T) {
	r := issues(t)
	for _, tt := range []struct {
		name string
		rows []*quarry.CreateRequest
	}{
		{"nil", nil},
		{"empty", []*quarry.CreateRequest{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := r.Create(t.Context(), tt.rows, quarry.Scope{Tenant: "t1"})
			require.NoError(t, err)
			assert.NotNil(t, res.Created)
			assert.Empty(t, res.Created)
		})
	}
}

// A create is refused before any statement is compiled: another resource's
// request, a scope that widens past the tenant's live rows or names no
// tenant, more rows than MaxRows, and two rows of one key or one declared
// unique constraint's values. A KeyGenerator that gives two rows one key is
// the server's error.
func TestPlanCreate_RefusesBeforeAnyStatement(t *testing.T) {
	ctx := t.Context()
	t1 := quarry.Scope{Tenant: "t1"}
	r := issues(t, quarry.Unique("tickets_title", "title"), quarry.Unique("tickets_note", "note"), quarry.WriteLimits(quarry.Limits{MaxRows: 3}))
	parse := func(t *testing.T, r *quarry.Resource[fixture.Issue], body string) []*quarry.CreateRequest {
		t.Helper()
		rows, err := r.Table().ParseCreateBatch([]byte(body))
		require.NoError(t, err)
		return rows
	}
	two := parse(t, r, `[{"id":"a","title":"one"},{"id":"b","title":"two"}]`)
	_, err := quarryplan.Create(ctx, r.Table(), two, t1)
	require.NoError(t, err)

	foreign := parse(t, issues(t), `[{"id":"a","title":"one"}]`)
	_, err = quarryplan.Create(ctx, r.Table(), foreign, t1)
	require.ErrorIs(t, err, quarry.ErrForeign)
	_, err = quarryplan.Create(ctx, r.Table(), []*quarry.CreateRequest{nil}, t1)
	require.ErrorIs(t, err, quarry.ErrForeign)

	for name, s := range map[string]quarry.Scope{
		"governance":   {Tenant: "t1", Governance: &filter.PolicyConstraints{}},
		"deleted rows": {Tenant: "t1", IncludeDeleted: true},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := quarryplan.Create(ctx, r.Table(), two, s)
			require.ErrorIs(t, err, quarry.ErrWriteScope)
		})
	}
	_, err = quarryplan.Create(ctx, r.Table(), two, quarry.Scope{})
	require.ErrorIs(t, err, quarry.ErrTenantRequired)

	four := slices.Concat(two, two)
	_, err = quarryplan.Create(ctx, r.Table(), four, t1)
	pe := codedError(t, err, quarryerr.CodeTooManyCreateRows, "")
	require.ErrorIs(t, err, quarry.ErrTooManyRows)
	require.NotNil(t, pe.Index)
	assert.Equal(t, 3, *pe.Index)

	t.Run("one key", func(t *testing.T) {
		_, err := quarryplan.Create(ctx, r.Table(), parse(t, r, `[{"id":"a","title":"one"},{"id":"b","title":"two"},{"id":"a","title":"three"}]`), t1)
		pe := codedError(t, err, quarryerr.CodeDuplicateBatchRows, "")
		assert.Equal(t, []int{0, 2}, pe.Details[quarryerr.DetailRows])
		assert.NotContains(t, pe.Details, quarryerr.DetailConstraint)
		require.NotNil(t, pe.Index)
		assert.Equal(t, 2, *pe.Index)
	})
	t.Run("one unique constraint's values", func(t *testing.T) {
		_, err := quarryplan.Create(ctx, r.Table(), parse(t, r, `[{"id":"a","title":"one"},{"id":"b","title":"one"}]`), t1)
		pe := codedError(t, err, quarryerr.CodeDuplicateBatchRows, "")
		assert.Equal(t, []int{0, 1}, pe.Details[quarryerr.DetailRows])
		assert.Equal(t, "tickets_title", pe.Details[quarryerr.DetailConstraint])
	})
	t.Run("NULLs are distinct", func(t *testing.T) {
		_, err := quarryplan.Create(ctx, r.Table(), parse(t, r, `[{"id":"a","title":"one","note":null},{"id":"b","title":"two"}]`), t1)
		require.NoError(t, err)
		_, err = quarryplan.Create(ctx, r.Table(), parse(t, r, `[{"id":"a","title":"one","note":"n"},{"id":"b","title":"two","note":"n"}]`), t1)
		pe := codedError(t, err, quarryerr.CodeDuplicateBatchRows, "")
		assert.Equal(t, "tickets_note", pe.Details[quarryerr.DetailConstraint])
	})
	t.Run("a generator's one key", func(t *testing.T) {
		generated := issues(t, quarry.GeneratedKeys(), quarry.WithKeyGenerator(fixture.IssueKeys{}))
		_, err := quarryplan.Create(ctx, generated.Table(), parse(t, generated, `[{"title":"one"},{"title":"two"}]`), t1)
		require.ErrorContains(t, err, "KeyGenerator gave create rows 0 and 1 one key")
		_, isParse := errors.AsType[*quarryerr.Error](err)
		assert.False(t, isParse, "the server's error, not the request's")
	})
}

// steppingClock is a resource clock that moves a second and a nanosecond
// at each reading, and keeps the readings.
type steppingClock struct {
	next     time.Time
	readings []time.Time
}

func (c *steppingClock) now() time.Time {
	at := c.next
	c.next = c.next.Add(time.Second + time.Nanosecond)
	c.readings = append(c.readings, at)
	return at
}

// writeTimes is a KeyGenerator and a DefaultFunc that keep the instant each
// call's context carries (WriteTime), the zero time for none.
type writeTimes struct {
	seen []time.Time
	keys int
}

func (w *writeTimes) read(ctx context.Context) error {
	at, ok := quarry.WriteTime(ctx)
	if !ok {
		err := errors.New("the context belongs to no write")
		return err
	}
	w.seen = append(w.seen, at)
	return nil
}

func (w *writeTimes) NewKey(ctx context.Context) (quarry.Key, error) {
	err := w.read(ctx)
	if err != nil {
		return nil, err
	}
	w.keys++
	key := quarry.Key{fmt.Sprintf("k-%d", w.keys)}
	return key, nil
}

func (w *writeTimes) note(ctx context.Context) (any, error) {
	err := w.read(ctx)
	if err != nil {
		return nil, err
	}
	return "noted", nil
}

// A write reads its clock once, and its KeyGenerator and DefaultFuncs read
// that instant from their context, unrounded: every row of a create, and
// the members a replace resets, at the instant the write stamps. A context
// no write gave carries none.
func TestWriteTime_IsTheInstantTheWriteStamps(t *testing.T) {
	_, ok := quarry.WriteTime(t.Context())
	assert.False(t, ok, "a context no write gave")

	clock := &steppingClock{next: time.Date(2026, 12, 1, 9, 0, 0, 123456789, time.UTC)}
	times := &writeTimes{}
	r := issues(t, quarry.GeneratedKeys(), quarry.GeneratedDefault("note"),
		quarry.WithKeyGenerator(times), quarry.WithDefaultFunc("note", times.note), quarry.WithClock(clock.now))
	t1 := quarry.Scope{Tenant: "t1"}

	rows, err := r.Table().ParseCreateBatch([]byte(`[{"title":"one"},{"title":"two"},{"title":"three"}]`))
	require.NoError(t, err)
	created, err := quarryplan.Create(t.Context(), r.Table(), rows, t1)
	require.NoError(t, err)
	require.NotEmpty(t, clock.readings)
	at := clock.readings[len(clock.readings)-1]
	assert.Len(t, times.seen, 6, "a key and a default for each row")
	for i, seen := range times.seen {
		assert.True(t, at.Equal(seen), "call %d read %v, not the write's %v", i, seen, at)
	}
	require.Len(t, created.Inserts, 1)
	assert.Contains(t, fmt.Sprint(created.Inserts[0].Args), corevalue.FormatTimestamp(at), "the rows' stamps are the instant")

	times.seen = nil
	replace, err := r.Table().ParseReplace([]byte(`{"title":"t","state":"open"}`))
	require.NoError(t, err)
	replaced, err := quarryplan.Replace(t.Context(), r, replace, quarry.Key{"k-1"}, t1)
	require.NoError(t, err)
	at = clock.readings[len(clock.readings)-1]
	require.Len(t, times.seen, 1, "the reset member's default")
	assert.True(t, at.Equal(times.seen[0]), "the replace's instant, not %v", times.seen[0])
	owner, err := replaced.Owner(nil)
	require.NoError(t, err)
	assert.Contains(t, fmt.Sprint(owner.Args), corevalue.FormatTimestamp(at), "the update stamps from the instant")
}

// A request's validators hold a create body as they hold a patch, each
// member an operation, and close over who is asking; the policy's paths
// are judged before them. A refusal names a JSON Patch operation by its
// index, a batch create's row by its own, and a member of one body by its
// path alone, as a parse error does.
func TestPatchOptions_HoldCreatesAndPatchesToTheRequestsValidators(t *testing.T) {
	r := issues(t)
	errClosing := errors.New("only a maintainer closes an issue")
	closer := func(role string) quarry.PatchOption {
		validator := func(op *patch.PatchOperation) error {
			closing := op.Path == "/state" && op.Value == "closed"
			if closing && role != "maintainer" {
				return errClosing
			}
			return nil
		}
		option := quarry.WithPatchValidators(validator)
		return option
	}
	created := []byte(`{"id":"i1","title":"one","state":"closed"}`)
	closed := []byte(`{"state":"closed"}`)

	_, err := r.Table().ParseCreate(created, closer("maintainer"))
	require.NoError(t, err)
	_, err = r.Table().ParseCreate(created, closer("reporter"))
	pe := codedError(t, err, quarryerr.CodePatchValueInvalid, "")
	require.ErrorIs(t, err, errClosing)
	assert.Equal(t, "/state", pe.Path)
	assert.Nil(t, pe.Index, "a body's members are no operations a client counts")
	// The refused member is the row's second operation (id, state, title)
	// and the row the batch's first.
	_, err = r.Table().ParseCreateBatch([]byte(`[{"id":"i1","title":"one","state":"closed"},{"id":"i2","title":"two"}]`), closer("reporter"))
	pe = codedError(t, err, quarryerr.CodePatchValueInvalid, "")
	require.NotNil(t, pe.Index)
	assert.Equal(t, 0, *pe.Index, "the batch row the validator refused")

	_, err = r.Table().ParseMergePatch(closed, closer("maintainer"))
	require.NoError(t, err)
	_, err = r.Table().ParseMergePatch([]byte(`{"note":"n","state":"closed"}`), closer("reporter"))
	require.ErrorIs(t, err, errClosing)
	pe = codedError(t, err, quarryerr.CodePatchValueInvalid, "")
	assert.Nil(t, pe.Index, "a merge patch names a member by its path alone")
	assert.NotContains(t, pe.Message, "index")
	_, err = r.Table().ParsePatch([]byte(`[{"op":"replace","path":"/title","value":"t"},{"op":"replace","path":"/state","value":"closed"}]`), closer("reporter"))
	pe = codedError(t, err, quarryerr.CodePatchValueInvalid, "")
	require.NotNil(t, pe.Index)
	assert.Equal(t, 1, *pe.Index, "the JSON Patch operation the validator refused")

	forbidState := quarry.WithPatchConstraints(mustPolicy(t, patch.ForbidPaths("/state")))
	_, err = r.Table().ParseMergePatch(closed, forbidState, closer("maintainer"))
	pe = codedError(t, err, quarryerr.CodePatchPolicyForbidden, "")
	assert.Nil(t, pe.Index, "the policy names a merge patch's member by its path alone")
	_, err = r.Table().ParseMergePatch([]byte(`{"title":"renamed"}`), forbidState, closer("reporter"))
	require.NoError(t, err, "a path the policy admits and no validator refuses")

	_, err = r.Table().ParseMergePatch(closed, quarry.WithPatchValidators(nil))
	require.ErrorContains(t, err, "request validator 0 is nil")
}
