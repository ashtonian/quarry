//go:build integration

package reads

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
)

// numberedRow is row n of its table, its id the number's text.
type numberedRow struct {
	ID    string `json:"id"    db:"id"    quarry:"filter,sort"`
	N     int64  `json:"n"     db:"n"     quarry:"filter"`
	Group string `json:"group" db:"grp"   quarry:"filter"`
}

func numberedID(n int) string {
	id := fmt.Sprintf("k%05d", n)
	return id
}

func numberedIDs(from, to int) []string {
	ids := make([]string, 0, to-from)
	for n := from; n < to; n++ {
		ids = append(ids, numberedID(n))
	}
	return ids
}

func rowID(row numberedRow) string { return row.ID }

// loadNumbered is a resource of rows rows, numbered from 0, that reads at most
// maxPage of them a page, its parser options the defaults.
func loadNumbered(t *testing.T, b kit.SQLBackend, rows, maxPage int) *quarry.Resource[numberedRow] {
	t.Helper()
	p, db := b.Open(t)
	table := kit.SQLTable{Name: "numbered_rows", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[int64]("n").Required(), kit.Column[string]("grp").Required(),
	}}
	b.Create(t, db, table)
	// A row binds three parameters, and SQLite binds at most 32,766.
	for from := 0; from < rows; from += 1000 {
		var values [][]any
		for n := from; n < min(from+1000, rows); n++ {
			values = append(values, []any{numberedID(n), int64(n), fmt.Sprintf("g%d", n%2)})
		}
		b.Insert(t, db, table, values...)
	}
	r, err := quarry.New[numberedRow](p, "numbered_rows", quarry.PageSize(maxPage, maxPage))
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	return r
}

// A list the server builds, through ParseServerList or a typed query, is held
// to no set size, condition count, cost or input size of a request's, which
// the same filter from a request is refused by whichever parser reads it.
func serverListsAreHeldToNoRequestLimit(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		const members, conditions = 1000, 50
		r := loadNumbered(t, b, members+20, members)
		id := client.NewSortableText[numberedRow]("id")
		set := numberedIDs(0, members)
		var clauses []any
		var typed []client.Cond[numberedRow]
		for _, text := range numberedIDs(0, conditions) {
			clauses = append(clauses, map[string]any{"id": text})
			typed = append(typed, id.Eq(text))
		}
		long := strings.Repeat("x", 1<<16)

		for _, tt := range []struct {
			name   string
			filter map[string]any
			typed  client.Cond[numberedRow]
			want   []string
			code   quarryerr.Code
		}{
			{"a set of 1,000", map[string]any{"id": map[string]any{"$in": set}}, id.In(set...), set, quarryerr.CodeArrayTooLarge},
			{"50 conditions", map[string]any{"$or": clauses}, client.Or(typed...), numberedIDs(0, conditions), quarryerr.CodeMaxConditions},
			{"64 KiB of a value", map[string]any{"id": map[string]any{"$nin": []string{long}}, "group": "g0", "n": map[string]any{"$lt": 6}},
				client.And(id.Nin(long), client.NewText[numberedRow]("group").Eq("g0"), client.NewOrdered[numberedRow, int64]("n").Lt(6)),
				[]string{numberedID(0), numberedID(2), numberedID(4)}, quarryerr.CodeInputTooLarge},
		} {
			t.Run(tt.name, func(t *testing.T) {
				doc, err := json.Marshal(tt.filter)
				require.NoError(t, err)
				req, err := r.Table().ParseServerList(quarry.ListInput{FilterMap: tt.filter})
				require.NoError(t, err)
				page, err := r.List(t.Context(), req, quarry.Scope{})
				require.NoError(t, err)
				assert.Equal(t, tt.want, quarrytest.ItemIDs(page.Items, rowID))

				req, err = r.Table().ParseServerList(quarry.ListInput{Filter: string(doc)})
				require.NoError(t, err)
				page, err = r.List(t.Context(), req, quarry.Scope{})
				require.NoError(t, err)
				assert.Equal(t, tt.want, quarrytest.ItemIDs(page.Items, rowID))

				page, err = r.Query().Where(tt.typed).Page(t.Context(), quarry.Scope{})
				require.NoError(t, err)
				assert.Equal(t, tt.want, quarrytest.ItemIDs(page.Items, rowID))
				count, err := r.Query().Where(tt.typed).Count(t.Context(), quarry.Scope{})
				require.NoError(t, err)
				assert.Equal(t, quarry.RowCount{N: int64(len(tt.want))}, count)

				body := `{"filter":` + string(doc) + `}`
				for name, parse := range map[string]func() (*quarry.ListRequest, error){
					"ParseList": func() (*quarry.ListRequest, error) {
						req, err := r.Table().ParseList(url.Values{filter.ParamFilter: {string(doc)}})
						return req, err
					},
					"ParseListBody": func() (*quarry.ListRequest, error) {
						req, err := r.Table().ParseListBody(strings.NewReader(body))
						return req, err
					},
					"ParseListRequest": func() (*quarry.ListRequest, error) {
						req, err := r.Table().ParseListRequest(url.Values{}, "application/json", strings.NewReader(body))
						return req, err
					},
					"ParseListInput": func() (*quarry.ListRequest, error) {
						req, err := r.Table().ParseListInput(quarry.ListInput{Filter: string(doc)})
						return req, err
					},
				} {
					t.Run(name, func(t *testing.T) {
						_, parseErr := parse()
						kit.AssertCode(t, parseErr, tt.code)
					})
				}
			})
		}

		t.Run("a write's target", func(t *testing.T) {
			extra := numberedIDs(members, members+20)
			keep := extra[0]
			absent := make([]string, 0, 200)
			for n := range 200 {
				absent = append(absent, fmt.Sprintf("absent%d", n))
			}
			target := quarry.Matching(r.Query().Where(id.In(slices.Concat(extra[1:], absent)...)))
			deleted, err := r.Delete(t.Context(), target, quarry.Scope{})
			require.NoError(t, err)
			assert.ElementsMatch(t, extra[1:], quarrytest.ItemIDs(deleted.Deleted, rowID))
			left, err := r.Query().Where(id.In(extra...)).Page(t.Context(), quarry.Scope{})
			require.NoError(t, err)
			assert.Equal(t, []string{keep}, quarrytest.ItemIDs(left.Items, rowID))
		})
	})
}

