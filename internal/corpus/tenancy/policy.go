//go:build integration

package tenancy

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/exchangetest"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryplan"
)

func policyServerFields(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runPolicyServerFields)
}

func runPolicyServerFields(t *testing.T, b kit.SQLBackend) {
	p, db := b.Open(t)
	integer := func(name string) kit.SQLColumn {
		integer := kit.Column[int64](name).Required()
		return integer
	}
	text := func(name string) kit.SQLColumn {
		text := kit.Column[string](name).Required()
		return text
	}
	b.Load(t, db, kit.SQLTable{Name: "documents", Key: []string{"id"}, Columns: []kit.SQLColumn{integer("id"), integer("owner_id"), text("region_code"), text("title"), integer("folder_id")}},
		[][]any{{1, 7, "eu", "alpha", 1}, {2, 7, "us", "beta", 1}, {3, 8, "eu", "alpha", 2}, {4, 7, "eu", "gamma", 2}})
	docs := quarrytest.ServerFieldDocuments(t, p)
	req, err := docs.Table().ParseList(url.Values{filter.ParamIncludeTotal: {"exact"}, filter.ParamFacets: {"title"}})
	require.NoError(t, err)
	page := kit.ListPage(t, docs, req, quarrytest.OwnerEUPolicy())

	assert.Equal(t, []int{1, 4}, quarrytest.ItemIDs(page.Items, func(d quarrytest.ServerFieldDocument) int { return d.ID }))
	require.NotNil(t, page.PageInfo.TotalCount)
	assert.Equal(t, int64(2), *page.PageInfo.TotalCount)
	counts := map[string]int64{}
	for _, bucket := range page.Facets["title"] {
		counts[bucket.Key] = bucket.Count
	}
	assert.Equal(t, map[string]int64{"alpha": 1, "gamma": 1}, counts, "the facet counts the policy's population")
}

// A raw policy fragment whose top level is an OR, under every statement
// that ANDs it with something: the tenant floor, a user filter, a cursor, a
// search, an update's target and a relation's correlation. Each must hold
// for the whole fragment, not its first disjunct.

type rawPolicyNote struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	OwnerID  string `json:"owner_id"  db:"owner_id"  quarry:"filter"`
	Public   bool   `json:"public"    db:"public"    quarry:"filter"`
	Title    string `json:"title"     db:"title"     quarry:"filter,search,patch"`
}

type rawPolicyLabel struct {
	ID    string `json:"id"    db:"id"    quarry:"filter,sort"`
	Level string `json:"level" db:"level" quarry:"filter"`
	Open  bool   `json:"open"  db:"open"  quarry:"filter"`
}

func rawPolicyNotes(t *testing.T, p *quarry.Provider) *quarry.Resource[rawPolicyNote] {
	t.Helper()
	notesDef, err := quarry.Define[rawPolicyNote]("notes", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)
	labels, err := quarry.Define[rawPolicyLabel]("labels")
	require.NoError(t, err)
	model, err := quarry.NewModel(quarry.Related(notesDef, "labels", quarry.ManyToMany(labels, quarry.Through("note_labels", "note_id", "label_id"), quarry.PolicyScoped(), quarry.Indexed())))
	require.NoError(t, err)
	bound := quarrytest.BindModel(t, model, p)
	notes := quarry.Of(bound, notesDef)
	return notes
}

// loadRawPolicy seeds a fresh database of b with t1's notes n1 to n5 and
// t2's n6 and n7, and returns the notes resource on it and the test's own
// handle on it. Under the owner-or-public policy for alice, t1 admits n1,
// n2 and n5; the search "alpha" drops n4 and the user filter drops n5.
// Labels visible under the label policy are high-closed (its level) and
// low-open (open).
func loadRawPolicy(t *testing.T, b kit.SQLBackend) (*quarry.Resource[rawPolicyNote], *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	text := func(name string) kit.SQLColumn {
		text := kit.Column[string](name).Required()
		return text
	}
	b.Load(t, db, kit.SQLTable{Name: "notes", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("tenant_id"), text("owner_id"), kit.Column[bool]("public").Required(), text("title")}}, [][]any{
		{"n1", "t1", "alice", false, "alpha one"}, {"n2", "t1", "bob", true, "alpha two"}, {"n3", "t1", "bob", false, "alpha three"},
		{"n4", "t1", "alice", false, "beta four"}, {"n5", "t1", "alice", true, "alpha five"},
		{"n6", "t2", "bob", true, "alpha six"}, {"n7", "t2", "alice", false, "alpha seven"},
	})
	b.Load(t, db, kit.SQLTable{Name: "labels", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("level"), kit.Column[bool]("open").Required()}}, [][]any{
		{"high-closed", "high", false}, {"low-open", "low", true}, {"low-closed", "low", false},
	})
	b.Load(t, db, kit.SQLTable{Name: "note_labels", Key: []string{"note_id", "label_id"}, Columns: []kit.SQLColumn{text("note_id"), text("label_id")}}, [][]any{
		{"n1", "low-closed"}, {"n2", "high-closed"}, {"n3", "low-open"}, {"n6", "low-open"},
	})
	policyNotes := rawPolicyNotes(t, p)
	return policyNotes, db
}

