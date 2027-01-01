//go:build integration

package writes

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
)

// A key column may hold two texts equal: "abc" then names the row "ABC". The
// calls and routes that take several keys pair each row with the key the
// database found it by, on every column type that compares so (looseKeys).

type spelledRow struct {
	ID       string `json:"id"   db:"id"        quarry:"filter,sort"`
	TenantID string `json:"-"    db:"tenant_id"`
	Name     string `json:"name" db:"name"      quarry:"filter,sort,patch"`
	// DeletedAt is the deleted column of a resource whose deletes are soft.
	DeletedAt *time.Time `json:"-" db:"deleted_at"`
}

// looseKey is a key column type that holds two texts equal. The rows are
// spelled stored, in order, and each is also named by the text at its index
// in spelled, which the column would store as rewritten; absent names no row,
// twice in two spellings, and fresh names none either, a text the column
// stores as freshStored.
type looseKey struct {
	name, column       string
	stored, spelled    []string
	rewritten          []string
	absent             []string
	fresh, freshStored string
}

func caseless(name, column string) looseKey {
	k := looseKey{name: name, column: column,
		stored: []string{"ABC", "DEF", "GHI"}, spelled: []string{"abc", "Def", "ghi"}, rewritten: []string{"abc", "Def", "ghi"},
		absent: []string{"zzz", "ZZZ"}, fresh: "jkl", freshStored: "jkl"}
	return k
}

// looseKeys are the loose key columns engine has.
func looseKeys(engine kit.Kind) []looseKey {
	if engine == kit.SQLite {
		sqlite := []looseKey{
			caseless("NOCASE", "TEXT COLLATE NOCASE"),
			// A column of numeric affinity reads a text that spells a number
			// as the number.
			{name: "INTEGER", column: "INTEGER", stored: []string{"7", "8", "9"}, spelled: []string{"007", "8.0", "9e0"}, rewritten: []string{"7", "8", "9"},
				absent: []string{"10", "010"}, fresh: "011", freshStored: "11"},
			{name: "numeric affinity and NOCASE", column: "UUID COLLATE NOCASE", stored: []string{"ABC", "8", "GHI"}, spelled: []string{"abc", "08", "ghi"}, rewritten: []string{"abc", "8", "ghi"},
				absent: []string{"zzz", "ZZZ"}, fresh: "jkl", freshStored: "jkl"},
		}
		return sqlite
	}
	if engine == kit.Cockroach {
		cockroach := []looseKey{
			caseless("CITEXT", "CITEXT"),
			caseless("a domain over CITEXT", "sp_name"),
			caseless("a collation of no case", kit.CaseInsensitiveCockroach),
		}
		return cockroach
	}
	postgres := []looseKey{
		caseless("citext", "citext"),
		caseless("a nondeterministic collation", "TEXT COLLATE sp_no_case"),
		// The check refuses the text "zzz", which the domain cannot hold and
		// a request may still name.
		caseless("a domain over citext", "sp_name"),
		{name: "char(n)", column: "character(5)", stored: []string{"ABC  ", "DEF  ", "GHI  "}, spelled: []string{"ABC", "DEF ", "GHI"}, rewritten: []string{"ABC  ", "DEF  ", "GHI  "},
			absent: []string{"zzz", "zzz "}, fresh: "jkl", freshStored: "jkl  "},
	}
	return postgres
}

// createLooseTypes creates the types and collations looseKeys' columns name.
func createLooseTypes(t *testing.T, b kit.SQLBackend, db *sql.DB) {
	t.Helper()
	switch b.Engine {
	case kit.Postgres:
		dbtest.Exec(t, db, "CREATE EXTENSION IF NOT EXISTS citext SCHEMA public",
			"CREATE COLLATION sp_no_case (provider = icu, locale = 'und-u-ks-level2', deterministic = false)",
			"CREATE DOMAIN sp_name AS citext CHECK (VALUE <> 'zzz')")
	case kit.Cockroach:
		dbtest.Exec(t, db, "CREATE DOMAIN sp_name AS CITEXT CHECK (VALUE <> 'zzz')")
	}
}