// A list's filter lists the same rows as JSON text, as a map and as a parsed
// filter, and what an input gives in several forms is ANDed.
func listFilterForms(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		r := loadNumbered(t, b, 12, 100)
		table := r.Table()
		doc := map[string]any{"n": map[string]any{"$gte": 4}, "group": "g0"}
		text, err := json.Marshal(doc)
		require.NoError(t, err)
		parsed, err := table.ParseFilterMap(doc)
		require.NoError(t, err)
		small, err := table.ParseFilterMap(map[string]any{"n": map[string]any{"$lt": 10}})
		require.NoError(t, err)

		for _, tt := range []struct {
			name string
			in   quarry.ListInput
			want []int
		}{
			{"JSON text", quarry.ListInput{Filter: string(text)}, []int{4, 6, 8, 10}},
			{"a map", quarry.ListInput{FilterMap: doc}, []int{4, 6, 8, 10}},
			{"a parsed filter", quarry.ListInput{ParsedFilter: parsed}, []int{4, 6, 8, 10}},
			{"every form at once", quarry.ListInput{
				Filter: `{"n":{"$gte":4}}`, FilterMap: map[string]any{"group": "g0"}, ParsedFilter: small,
				FieldFilters: map[string][]string{"n_ne": {"6"}},
			}, []int{4, 8}},
			{"no filter", quarry.ListInput{FilterMap: map[string]any{}, PageSize: 2}, []int{0, 1}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				want := make([]string, len(tt.want))
				for i, n := range tt.want {
					want[i] = numberedID(n)
				}
				req, err := table.ParseListInput(tt.in)
				require.NoError(t, err)
				page, err := r.List(t.Context(), req, quarry.Scope{})
				require.NoError(t, err)
				assert.Equal(t, want, quarrytest.ItemIDs(page.Items, rowID))
				server, err := table.ParseServerList(tt.in)
				require.NoError(t, err)
				page, err = r.List(t.Context(), server, quarry.Scope{})
				require.NoError(t, err)
				assert.Equal(t, want, quarrytest.ItemIDs(page.Items, rowID))
			})
		}
	})
}