// rawOwnerOrPublic admits alice's notes and public ones.
func rawOwnerOrPublic() *filter.PolicyConstraints {
	policy := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{{
		RawSQL: "notes.owner_id = $1 OR notes.public = $2", RawArgs: []any{"alice", true},
	}}}
	return policy
}

func rawPolicyScope() quarry.Scope {
	scope := quarry.Scope{Tenant: "t1", Policy: rawOwnerOrPublic()}
	return scope
}

// A raw policy fragment whose top level is an OR holds for the whole
// fragment under every statement that ANDs it with something, on each
// backend.
func rawPolicy(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, runRawPolicy)
}

// runRawPolicy runs every case on a fresh database of b holding
// loadRawPolicy's rows.
func runRawPolicy(t *testing.T, b kit.SQLBackend) {
	t.Helper()
	noteID := func(n rawPolicyNote) string { return n.ID }
	rename := func(t *testing.T, r *quarry.Resource[rawPolicyNote]) *patch.ParsedPatch {
		t.Helper()
		parsed, err := r.Table().ParseMergePatch([]byte(`{"title":"changed"}`))
		require.NoError(t, err)
		return parsed
	}
	renamed := func(t *testing.T, db *sql.DB) []string {
		t.Helper()
		renamed := dbtest.QueryRows[string](t, db, "SELECT id FROM notes WHERE title = 'changed' ORDER BY id")
		return renamed
	}

	t.Run("QUERY revalidates under the current tenant and policy", func(t *testing.T) {
		r, _ := loadRawPolicy(t, b)
		query := func(scope quarry.Scope, tag string, ids ...string) string {
			t.Helper()
			routes, err := exchange.Routes(r, func(context.Context, exchange.Request) (quarry.Scope, error) {
				return scope, nil
			})
			require.NoError(t, err)
			router, err := exchangetest.NewRouter(exchangetest.Mount{Prefix: "/notes", Routes: routes})
			require.NoError(t, err)
			req := exchangetest.Request{Method: "QUERY", Path: "/notes", ContentType: "application/json", Body: json.RawMessage(`{"sort":"id"}`)}
			if tag != "" {
				req.Header = map[string]string{"If-None-Match": tag}
			}
			res, err := exchangetest.Record(t.Context(), router, req)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, res.Status, string(res.Body))
			var page filter.Page[rawPolicyNote]
			require.NoError(t, json.Unmarshal(res.Body, &page))
			assert.Equal(t, ids, quarrytest.ItemIDs(page.Items, noteID))
			current := res.Header["ETag"]
			require.NotEmpty(t, current)
			assert.NotEqual(t, tag, current)
			return current
		}
		tag := query(quarry.Scope{Tenant: "t1"}, "", "n1", "n2", "n3", "n4", "n5")
		restricted := query(rawPolicyScope(), tag, "n1", "n2", "n4", "n5")
		query(quarry.Scope{Tenant: "t2", Policy: rawOwnerOrPublic()}, restricted, "n6", "n7")
	})

	t.Run("list walks the tenant's admitted rows after each cursor", func(t *testing.T) {
		r, _ := loadRawPolicy(t, b)
		q := url.Values{
			filter.ParamFilter:       {`{"title":{"$ne":"alpha five"}}`},
			filter.ParamSearch:       {"alpha"},
			filter.ParamPageSize:     {"1"},
			filter.ParamIncludeTotal: {"exact"},
		}
		var seen []string
		for n := 0; ; n++ {
			require.Less(t, n, 10, "walk did not terminate")
			req, err := r.Table().ParseList(q)
			require.NoError(t, err)
			page := kit.ListPage(t, r, req, rawPolicyScope())
			require.NotNil(t, page.PageInfo.TotalCount)
			assert.Equal(t, int64(2), *page.PageInfo.TotalCount)
			seen = append(seen, quarrytest.ItemIDs(page.Items, noteID)...)
			if !page.PageInfo.HasNextPage {
				break
			}
			q.Set(filter.ParamCursor, string(page.PageInfo.EndCursor))
		}
		assert.Equal(t, []string{"n1", "n2"}, seen)
	})

	t.Run("update changes only the addressed row of the tenant", func(t *testing.T) {
		for _, tc := range []struct {
			key  string
			want []string
		}{
			{key: "n2", want: []string{"n2"}},
			{key: "n3", want: nil}, // t1, refused by the policy
			{key: "n6", want: nil}, // public, but t2's
		} {
			t.Run(tc.key, func(t *testing.T) {
				r, db := loadRawPolicy(t, b)
				res, err := r.Update(t.Context(), rename(t, r), quarry.ByID(tc.key), rawPolicyScope())
				require.NoError(t, err)
				assert.Equal(t, tc.want, quarrytest.ItemIDs(res.Changed, noteID))
				assert.Equal(t, tc.want, renamed(t, db))
			})
		}
	})

	t.Run("update batch changes only the addressed row of the tenant", func(t *testing.T) {
		for _, tc := range []struct {
			key     string
			want    []string
			wantErr error
		}{
			{key: "n2", want: []string{"n2"}},
			{key: "n6", want: nil, wantErr: quarry.ErrUpdateBatchTargets},
		} {
			t.Run(tc.key, func(t *testing.T) {
				r, db := loadRawPolicy(t, b)
				_, err := r.UpdateBatch(t.Context(), []quarry.RowUpdate{{Key: quarry.Key{tc.key}, Patch: rename(t, r)}}, rawPolicyScope())
				if tc.wantErr != nil {
					require.ErrorIs(t, err, tc.wantErr)
				} else {
					require.NoError(t, err)
				}
				assert.Equal(t, tc.want, renamed(t, db))

				// The batch refuses a target its Current does not read before
				// it writes; its Owner statement holds the scope by itself
				// too, run alone on a fresh database.
				r, db = loadRawPolicy(t, b)
				quarrytest.Checked(t, r.Table().Provider())
				plan, err := quarryplan.UpdateBatch(r.Table(), []quarry.RowUpdate{{Key: quarry.Key{tc.key}, Patch: rename(t, r)}}, rawPolicyScope())
				require.NoError(t, err)
				require.Len(t, plan.Chunks, 1)
				owner := plan.Chunks[0].Owner
				require.NotNil(t, owner)
				dbtest.QueryRows[[]any](t, db, owner.SQL, owner.Args...)
				assert.Equal(t, tc.want, renamed(t, db), owner.SQL)
			})
		}
	})

	t.Run("relation filter under a raw related policy needs a visible related row", func(t *testing.T) {
		r, _ := loadRawPolicy(t, b)
		req, err := r.Table().ParseList(url.Values{filter.ParamFilter: {`{"labels":{"$some":{}}}`}, filter.ParamPageSize: {"50"}})
		require.NoError(t, err)
		page := kit.ListPage(t, r, req, quarry.Scope{Tenant: "t1", Related: map[string]*filter.PolicyConstraints{
			"labels": {Constraints: []*filter.PolicyConstraint{{RawSQL: "labels.level = $1 OR labels.open = $2", RawArgs: []any{"high", true}}}},
		}})
		assert.Equal(t, []string{"n2", "n3"}, quarrytest.ItemIDs(page.Items, noteID))
	})
}