// openSpelled is a fresh database of table sp_rows, whose key is of k's
// column type and whose rows are k's stored texts, named one, two and three.
func openSpelled(t *testing.T, b kit.SQLBackend, k looseKey, opts ...quarry.Option) (*quarry.Resource[spelledRow], *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	createLooseTypes(t, b, db)
	columns := []kit.SQLColumn{
		kit.Column[string]("id").Holding(b.Engine, k.column), kit.Column[string]("tenant_id").Required(), kit.Column[string]("name").Required(), kit.Column[*time.Time]("deleted_at"),
	}
	b.Load(t, db, kit.SQLTable{Name: "sp_rows", Key: []string{"id"}, Columns: columns},
		[][]any{{k.stored[0], "t1", "one", nil}, {k.stored[1], "t1", "two", nil}, {k.stored[2], "t1", "three", nil}})
	opts = append(opts, quarry.TenantColumn("tenant_id"))
	rows, err := quarry.New[spelledRow](p, "sp_rows", opts...)
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	return rows, db
}

func spelledID(row spelledRow) string { return row.ID }

// keysNameTheRowTheDatabaseMatched: the calls that take several keys report a
// row under the key the database found it by, and two spellings of one key as
// one key.
func keysNameTheRowTheDatabaseMatched(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, k := range looseKeys(b.Engine) {
			t.Run(k.name, func(t *testing.T) {
				spelledReads(t, b, k)
				spelledWrites(t, b, k)
				spelledRoutes(t, b, k)
			})
		}
	})
}

func spelledReads(t *testing.T, b kit.SQLBackend, k looseKey) {
	t.Helper()
	t1 := quarry.Scope{Tenant: "t1"}
	rows, _ := openSpelled(t, b, k)
	// Each key in a statement of its own, so the spellings of one meet only
	// in the read's answer.
	apart, _ := openSpelled(t, b, k, quarry.PageSize(1, 1))
	one, err := rows.Get(t.Context(), nil, quarry.Key{k.spelled[0]}, t1)
	require.NoError(t, err)
	assert.Equal(t, k.stored[0], one.Item.ID)

	for name, get := range map[string]struct {
		keys, found, missing []string
	}{
		"one key":                 {keys: k.spelled[:1], found: k.stored[:1]},
		"two spellings":           {keys: []string{k.spelled[0], k.stored[0]}, found: k.stored[:1]},
		"the stored text first":   {keys: []string{k.stored[0], k.spelled[0]}, found: k.stored[:1]},
		"in the order named":      {keys: []string{k.spelled[1], k.spelled[0]}, found: []string{k.stored[1], k.stored[0]}},
		"beside keys of no row":   {keys: []string{k.absent[0], k.spelled[2], k.absent[1]}, found: k.stored[2:], missing: k.absent[:1]},
		"keys of no row, no more": {keys: k.absent, missing: k.absent[:1]},
	} {
		t.Run("GetMany, "+name, func(t *testing.T) {
			for _, r := range []*quarry.Resource[spelledRow]{rows, apart} {
				got, getErr := r.GetMany(t.Context(), nil, spelledKeys(get.keys), t1)
				require.NoError(t, getErr)
				assert.Equal(t, get.found, quarrytest.ItemIDs(got.Found, spelledID))
				assert.Equal(t, get.missing, keyTexts(t, got.Missing))
			}
		})
	}
}

func spelledKeys(texts []string) []quarry.Key {
	keys := make([]quarry.Key, len(texts))
	for i, text := range texts {
		keys[i] = quarry.Key{text}
	}
	return keys
}