// A get of more keys than a page holds reads a page of them a statement and
// answers as one read: the rows in the order their keys were first named, and
// the keys of no row likewise.
func getManyReadsAPageAStatement(t *testing.T, engine kit.Engine) {
	recorder := &kit.StageRecorder{}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		const named, stored = 2500, 2400
		r := loadNumbered(t, b, stored, 1000)
		ids := numberedIDs(0, named)
		slices.Reverse(ids)
		keys := make([]quarry.Key, 0, named+1)
		for _, id := range ids {
			keys = append(keys, quarry.Key{id})
		}
		keys = append(keys, quarry.Key{ids[0]}, quarry.Key{ids[named-1]})
		missing := keys[:named-stored]

		for name, opts := range map[string][]quarry.GetOption{"a snapshot a statement": nil, "one snapshot": {quarry.OneSnapshot()}} {
			t.Run(name, func(t *testing.T) {
				recorder.Take(t)
				got, err := r.GetMany(t.Context(), nil, keys, quarry.Scope{}, opts...)
				require.NoError(t, err)
				assert.Equal(t, ids[named-stored:], quarrytest.ItemIDs(got.Found, rowID))
				assert.Equal(t, missing, got.Missing)
				stages := recorder.Take(t)
				assert.Len(t, kit.StagesNamed(stages, quarry.OperationGet, observe.StagePage), 3)
			})
		}

		t.Run("a page of keys", func(t *testing.T) {
			recorder.Take(t)
			got, err := r.GetMany(t.Context(), nil, keys[500:1500], quarry.Scope{})
			require.NoError(t, err)
			assert.Len(t, got.Found, 1000)
			assert.Empty(t, got.Missing)
			assert.Len(t, kit.StagesNamed(recorder.Take(t), quarry.OperationGet, observe.StagePage), 1)
		})
	}, kit.Observing(recorder))
}

// A query's First and All read its rows alone; its page reads what it
// includes and expands of them too.
func typedQueryRowsAlone(t *testing.T, engine kit.Engine) {
	recorder := &kit.StageRecorder{}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, _ := kit.LoadRelations(t, b)
		r := quarrytest.RelationResources(t, p)
		scope := quarrytest.RelationScopeT1()
		require.NoError(t, p.Check(t.Context()))
		q := r.Devices.Query().Include(client.IncludeField[quarrytest.RelDevice]("tags")).Expand(client.ExpandField[quarrytest.RelDevice]("commands"))
		related := func(t *testing.T) []string {
			t.Helper()
			var names []string
			for _, stage := range recorder.Take(t) {
				if stage.Name == observe.StageInclude || stage.Name == observe.StageExpand {
					names = append(names, stage.Statement())
				}
			}
			return names
		}

		recorder.Take(t)
		page, err := q.Page(t.Context(), scope)
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"include tags", "expand commands"}, related(t))

		first, ok, err := q.First(t.Context(), scope)
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, page.Items[0], first)
		assert.Empty(t, related(t), "First")

		var rows []quarrytest.RelDevice
		for row, readErr := range q.Take(1).All(t.Context(), scope) {
			require.NoError(t, readErr)
			rows = append(rows, row)
		}
		assert.Equal(t, page.Items, rows)
		assert.Empty(t, related(t), "All")

		unknown := r.Devices.Query().Include(client.IncludeField[quarrytest.RelDevice]("nope"))
		_, _, err = unknown.First(t.Context(), scope)
		kit.AssertCode(t, err, quarryerr.CodeUnknownField)
		for _, readErr := range unknown.All(t.Context(), scope) {
			kit.AssertCode(t, readErr, quarryerr.CodeUnknownField)
		}
	}, kit.Observing(recorder))
}
