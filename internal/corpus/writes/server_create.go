//go:build integration

package writes

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/quarryerr"
)

// serverDoc is a row of sc_docs: a required member, optional ones with a
// default and without, a document, and one only the server writes.
type serverDoc struct {
	ID       string         `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string         `json:"tenant_id" db:"tenant_id"`
	Name     string         `json:"name"      db:"name"      quarry:"filter,patch" required:"create"`
	State    *string        `json:"state"     db:"state"     quarry:"filter,patch"`
	Rank     int64          `json:"rank"      db:"rank"      quarry:"patch"`
	Spec     map[string]any `json:"spec"      db:"spec"      quarry:"patch"`
	Secret   *string        `json:"secret"    db:"secret"    quarry:"server"`
	Tags     []string       `json:"tags"      db:"-"         quarry:"filter,patch" relation:"sc_doc_tags,doc_id,tag_id,id,tenant_id" indexed:"true"`
}

// newServerDoc is the create struct of serverDoc as a generated Go client
// declares it (docs/guides/generate-a-go-sdk.md), with the server's field.
type newServerDoc struct {
	ID     string                          `json:"id"`
	Name   string                          `json:"name"`
	State  client.Nullable[string]         `json:"state,omitzero"`
	Rank   client.Nullable[int64]          `json:"rank,omitzero"`
	Spec   client.Nullable[map[string]any] `json:"spec,omitzero"`
	Secret client.Nullable[string]         `json:"secret,omitzero"`
	Tags   client.Nullable[[]string]       `json:"tags,omitzero"`
}

type serverDocFixture struct {
	db   *sql.DB
	docs *quarry.Resource[serverDoc]
}

func openServerDocs(t *testing.T, b kit.SQLBackend) serverDocFixture {
	t.Helper()
	p, db := b.Open(t)
	b.Create(t, db, kit.SQLTable{Name: "sc_docs", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[string]("tenant_id").Required(), kit.Column[string]("name").Required(), kit.Column[string]("state"),
		kit.Column[int64]("rank").Required(), kit.Column[map[string]any]("spec"), kit.Column[string]("secret"),
	}})
	b.Create(t, db, kit.SQLTable{Name: "sc_doc_tags", Key: []string{"doc_id", "tag_id", "tenant_id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("doc_id").Required(), kit.Column[string]("tag_id").Required(), kit.Column[string]("tenant_id").Required(),
	}})
	docs, err := quarry.New[serverDoc](p, "sc_docs", quarry.TenantColumn("tenant_id"), quarry.ClientKeys(), quarry.Default("state", "open"), quarry.Default("rank", int64(5)))
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	f := serverDocFixture{db: db, docs: docs}
	return f
}

// serverCreateFromAStruct: a create the server makes of a struct of its own
// stores what ServerCreateMap stores of the same members: an absent one its
// default, a null NULL, a value the value, the server's field and the
// memberships among them.
func serverCreateFromAStruct(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openServerDocs(t, b)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		spec := map[string]any{"a": json.Number("1"), "b": nil, "c": map[string]any{}}
		for _, tt := range []struct {
			name    string
			doc     any
			members map[string]any
			want    serverDoc
		}{
			{"absent members", newServerDoc{Name: "n"}, map[string]any{"name": "n"},
				serverDoc{Name: "n", State: new("open"), Rank: 5}},
			{"null members", newServerDoc{Name: "n", State: client.Null[string](), Spec: client.Null[map[string]any](), Secret: client.Null[string]()},
				map[string]any{"name": "n", "state": nil, "spec": nil, "secret": nil},
				// A map field's null is the empty map, as ParseCreate stores it.
				serverDoc{Name: "n", Rank: 5, Spec: map[string]any{}}},
			{"set members", newServerDoc{Name: "", State: client.Set(""), Rank: client.Set(int64(0)), Spec: client.Set(spec), Secret: client.Set("s"), Tags: client.Set([]string{"red", "blue"})},
				map[string]any{"name": "", "state": "", "rank": int64(0), "spec": spec, "secret": "s", "tags": []string{"red", "blue"}},
				serverDoc{State: new(""), Spec: spec, Secret: new("s")}},
			{"a pointer to a struct", &newServerDoc{Name: "n", Rank: client.Set(int64(9007199254740993))}, map[string]any{"name": "n", "rank": int64(9007199254740993)},
				serverDoc{Name: "n", State: new("open"), Rank: 9007199254740993}},
			{"omitempty", struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				State string `json:"state,omitempty"`
			}{Name: "n"}, map[string]any{"name": "n"}, serverDoc{Name: "n", State: new("open"), Rank: 5}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				fromStruct, err := f.docs.Table().ServerCreateStruct(withID(t, tt.doc, tt.name+" struct"))
				require.NoError(t, err)
				tt.members["id"] = tt.name + " map"
				fromMap, err := f.docs.Table().ServerCreateMap(tt.members)
				require.NoError(t, err)
				res, err := f.docs.Create(t.Context(), []*quarry.CreateRequest{fromStruct, fromMap}, t1)
				require.NoError(t, err)
				require.Len(t, res.Created, 2)
				for i, id := range []string{tt.name + " struct", tt.name + " map"} {
					want := tt.want
					want.ID, want.TenantID = id, "t1"
					assert.Equal(t, want, res.Created[i])
				}
			})
		}

		tagged, err := f.docs.Table().ParseList(url.Values{"filter": {`{"tags":{"$eq":"red"}}`}})
		require.NoError(t, err)
		page, err := f.docs.List(ctx, tagged, t1)
		require.NoError(t, err)
		assert.Len(t, page.Items, 2, "each create writes its memberships")
	})
}

// withID is doc with its ID member set.
func withID(t *testing.T, doc any, id string) any {
	t.Helper()
	switch made := doc.(type) {
	case newServerDoc:
		made.ID = id
		return made
	case *newServerDoc:
		made.ID = id
		return made
	}
	made, ok := doc.(struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		State string `json:"state,omitempty"`
	})
	require.True(t, ok)
	made.ID = id
	return made
}

// serverCreateStructRefusesWhatTheMapDoes: a struct whose members
// ServerCreateMap refuses is refused with its code and path, and a value that
// is no struct, or does not encode, is an error of the server's own.
func serverCreateStructRefusesWhatTheMapDoes(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openServerDocs(t, b)
		table := f.docs.Table()
		for _, tt := range []struct {
			name    string
			doc     any
			members map[string]any
			code    quarryerr.Code
		}{
			{"a required member left out", struct {
				ID string `json:"id"`
			}{"a"}, map[string]any{"id": "a"}, quarryerr.CodeRequiredMember},
			{"the key left out", struct {
				Name string `json:"name"`
			}{"n"}, map[string]any{"name": "n"}, quarryerr.CodeRequiredMember},
			{"a member no write sets", struct {
				ID     string `json:"id"`
				Name   string `json:"name"`
				Tenant string `json:"tenant_id"`
			}{"a", "n", "t2"}, map[string]any{"id": "a", "name": "n", "tenant_id": "t2"}, quarryerr.CodeMemberNotWritable},
			{"a member no field has", struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Other string `json:"other"`
			}{"a", "n", "x"}, map[string]any{"id": "a", "name": "n", "other": "x"}, quarryerr.CodePatchFieldNotFound},
			{"a value of another type", struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Rank string `json:"rank"`
			}{"a", "n", "high"}, map[string]any{"id": "a", "name": "n", "rank": "high"}, quarryerr.CodePatchValueInvalid},
		} {
			t.Run(tt.name, func(t *testing.T) {
				_, structErr := table.ServerCreateStruct(tt.doc)
				require.ErrorIs(t, structErr, tt.code)
				_, mapErr := table.ServerCreateMap(tt.members)
				require.ErrorIs(t, mapErr, tt.code)
				assert.Equal(t, mapErr.Error(), structErr.Error())
			})
		}

		notUTF8 := string([]byte{'a', 0xff})
		for _, tt := range []struct {
			name string
			doc  any
		}{
			{"nil", nil},
			{"a nil pointer", (*newServerDoc)(nil)},
			{"a map", map[string]any{"id": "a", "name": "n"}},
			{"a member with no JSON form", struct {
				ID func() `json:"id"`
			}{func() {}}},
			{"text that is not UTF-8", newServerDoc{ID: "a", Name: notUTF8}},
			{"optional text that is not UTF-8", newServerDoc{ID: "a", Name: "n", State: client.Set(notUTF8)}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				_, err := table.ServerCreateStruct(tt.doc)
				require.Error(t, err)
				_, coded := errors.AsType[*quarryerr.Error](err)
				assert.False(t, coded, "a server's mistake is no client's error: %v", err)
			})
		}
	})
}