func spelledWrites(t *testing.T, b kit.SQLBackend, k looseKey) {
	t.Helper()
	t1 := quarry.Scope{Tenant: "t1"}
	for name, opts := range map[string][]quarry.Option{"a hard Delete": nil, "a soft Delete": {quarry.DeletedColumn("deleted_at")}} {
		t.Run(name, func(t *testing.T) {
			rows, db := openSpelled(t, b, k, opts...)
			absent := quarry.ByKeys(spelledKeys([]string{k.spelled[2], k.absent[0], k.absent[1]})...)
			_, err := rows.Delete(t.Context(), absent, t1, quarry.RequireAll())
			require.ErrorIs(t, err, quarry.ErrNotFound)
			require.ErrorContains(t, err, "target key 1 names no row")
			assert.Equal(t, []string{"one", "three", "two"}, spelledNames(t, db))

			twice := quarry.ByKeys(spelledKeys([]string{k.spelled[0], k.stored[1], k.stored[0]})...)
			all, err := rows.Delete(t.Context(), twice, t1, quarry.RequireAll())
			require.NoError(t, err)
			assert.ElementsMatch(t, k.stored[:2], quarrytest.ItemIDs(all.Deleted, spelledID))
			assert.Empty(t, all.Missing)
			assert.Equal(t, []string{"three"}, spelledNames(t, db))

			res, err := rows.Delete(t.Context(), absent, t1)
			require.NoError(t, err)
			assert.Equal(t, k.stored[2:], quarrytest.ItemIDs(res.Deleted, spelledID))
			assert.Equal(t, k.absent[:1], keyTexts(t, res.Missing))
			assert.Empty(t, spelledNames(t, db))
		})
	}
	t.Run("UpdateBatch", func(t *testing.T) {
		rows, db := openSpelled(t, b, k)
		patched := func(key, name string) quarry.RowUpdate {
			p, err := rows.Table().ParseMergePatch([]byte(`{"name":"` + name + `"}`))
			require.NoError(t, err)
			row := quarry.RowUpdate{Key: quarry.Key{key}, Patch: p}
			return row
		}
		judged := map[string]string{}
		judge := quarry.Judge(func(_ context.Context, rows []quarry.JudgedRow[spelledRow]) error {
			for _, row := range rows {
				judged[row.Stored.ID] = row.Patched.Name
			}
			return nil
		})
		requests := []quarry.RowUpdate{patched(k.stored[1], "second"), patched(k.spelled[0], "first")}
		res, err := rows.UpdateBatch(t.Context(), requests, t1, judge)
		require.NoError(t, err)
		require.NotNil(t, res.Indexes)
		require.Len(t, res.Indexes.Changed, 2)
		for i, row := range res.Changed {
			want := map[string]int{k.stored[1]: 0, k.stored[0]: 1}[row.ID]
			assert.Equal(t, want, res.Indexes.Changed[i], "the request that named %s", row.ID)
		}
		assert.Empty(t, res.Indexes.Unchanged)
		assert.ElementsMatch(t, k.stored[:2], quarrytest.ItemIDs(res.Changed, spelledID))
		assert.Equal(t, map[string]string{k.stored[0]: "first", k.stored[1]: "second"}, judged)
		assert.Equal(t, []string{"first", "second", "three"}, spelledNames(t, db))

		_, err = rows.UpdateBatch(t.Context(), []quarry.RowUpdate{patched(k.spelled[0], "x"), patched(k.stored[0], "y")}, t1)
		require.ErrorIs(t, err, quarry.ErrUpdateBatchTargets)
		_, err = rows.UpdateBatch(t.Context(), []quarry.RowUpdate{patched(k.spelled[0], "x"), patched(k.absent[0], "y")}, t1)
		require.ErrorIs(t, err, quarry.ErrUpdateBatchTargets)
		assert.Equal(t, []string{"first", "second", "three"}, spelledNames(t, db))
	})
}

// spelledNames are the names of sp_rows' live rows, sorted.
func spelledNames(t *testing.T, db *sql.DB) []string {
	t.Helper()
	names := dbtest.QueryRows[string](t, db, "SELECT name FROM sp_rows WHERE deleted_at IS NULL ORDER BY name")
	return names
}

// spelledAnswer is what a write route answers of rows and failures.
type spelledAnswer struct {
	Updated []spelledRow `json:"updated"`
	Deleted []spelledRow `json:"deleted"`
	Failed  []struct {
		ID string `json:"id"`
	} `json:"failed"`
}