// rawPriceTag is a row whose label holds a `$N`. Its table has a column
// paid$1 too, which no resource can declare and raw SQL can name.
type rawPriceTag struct {
	ID    string `json:"id"    db:"id"    quarry:"filter,sort"`
	Label string `json:"label" db:"label" quarry:"filter"`
}

// A `$N` that a raw policy holds in a string literal or a quoted name is
// text: the policy admits the rows its SQL matches when it is run alone.
func rawPolicyQuotedDollarIsText(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		text := func(name string) kit.SQLColumn {
			text := kit.Column[string](name).Required()
			return text
		}
		b.Load(t, db, kit.SQLTable{Name: "price_tags", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("label"), text("paid$1")}}, [][]any{
			{"a", "$1 off", "yes"}, {"b", "$5 off", "yes"}, {"c", "it's $1", "no"}, {"d", "$2 off", "no"},
		})
		tags, err := quarry.New[rawPriceTag](p, "price_tags")
		require.NoError(t, err)
		for _, tc := range []struct {
			name   string
			rawSQL string
			args   []any
			want   []string
		}{
			{"in range", "label = '$1 off' AND id <> $1", []any{"z"}, []string{"a"}},
			{"out of range", "label <> '$5 off' AND id <> $1", []any{"a"}, []string{"c", "d"}},
			{"a doubled quote", "label = 'it''s $1' AND id <> $1", []any{"z"}, []string{"c"}},
			{"a quoted name", `"paid$1" = $1`, []any{"yes"}, []string{"a", "b"}},
			{"repeated and out of order", "label <> '$1 off' AND (id = $2 OR id = $1 OR label = $2)", []any{"b", "d"}, []string{"b", "d"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				policy := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{{RawSQL: tc.rawSQL, RawArgs: tc.args}}}
				// The filter and the sort bind parameters around the policy's.
				req, err := tags.Table().ParseList(url.Values{filter.ParamFilter: {`{"id":{"$ne":"q"}}`}, filter.ParamSort: {"id"}})
				require.NoError(t, err)
				page := kit.ListPage(t, tags, req, quarry.Scope{Policy: policy})
				ids := quarrytest.ItemIDs(page.Items, func(tag rawPriceTag) string { return tag.ID })
				assert.Equal(t, tc.want, ids)
			})
		}
	})
}