// spelledRoutes: the item and batch routes answer for a row under every
// spelling of its key alike.
func spelledRoutes(t *testing.T, b kit.SQLBackend, k looseKey) {
	t.Helper()
	open := func(t *testing.T) (func(item, method, body string, ids ...string) (int, spelledAnswer), *sql.DB) {
		t.Helper()
		rows, db := openSpelled(t, b, k)
		t1 := quarry.Scope{Tenant: "t1"}
		scopeOf := func(context.Context, exchange.Request) (quarry.Scope, error) { return t1, nil }
		routes, err := exchange.Routes(rows, scopeOf)
		require.NoError(t, err)
		send := func(item, method, body string, ids ...string) (int, spelledAnswer) {
			req := exchange.Request{Method: method}
			pattern := ""
			if item != "" {
				pattern, req.Params = "{id}", []string{item}
			}
			if len(ids) > 0 {
				req.Query = url.Values{"id[]": ids}
			}
			if body != "" {
				req.Media, req.Body = "application/merge-patch+json", strings.NewReader(body)
			}
			answer := kit.ServeRoute(t, routes, pattern, req)
			var got spelledAnswer
			raw, marshalErr := json.Marshal(answer.Body)
			require.NoError(t, marshalErr)
			if pattern == "" {
				require.NoError(t, json.Unmarshal(raw, &got))
			}
			return answer.Status, got
		}
		return send, db
	}

	t.Run("the item routes", func(t *testing.T) {
		send, db := open(t)
		status, _ := send(k.spelled[0], http.MethodGet, "")
		assert.Equal(t, http.StatusOK, status)
		status, _ = send(k.spelled[0], http.MethodPatch, `{"name":"patched"}`)
		assert.Equal(t, http.StatusOK, status)
		status, _ = send(k.spelled[0], http.MethodDelete, "")
		assert.Equal(t, http.StatusOK, status)
		assert.Equal(t, []string{"three", "two"}, spelledNames(t, db))
		status, _ = send(k.absent[1], http.MethodDelete, "")
		assert.Equal(t, http.StatusNotFound, status)
	})
	t.Run("the batch update route", func(t *testing.T) {
		send, db := open(t)
		status, got := send("", http.MethodPatch, `{"name":"patched"}`, k.spelled[0], k.stored[0], k.absent[0])
		require.Equal(t, http.StatusOK, status)
		assert.Equal(t, k.stored[:1], quarrytest.ItemIDs(got.Updated, spelledID))
		require.Len(t, got.Failed, 1)
		assert.Equal(t, k.absent[0], got.Failed[0].ID)
		assert.Equal(t, []string{"patched", "three", "two"}, spelledNames(t, db))
	})
	t.Run("the batch delete route", func(t *testing.T) {
		send, db := open(t)
		status, got := send("", http.MethodDelete, "", k.spelled[0], k.stored[0], k.spelled[2], k.absent[0])
		require.Equal(t, http.StatusOK, status)
		assert.ElementsMatch(t, []string{k.stored[0], k.stored[2]}, quarrytest.ItemIDs(got.Deleted, spelledID))
		require.Len(t, got.Failed, 1)
		assert.Equal(t, k.absent[0], got.Failed[0].ID)
		assert.Equal(t, []string{"two"}, spelledNames(t, db))
	})
}

// reformedKey is a key column type that stores a text it is given in another
// form: the texts given, and as the column stores each.
type reformedKey struct {
	name, column  string
	given, stored []string
}

// reformedKeys are the key columns of engine that store a text in another form.
func reformedKeys(engine kit.Kind) []reformedKey {
	const upper, lower = "A0EEBC99-9C0B-4EF8-BB6D-6BB9BD380A1", "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a1"
	uuids := reformedKey{name: "uuid", column: "UUID",
		given: []string{upper + "1", upper + "2", lower + "3"}, stored: []string{lower + "1", lower + "2", lower + "3"}}
	switch engine {
	case kit.SQLite:
		sqlite := []reformedKey{
			{name: "INTEGER", column: "INTEGER", given: []string{"012", "11.0", "10"}, stored: []string{"12", "11", "10"}},
		}
		return sqlite
	case kit.Cockroach:
		cockroach := []reformedKey{uuids}
		return cockroach
	}
	postgres := []reformedKey{
		uuids,
		{name: "char(n)", column: "character(5)", given: []string{"mno", "jkl ", "ghijk"}, stored: []string{"mno  ", "jkl  ", "ghijk"}},
	}
	return postgres
}

// createKeepsTheFormOfAStoredKey: a create returns each row at its request's
// position with its key as the column stores it, though that is another text
// than the request gave. It asks the database which row is whose only where
// several rows leave one without its request, and nothing where every text
// comes back as given.
func createKeepsTheFormOfAStoredKey(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, k := range reformedKeys(b.Engine) {
			t.Run(k.name, func(t *testing.T) {
				createsReformed(t, b, k)
				createsReformedValues(t, b, k)
			})
		}
	})
}

// spelledTag is a row of sp_tags.
type spelledTag struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

// membershipsMoveTheRowAPairSpells: an update that changes a relation alone
// reports as Changed the rows whose pairs it moved, though a pair spells its
// row's key otherwise than the row does. It sends one statement for each
// change whatever the rows, and asks the database which row a pair is whose
// only where a pair's text is none of theirs.
func membershipsMoveTheRowAPairSpells(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, k := range looseKeys(b.Engine) {
			t.Run(k.name, func(t *testing.T) {
				movesSpelledPairs(t, b, k)
			})
		}
	})
}

func movesSpelledPairs(t *testing.T, b kit.SQLBackend, k looseKey) {
	t.Helper()
	recorder := &kit.StageRecorder{}
	p, db := b.With(kit.Observing(recorder)).Open(t)
	createLooseTypes(t, b, db)
	b.Load(t, db, kit.SQLTable{Name: "sp_rows", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id").Holding(b.Engine, k.column), kit.Column[string]("tenant_id").Required(), kit.Column[string]("name").Required(), kit.Column[*time.Time]("deleted_at"),
	}}, [][]any{{k.stored[0], "t1", "one", nil}, {k.stored[1], "t1", "two", nil}, {k.stored[2], "t1", "three", nil}})
	b.Load(t, db, kit.SQLTable{Name: "sp_tags", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id")}},
		[][]any{{"red"}, {"blue"}})
	b.Load(t, db, kit.SQLTable{Name: "sp_row_tags", Key: []string{"row_id", "tag_id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("row_id").Holding(b.Engine, k.column), kit.Column[string]("tag_id").Required(),
	}}, [][]any{{k.spelled[0], "red"}, {k.spelled[1], "blue"}})
	rowsDef, err := quarry.Define[spelledRow]("sp_rows", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)
	tagsDef, err := quarry.Define[spelledTag]("sp_tags")
	require.NoError(t, err)
	junction := quarry.Junction{Table: "sp_row_tags", Source: []string{"row_id"}, Target: []string{"tag_id"}}
	model, err := quarry.NewModel(quarry.Related(rowsDef, "tags", quarry.ManyToMany(tagsDef, junction, quarry.Writable())))
	require.NoError(t, err)
	rows := quarry.Of(quarrytest.BindModel(t, model, p), rowsDef)
	require.NoError(t, p.Check(t.Context()))
	recorder.Take(t)

	update := func(body string) quarry.UpdateResult[spelledRow] {
		t.Helper()
		parsed, err := rows.Table().ParsePatch([]byte(body))
		require.NoError(t, err)
		everyRow, err := rows.Table().ParseFilter(`{"name":{"$in":["one","two","three"]}}`)
		require.NoError(t, err)
		res, err := rows.Update(t.Context(), parsed, quarry.ByFilter(everyRow), quarry.Scope{Tenant: "t1"})
		require.NoError(t, err)
		return res
	}
	sent := func(relations, asked int) {
		t.Helper()
		counts := stageCounts(recorder.Take(t))
		want := map[string]int{"update/relations": relations}
		if asked > 0 {
			want["update/keys"] = asked
		}
		got := map[string]int{}
		for _, stage := range []string{"update/relations", "update/keys"} {
			if counts[stage] > 0 {
				got[stage] = counts[stage]
			}
		}
		assert.Equal(t, want, got)
	}
	asked := func(i int) int {
		if k.rewritten[i] == k.stored[i] {
			return 0
		}
		return 1
	}

	removed := update(`[{"op":"remove","path":"/tags","value":["red"]}]`)
	assert.Equal(t, k.stored[:1], quarrytest.ItemIDs(removed.Changed, spelledID))
	assert.ElementsMatch(t, k.stored[1:], quarrytest.ItemIDs(removed.Unchanged, spelledID))
	assert.Equal(t, int64(1), removed.RelationRows)
	sent(1, asked(0))

	again := update(`[{"op":"remove","path":"/tags","value":["red"]}]`)
	assert.Empty(t, again.Changed)
	assert.Zero(t, again.RelationRows)
	sent(1, 0)

	replaced := update(`[{"op":"replace","path":"/tags","value":["red"]}]`)
	assert.ElementsMatch(t, k.stored, quarrytest.ItemIDs(replaced.Changed, spelledID))
	assert.Empty(t, replaced.Unchanged)
	assert.Equal(t, int64(4), replaced.RelationRows, "one pair removed and three written")
	sent(2, asked(1))
}

func createsReformed(t *testing.T, b kit.SQLBackend, k reformedKey) {
	t.Helper()
	recorder := &kit.StageRecorder{}
	p, db := b.With(kit.Observing(recorder)).Open(t)
	columns := []kit.SQLColumn{
		kit.Column[string]("id").Holding(b.Engine, k.column), kit.Column[string]("tenant_id").Required(), kit.Column[string]("name").Required(), kit.Column[*time.Time]("deleted_at"),
	}
	b.Load(t, db, kit.SQLTable{Name: "sp_rows", Key: []string{"id"}, Columns: columns}, nil)
	rows, err := quarry.New[spelledRow](p, "sp_rows", quarry.TenantColumn("tenant_id"), quarry.ClientKeys())
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	named := func(name string, ids ...string) []*quarry.CreateRequest {
		bodies := make([]string, len(ids))
		for i, id := range ids {
			bodies[i] = fmt.Sprintf(`{"id":%q,"name":%q}`, id, name)
		}
		batch := kit.Batch(t, rows, "["+strings.Join(bodies, ",")+"]")
		return batch
	}
	t1 := quarry.Scope{Tenant: "t1"}
	removed := func() {
		t.Helper()
		dbtest.Exec(t, db, "DELETE FROM sp_rows")
		recorder.Take(t)
	}
	removed()

	one, err := rows.Create(t.Context(), named("one", k.given[0]), t1)
	require.NoError(t, err)
	assert.Equal(t, k.stored[:1], quarrytest.ItemIDs(one.Created, spelledID))
	assert.Equal(t, map[string]int{"create/insert": 1}, stageCounts(recorder.Take(t)))
	removed()

	several, err := rows.Create(t.Context(), named("several", k.given...), t1)
	require.NoError(t, err)
	assert.Equal(t, k.stored, quarrytest.ItemIDs(several.Created, spelledID))
	assert.Equal(t, map[string]int{"create/insert": 1, "create/keys": 1}, stageCounts(recorder.Take(t)))
	removed()

	asStored, err := rows.Create(t.Context(), named("as stored", k.stored...), t1)
	require.NoError(t, err)
	assert.Equal(t, k.stored, quarrytest.ItemIDs(asStored.Created, spelledID))
	assert.Equal(t, map[string]int{"create/insert": 1}, stageCounts(recorder.Take(t)))
	removed()

	admitting := quarry.Scope{Tenant: "t1", Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
		{Field: "name", Operator: filter.OpEq, Value: "admitted"},
	}}}
	admitted, err := rows.Create(t.Context(), named("admitted", k.given...), admitting)
	require.NoError(t, err)
	assert.Equal(t, k.stored, quarrytest.ItemIDs(admitted.Created, spelledID))
	removed()
	_, err = rows.Create(t.Context(), named("refused", k.given...), admitting)
	requireRowCode(t, err, quarryerr.CodePatchPolicyValue, 0)
	assert.Empty(t, spelledNames(t, db))
}

// reformedValue is a row of sp_values, whose key the database fills: an insert
// that skips conflicts tells its rows by their codes.
type reformedValue struct {
	ID       int64  `json:"id"   db:"id"        quarry:"filter,sort"`
	TenantID string `json:"-"    db:"tenant_id"`
	Code     string `json:"code" db:"code"      quarry:"filter,sort,patch"`
	Name     string `json:"name" db:"name"      quarry:"filter,sort,patch"`
}

// createsReformedValues: a create that skips conflicts on a unique constraint
// tells the rows it inserted by the constraint's columns, stored in another
// form than given, where the database fills their keys.
func createsReformedValues(t *testing.T, b kit.SQLBackend, k reformedKey) {
	t.Helper()
	p, db := b.Open(t)
	key := map[kit.Kind]string{
		kit.SQLite:    "id INTEGER PRIMARY KEY",
		kit.Postgres:  "id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY",
		kit.Cockroach: "id INT8 PRIMARY KEY DEFAULT unique_rowid()",
	}[b.Engine]
	dbtest.Exec(t, db, "CREATE TABLE sp_values ("+key+", tenant_id TEXT NOT NULL, code "+k.column+" NOT NULL, name TEXT NOT NULL, CONSTRAINT sp_values_code UNIQUE (tenant_id, code))")
	rows, err := quarry.New[reformedValue](p, "sp_values", quarry.TenantColumn("tenant_id"), quarry.Unique("sp_values_code", "tenant_id", "code"), quarry.DatabaseKeys())
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	bodies := make([]string, len(k.given))
	for i, code := range k.given {
		bodies[i] = fmt.Sprintf(`{"code":%q,"name":"n%d"}`, code, i)
	}
	batch := kit.Batch(t, rows, "["+strings.Join(bodies, ",")+"]")
	created, err := rows.Create(t.Context(), batch, quarry.Scope{Tenant: "t1"}, quarry.OnConflict("sp_values_code", quarry.SkipExisting()))
	require.NoError(t, err)
	assert.Equal(t, k.stored, quarrytest.ItemIDs(created.Created, func(v reformedValue) string { return v.Code }))
	assert.Equal(t, []string{"n0", "n1", "n2"}, quarrytest.ItemIDs(created.Created, func(v reformedValue) string { return v.Name }))
}
