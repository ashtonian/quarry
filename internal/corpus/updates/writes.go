//go:build integration

package updates

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
)

// The write seam's cases: inserts and deletes run through a provider's
// executor (kit.Seam) against the descriptor the engine built for a
// resource, as the verbs that send them will, and the conflicts every
// write reports alike.

// writeItem is a row of write_items: a key, a SKU the table holds unique
// under writeSKU, and a name.
type writeItem struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	SKU  string `json:"sku"  db:"sku"  quarry:"filter,patch"`
	Name string `json:"name" db:"name" quarry:"filter,patch"`
}

func writeItemID(item writeItem) string { return item.ID }

// rankedItem is a row of write_ranks, whose rank is unique.
type rankedItem struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Rank int64  `json:"rank" db:"rank"`
	Name string `json:"name" db:"name" quarry:"filter,patch"`
}

// writeRank is the name of write_ranks' unique constraint of its rank.
const writeRank = "write_ranks_rank"

// writeSKU is write_items' unique constraint over sku.
const writeSKU = "write_items_sku"

// writeItemsTable is write_items as a fixture declares it.
func writeItemsTable() kit.SQLTable {
	table := kit.SQLTable{Name: "write_items", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id").Required(), kit.Column[string]("sku").Required(), kit.Column[string]("name").Required(),
	}, Unique: []kit.SQLUnique{{Name: writeSKU, Columns: []string{"sku"}}}}
	return table
}

// openWrites opens a fresh database on b whose write_items holds w1 (SKU
// a, "one") and w2 (SKU b, "two"), with the resource over it checked, as
// main checks it before serving: the seam, its constraints read
// (kit.Seam.Constraints), the resource, and what the requests it hands the
// executor are typed by.
func openWrites(t *testing.T, b kit.SQLBackend) (*kit.Seam, *quarry.Resource[writeItem], core.Catalog) {
	t.Helper()
	s := b.OpenSeam(t, core.DefaultSettleTimeout)
	r := quarry.MustNew[writeItem](s.Provider, "write_items", quarry.Unique(writeSKU, "sku"))
	b.Load(t, s.DB, writeItemsTable(), [][]any{{"w1", "a", "one"}, {"w2", "b", "two"}})
	require.NoError(t, s.Provider.Check(t.Context()))
	catalog := s.Catalog(t, "write_items")
	s.Constraints(t, "write_items")
	return s, r, catalog
}

// insertRequest is an insert of rows into the resource declared on
// write_items, each a key, a SKU and a name.
func insertRequest(t *testing.T, s *kit.Seam, catalog core.Catalog, rows ...[]any) backend.InsertRequest {
	t.Helper()
	req := backend.InsertRequest{Resource: s.Descriptor(t, "write_items"), Columns: []string{"id", "sku", "name"}, Rows: rows, Catalog: catalog, Constraints: s.Constraints(t, "write_items")}
	return req
}

// writtenRows are the rows an executor handed a write's sink, each the
// text of the resource's Columns, by column, in the parts' order; first
// and sizes hold each part's first request row and its rows.
type writtenRows struct {
	columns []string
	rows    []map[string]string
	first   []int
	sizes   []int
	resets  int
	// locked are the keys of the rows a delete's Lock returned: write_items'
	// key is its text id.
	locked []core.Key
}

func newWrittenRows(desc *backend.Resource) *writtenRows {
	written := &writtenRows{columns: desc.Columns}
	return written
}

func (w *writtenRows) Inserted(first int, rows backend.Rows) error {
	before := len(w.rows)
	err := w.scan(rows)
	w.first = append(w.first, first)
	w.sizes = append(w.sizes, len(w.rows)-before)
	return err
}

// Keys refuses: the sink keeps its rows as text, and the executor cases
// that drive it write no pairs, which a resource's create writes.
func (w *writtenRows) Keys() ([]core.Key, error) {
	err := errors.New("corpus: the executor cases write no pairs")
	return nil, err
}

func (w *writtenRows) RelationRows(int64) {}

// Reread refuses, as Keys does.
func (w *writtenRows) Reread(backend.Rows) error {
	err := errors.New("corpus: the executor cases write no pairs")
	return err
}

// Admitted refuses, as Keys does: the executor cases insert under no
// policy.
func (w *writtenRows) Admitted() error {
	err := errors.New("corpus: the executor cases insert under no policy")
	return err
}

func (w *writtenRows) Deleted(rows backend.Rows) error {
	err := w.scan(rows)
	return err
}

// Pair asks nothing: the executor cases compare rows by their stored text.
func (w *writtenRows) Pair(backend.CompareTexts) error { return nil }

func (w *writtenRows) Judge() error { return nil }

// Locked keeps the ids of the rows a delete's Lock returned, each row its
// key column alone.
func (w *writtenRows) Locked(rows backend.Rows) error {
	w.locked = nil
	for rows.Next() {
		var id any
		err := rows.Scan(&id)
		if err != nil {
			return err
		}
		w.locked = append(w.locked, core.Key{valueText(id)})
	}
	err := rows.Err()
	return err
}

func (w *writtenRows) LockedKeys() ([]core.Key, error) {
	return w.locked, nil
}

func (w *writtenRows) Reset() {
	w.rows, w.first, w.sizes, w.locked = nil, nil, nil, nil
	w.resets++
}

// scan keeps each of rows as text, whatever Go type the driver scans its
// values as.
func (w *writtenRows) scan(rows backend.Rows) error {
	for rows.Next() {
		values := make([]any, len(w.columns))
		dest := make([]any, len(w.columns))
		for i := range values {
			dest[i] = &values[i]
		}
		err := rows.Scan(dest...)
		if err != nil {
			return err
		}
		row := make(map[string]string, len(w.columns))
		for i, c := range w.columns {
			row[c] = valueText(values[i])
		}
		w.rows = append(w.rows, row)
	}
	err := rows.Err()
	return err
}

// valueText is v, a scanned value, as text.
func valueText(v any) string {
	raw, isBytes := v.([]byte)
	if isBytes {
		text := string(raw)
		return text
	}
	text := fmt.Sprint(v)
	return text
}

// requestRows are the request rows each kept row was written from, by
// the parts' first rows: a part's rows are its request rows in order, as
// a part is when the database fills the keys.
func (w *writtenRows) requestRows() []int {
	var rows []int
	for p, first := range w.first {
		for i := range w.sizes[p] {
			rows = append(rows, first+i)
		}
	}
	return rows
}

// byID is the rows by their id column.
func (w *writtenRows) byID() map[string]map[string]string {
	out := make(map[string]map[string]string, len(w.rows))
	for _, row := range w.rows {
		out[row["id"]] = row
	}
	return out
}

// storedIDs are the ids of write_items' rows, as r lists them.
func storedIDs(t *testing.T, r *quarry.Resource[writeItem]) []string {
	t.Helper()
	page := kit.ListPage(t, r, kit.ListAll(t, r), quarry.Scope{})
	ids := kit.SortedIDs(page.Items, writeItemID)
	return ids
}

// insertReturnsTheRows: an insert hands the sink every row it wrote, as
// stored, and the table holds them.
func insertReturnsTheRows(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		s, r, catalog := openWrites(t, b)
		req := insertRequest(t, s, catalog, []any{"w3", "c", "three"}, []any{"w4", "d", "four"})
		sink := newWrittenRows(req.Resource)
		require.NoError(t, s.Exec.Insert(t.Context(), req, nil, sink))
		assert.Equal(t, map[string]map[string]string{
			"w3": {"id": "w3", "sku": "c", "name": "three"},
			"w4": {"id": "w4", "sku": "d", "name": "four"},
		}, sink.byID())
		assert.Equal(t, []int{0}, sink.first, "one statement of both rows")
		assert.Equal(t, []string{"w1", "w2", "w3", "w4"}, storedIDs(t, r))

		none := newWrittenRows(req.Resource)
		require.NoError(t, s.Exec.Insert(t.Context(), insertRequest(t, s, catalog), nil, none))
		assert.Empty(t, none.first, "an insert of no rows runs nothing")
	})
}

// insertConflicts: a row whose key or declared unique value a row holds,
// the insert's own earlier rows included, fails the insert with the same
// *ConstraintError on every provider, and nothing it wrote is kept.
func insertConflicts(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		s, r, catalog := openWrites(t, b)
		key := kit.Conflict{Table: "write_items", Kind: quarryerr.ConstraintUnique, Key: true, Columns: []string{"id"}}
		sku := kit.Conflict{Table: "write_items", Kind: quarryerr.ConstraintUnique, Constraint: writeSKU, Columns: []string{"sku"}}
		at := func(c kit.Conflict, index int) kit.Conflict {
			c.Index = index
			return c
		}
		for _, tc := range []struct {
			name string
			rows [][]any
			want kit.Conflict
		}{
			{"a held key", [][]any{{"w1", "z", "again"}}, at(key, 0)},
			{"a held unique value", [][]any{{"w9", "a", "again"}}, at(sku, 0)},
			{"the batch's own key", [][]any{{"w8", "y", "eight"}, {"w8", "x", "again"}}, at(key, -1)},
			{"the batch's own unique value", [][]any{{"w8", "y", "eight"}, {"w9", "y", "nine"}}, at(sku, -1)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := insertRequest(t, s, catalog, tc.rows...)
				err := s.Exec.Insert(t.Context(), req, nil, newWrittenRows(req.Resource))
				assert.Equal(t, tc.want, kit.ConflictOf(t, err, "insert"))
				assert.Equal(t, []string{"w1", "w2"}, storedIDs(t, r), "nothing is written")
			})
		}
	})
}

// insertChunksAtTheParameterBudget: an insert's rows go in as few
// statements as the parameter budget allows, each an insert stage of the
// create: one for 500 rows on PostgreSQL and CockroachDB, which bind an array
// per column, and on SQLite as many as the rows a budget's parameters hold
// take.
func insertChunksAtTheParameterBudget(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		recorder := &kit.StageRecorder{}
		s, r, catalog := openWrites(t, b.With(kit.Observing(recorder)))
		recorder.Take(t)
		rows := make([][]any, 500)
		for i := range rows {
			id := fmt.Sprintf("n%03d", i)
			rows[i] = []any{id, id, "bulk"}
		}
		for _, tc := range []struct {
			name   string
			budget int
		}{
			{"the dialect's budget", 0},
			{"a budget of 30 parameters", 30},
		} {
			t.Run(tc.name, func(t *testing.T) {
				req := insertRequest(t, s, catalog, rows...)
				req.MaxParameters = tc.budget
				sink := newWrittenRows(req.Resource)
				require.NoError(t, s.Exec.Insert(t.Context(), req, nil, sink))
				assert.Len(t, sink.rows, len(rows))
				want := 1
				if b.Engine == kit.SQLite {
					budget := tc.budget
					if budget == 0 {
						budget = b.Dialect.MaxParams()
					}
					perStatement := budget / len(req.Columns)
					want = (len(rows) + perStatement - 1) / perStatement
				}
				inserts := kit.StagesNamed(recorder.Take(t), quarry.OperationCreate, observe.StageInsert)
				assert.Len(t, inserts, want, "insert statements")
				assert.Len(t, sink.first, want, "a part per statement")

				bulk := deleteRequest(t, s, catalog, r, map[string]any{"name": "bulk"})
				require.NoError(t, s.Exec.Delete(t.Context(), bulk, newWrittenRows(bulk.Resource)))
				recorder.Take(t)
			})
		}
	})
}

// deleteRequest is a delete from write_items of the rows f, a filter of
// the resource's, selects; keys, when given, are the keys it names.
func deleteRequest(t *testing.T, s *kit.Seam, catalog core.Catalog, r *quarry.Resource[writeItem], f map[string]any, keys ...string) backend.DeleteRequest {
	t.Helper()
	parsed, err := r.Table().ParseFilterMap(f)
	require.NoError(t, err)
	req := backend.DeleteRequest{Resource: s.Descriptor(t, "write_items"), Where: parsed.AST(), Catalog: catalog, Constraints: s.Constraints(t, "write_items")}
	for _, k := range keys {
		req.Keys = append(req.Keys, core.Key{k})
	}
	return req
}

// writesInTheCallersTransaction: an insert and a delete in a transaction
// the caller holds run under a savepoint of it, so one that fails leaves
// the transaction usable, holding what it wrote before, and what the
// transaction commits is kept.
func writesInTheCallersTransaction(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		s, r, catalog := openWrites(t, b)
		ctx := t.Context()
		tx, err := s.Database.Begin(ctx, 1)
		require.NoError(t, err)
		defer func() { require.NoError(t, tx.Rollback(ctx)) }()
		in := s.Database.Join(tx)

		first := insertRequest(t, s, catalog, []any{"w3", "c", "three"})
		require.NoError(t, in.Insert(ctx, first, nil, newWrittenRows(first.Resource)))
		held := insertRequest(t, s, catalog, []any{"w4", "c", "four"})
		err = in.Insert(ctx, held, nil, newWrittenRows(held.Resource))
		want := kit.Conflict{Table: "write_items", Kind: quarryerr.ConstraintUnique, Constraint: writeSKU, Columns: []string{"sku"}, Index: 0}
		assert.Equal(t, want, kit.ConflictOf(t, err, "insert"), "the value the transaction's own insert wrote")
		del := deleteRequest(t, s, catalog, r, map[string]any{"id": "w1"}, "w1")
		require.NoError(t, in.Delete(ctx, del, newWrittenRows(del.Resource)), "the transaction is still usable")
		require.NoError(t, tx.Commit(ctx))
		assert.Equal(t, []string{"w2", "w3"}, storedIDs(t, r))
	})
}

// deleteReturnsTheRows: a delete by keys or by a filter removes the rows
// it selects and hands the sink each as it stood; a filter's bound refuses
// a delete of more rows with ErrTooManyRows, deleting none.
func deleteReturnsTheRows(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		s, r, catalog := openWrites(t, b)
		ctx := t.Context()

		bounded := deleteRequest(t, s, catalog, r, map[string]any{"id": map[string]any{"$in": []string{"w1", "w2"}}})
		bounded.MaxRows = 1
		err := s.Exec.Delete(ctx, bounded, newWrittenRows(bounded.Resource))
		require.ErrorIs(t, err, quarry.ErrTooManyRows)
		assert.Equal(t, []string{"w1", "w2"}, storedIDs(t, r), "a delete past its bound deletes nothing")

		byKey := deleteRequest(t, s, catalog, r, map[string]any{"id": "w1"}, "w1")
		sink := newWrittenRows(byKey.Resource)
		require.NoError(t, s.Exec.Delete(ctx, byKey, sink))
		assert.Equal(t, []map[string]string{{"id": "w1", "sku": "a", "name": "one"}}, sink.rows)
		assert.Equal(t, []string{"w2"}, storedIDs(t, r))

		byFilter := deleteRequest(t, s, catalog, r, map[string]any{"name": "two"})
		byFilter.MaxRows = 1
		sink = newWrittenRows(byFilter.Resource)
		require.NoError(t, s.Exec.Delete(ctx, byFilter, sink))
		assert.Equal(t, []map[string]string{{"id": "w2", "sku": "b", "name": "two"}}, sink.rows, "a filter within its bound")
		assert.Empty(t, storedIDs(t, r))

		sink = newWrittenRows(byFilter.Resource)
		require.NoError(t, s.Exec.Delete(ctx, byFilter, sink))
		assert.Empty(t, sink.rows, "a target of no rows deletes nothing")

		req := insertRequest(t, s, catalog, []any{"w5", "a", "reused"})
		require.NoError(t, s.Exec.Insert(ctx, req, nil, newWrittenRows(req.Resource)), "a deleted row's unique value is free")
	})
}

// updateUniqueConflicts: an update writing a value a declared unique
// constraint holds fails with the same *ConstraintError on every provider,
// writing nothing, and in the caller's transaction leaves it usable.
func updateUniqueConflicts(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		s, r, _ := openWrites(t, b)
		ctx := t.Context()
		toA, err := r.Table().ParseMergePatch([]byte(`{"sku":"a"}`))
		require.NoError(t, err)
		toC, err := r.Table().ParseMergePatch([]byte(`{"sku":"c"}`))
		require.NoError(t, err)
		want := kit.Conflict{Table: "write_items", Kind: quarryerr.ConstraintUnique, Constraint: writeSKU, Columns: []string{"sku"}, Members: []string{"sku"}, Index: -1}
		skus := func(t *testing.T) []string {
			t.Helper()
			page := kit.ListPage(t, r, kit.ListAll(t, r), quarry.Scope{})
			out := make([]string, len(page.Items))
			for i, item := range page.Items {
				out[i] = item.ID + "=" + item.SKU
			}
			slices.Sort(out)
			return out
		}

		_, err = r.Update(ctx, toA, quarry.ByID("w2"), quarry.Scope{})
		assert.Equal(t, want, kit.ConflictOf(t, err, "owner"))
		assert.Equal(t, []string{"w1=a", "w2=b"}, skus(t), "nothing is written")

		_, err = r.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{"w1"}, Patch: toC}, {Key: quarry.Key{"w2"}, Patch: toC}}, quarry.Scope{})
		assert.Equal(t, want, kit.ConflictOf(t, err, "owner"), "the batch's own rows")
		assert.Equal(t, []string{"w1=a", "w2=b"}, skus(t), "nothing is written")

		t.Run("a unique column shifted, row by row", func(t *testing.T) {
			updateShiftsAUniqueColumn(t, b, s)
		})

		t.Run("in the caller's transaction", func(t *testing.T) {
			tx, err := s.Provider.Begin(ctx)
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback(ctx)) }()
			scoped, err := r.In(tx)
			require.NoError(t, err)
			_, err = scoped.Update(ctx, toA, quarry.ByID("w2"), quarry.Scope{})
			assert.Equal(t, want, kit.ConflictOf(t, err, "owner"))
			res, err := scoped.Update(ctx, toC, quarry.ByID("w2"), quarry.Scope{})
			require.NoError(t, err, "the transaction is still usable")
			require.Len(t, res.Changed, 1)
			assert.Equal(t, "c", res.Changed[0].SKU)
			require.NoError(t, tx.Commit(ctx))
			assert.Equal(t, []string{"w1=a", "w2=c"}, skus(t))
		})
	})
}

// updateShiftsAUniqueColumn: an update moving every target's unique value
// one up is refused where a target takes the value another holds until its
// own turn, as every database checks a constraint not deferred row by row,
// and writes nothing.
func updateShiftsAUniqueColumn(t *testing.T, b kit.SQLBackend, s *kit.Seam) {
	ctx := t.Context()
	ranks := quarry.MustNew[rankedItem](s.Provider, "write_ranks", quarry.Unique(writeRank, "rank"))
	table := kit.SQLTable{Name: "write_ranks", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id").Required(), kit.Column[int64]("rank").Required(), kit.Column[string]("name").Required(),
	}, Unique: []kit.SQLUnique{{Name: writeRank, Columns: []string{"rank"}}}}
	b.Load(t, s.DB, table, [][]any{{"r1", int64(1), "one"}, {"r2", int64(2), "two"}})
	require.NoError(t, s.Provider.Check(ctx))
	renamed, err := ranks.Table().ParseMergePatch([]byte(`{"name":"moved"}`))
	require.NoError(t, err)
	all, err := ranks.Table().ParseFilter(`{"name":{"$in":["one","two"]}}`)
	require.NoError(t, err)

	_, err = ranks.Update(ctx, renamed, quarry.ByFilter(all), quarry.Scope{}, quarry.Increment("rank"))
	want := kit.Conflict{Table: "write_ranks", Kind: quarryerr.ConstraintUnique, Constraint: writeRank, Columns: []string{"rank"}, Index: -1}
	assert.Equal(t, want, kit.ConflictOf(t, err, "owner"), "r1 takes the rank r2 holds until its own turn")
	page := kit.ListPage(t, ranks, kit.ListAll(t, ranks), quarry.Scope{})
	got := make([]string, len(page.Items))
	for i, item := range page.Items {
		got[i] = item.ID + "=" + strconv.FormatInt(item.Rank, 10)
	}
	slices.Sort(got)
	assert.Equal(t, []string{"r1=1", "r2=2"}, got, "nothing is written")
}

// uniqueItem is a row of a table catalogUniqueRefusals declares a unique
// constraint of.
type uniqueItem struct {
	ID   string `json:"id"   db:"id"`
	SKU  string `json:"sku"  db:"sku"`
	Name string `json:"name" db:"name"`
}

// catalogUniqueRefusals: a SQL provider's check refuses a declared unique
// constraint no unique index of its table holds under its name and over
// its columns, with a *DeclarationError naming both, and takes one held
// under its name, or under none, as SQLite holds a UNIQUE clause's; a
// provider opened with SkipCatalogCheck judges none.
func catalogUniqueRefusals(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		q := b.Dialect.QuoteIdent
		create := func(t *testing.T, b kit.SQLBackend) (*quarry.Provider, func(table string, columns ...string)) {
			t.Helper()
			p, db := b.Open(t)
			for _, stmt := range []string{
				"CREATE TABLE " + q("cu_missing") + " (id TEXT PRIMARY KEY, sku TEXT, name TEXT)",
				"CREATE TABLE " + q("cu_renamed") + " (id TEXT PRIMARY KEY, sku TEXT, name TEXT)",
				"CREATE UNIQUE INDEX " + q("cu_renamed_other") + " ON " + q("cu_renamed") + " (sku)",
				"CREATE TABLE " + q("cu_widened") + " (id TEXT PRIMARY KEY, sku TEXT, name TEXT, CONSTRAINT " + q("cu_widened_sku") + " UNIQUE (sku, name))",
				"CREATE TABLE " + q("cu_held") + " (id TEXT PRIMARY KEY, sku TEXT, name TEXT, CONSTRAINT " + q("cu_held_sku") + " UNIQUE (sku))",
				"CREATE TABLE " + q("cu_indexed") + " (id TEXT PRIMARY KEY, sku TEXT, name TEXT)",
				"CREATE UNIQUE INDEX " + q("cu_indexed_sku") + " ON " + q("cu_indexed") + " (name, sku)",
			} {
				_, err := db.ExecContext(t.Context(), stmt)
				require.NoError(t, err, stmt)
			}
			declare := func(table string, columns ...string) {
				quarry.MustNew[uniqueItem](p, table, quarry.Unique(table+"_sku", columns...))
			}
			return p, declare
		}
		heldKey := "cu_missing_pkey (id), the key"
		renamedHeld := "cu_renamed_other (sku), cu_renamed_pkey (id), the key"
		if b.Engine == kit.SQLite {
			// SQLite names no index of a clause, the key's among them.
			heldKey = "(id), the key"
			renamedHeld = "cu_renamed_other (sku), (id), the key"
		}

		t.Run("refused", func(t *testing.T) {
			p, declare := create(t, b)
			for _, table := range []string{"cu_missing", "cu_renamed", "cu_widened", "cu_held"} {
				declare(table, "sku")
			}
			declare("cu_indexed", "sku", "name")
			err := p.Check(t.Context())
			require.Error(t, err)
			wantWidened := `quarry: cu_widened: declares Unique("cu_widened_sku", "sku"), which table cu_widened does not hold: its unique index cu_widened_sku is over (sku, name)`
			if b.Engine == kit.SQLite {
				// SQLite keeps no name of a UNIQUE clause's index.
				wantWidened = `quarry: cu_widened: declares Unique("cu_widened_sku", "sku"), which table cu_widened does not hold: no unique index of its holds it; it holds (id), the key, (sku, name)`
			}
			assert.Equal(t, []string{
				`quarry: cu_missing: declares Unique("cu_missing_sku", "sku"), which table cu_missing does not hold: no unique index of its holds it; it holds ` + heldKey,
				`quarry: cu_renamed: declares Unique("cu_renamed_sku", "sku"), which table cu_renamed does not hold: no unique index of its holds it; it holds ` + renamedHeld,
				wantWidened,
			}, strings.Split(err.Error(), "\n"), "a held constraint, named or over its columns in another order, is taken")
			declaration, ok := errors.AsType[*quarryerr.DeclarationError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, "cu_missing", declaration.Resource)
			assert.Equal(t, "cu_missing", declaration.Table)
			assert.Equal(t, `Unique("cu_missing_sku", "sku")`, declaration.Declared)
		})
		t.Run("skipped", func(t *testing.T) {
			p, declare := create(t, b.With(kit.SkipCatalogCheck()))
			for _, table := range []string{"cu_missing", "cu_renamed", "cu_widened"} {
				declare(table, "sku")
			}
			require.NoError(t, p.Check(t.Context()), "SkipCatalogCheck judges no constraint")
		})
	})
}

// serialItem is a row of wk_serials, whose key the database fills.
type serialItem struct {
	ID   int64  `json:"id"   db:"id"`
	Name string `json:"name" db:"name"`
}

// insertDatabaseKeys: an insert of rows whose key the database fills hands
// the sink each row with the key it was given, told apart by the
// statement that wrote it where RETURNING keeps no order (SQLite,
// CockroachDB: a statement per row) and by its order where it does
// (PostgreSQL: one statement).
func insertDatabaseKeys(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		recorder := &kit.StageRecorder{}
		s := b.With(kit.Observing(recorder)).OpenSeam(t, core.DefaultSettleTimeout)
		key := map[kit.Kind]string{
			kit.SQLite:    "id INTEGER PRIMARY KEY",
			kit.Postgres:  "id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY",
			kit.Cockroach: "id INT8 PRIMARY KEY DEFAULT unique_rowid()",
		}[b.Engine]
		dbtest.Exec(t, s.DB, "CREATE TABLE wk_serials ("+key+", name TEXT NOT NULL)")
		quarry.MustNew[serialItem](s.Provider, "wk_serials", quarry.DatabaseKeys())
		require.NoError(t, s.Provider.Check(t.Context()))
		recorder.Take(t)

		req := backend.InsertRequest{Resource: s.Descriptor(t, "wk_serials"), Columns: []string{"name"}, Rows: [][]any{{"a"}, {"b"}, {"c"}}, Catalog: s.Catalog(t, "wk_serials")}
		require.True(t, req.DatabaseKeys())
		sink := newWrittenRows(req.Resource)
		require.NoError(t, s.Exec.Insert(t.Context(), req, nil, sink))
		require.Len(t, sink.rows, 3)
		ids := map[string]bool{}
		for i, at := range sink.requestRows() {
			row := sink.rows[i]
			assert.Equal(t, req.Rows[at][0], row["name"], "row %d is the request's row %d", i, at)
			assert.NotEmpty(t, row["id"])
			ids[row["id"]] = true
		}
		assert.Len(t, ids, 3, "each row its own key")
		statements := 3
		if b.Engine == kit.Postgres {
			statements = 1
		}
		assert.Len(t, kit.StagesNamed(recorder.Take(t), quarry.OperationCreate, observe.StageInsert), statements)
	})
}

// insertStoresEveryKind: an insert stores a value of every kind of column
// a patch writes, each in its storage form as a create composes it
// (corevalue.StorageValue), as the fixture's own insert stores it: as one
// row, whose values bind one by one, and as several, whose columns bind as
// arrays on PostgreSQL and CockroachDB. The resource reads each row back alike.
func insertStoresEveryKind(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		s := b.OpenSeam(t, core.DefaultSettleTimeout)
		f := storedPatchFixtureOn(t, b, s.Provider, s.DB)
		require.NoError(t, s.Provider.Check(t.Context()))
		f.reset(t, storedPatchCase{})
		want := f.row(t)
		wantItems := kit.ListPage(t, f.r, kit.ListAll(t, f.r), quarry.Scope{}).Items
		dbtest.Exec(t, s.DB, "DELETE FROM patch_rows")

		desc := s.Descriptor(t, "patch_rows")
		values := kit.RecordRows(t, f.table, []storedPatchRow{storedPatchSeed()})[0]
		columns := make([]string, len(f.table.Columns))
		for i, c := range f.table.Columns {
			columns[i] = c.Name
			at := slices.IndexFunc(desc.TableColumns, func(dc backend.Column) bool {
				named := dc.Name == c.Name
				return named
			})
			require.GreaterOrEqual(t, at, 0, "column %s", c.Name)
			stored, err := corevalue.StorageValue(desc.TableColumns[at].Type, values[i])
			require.NoError(t, err, "column %s", c.Name)
			values[i] = stored
		}
		id := slices.Index(columns, "id")
		for _, count := range []int64{1, 3} {
			dbtest.Exec(t, s.DB, "DELETE FROM patch_rows")
			rows := make([][]any, count)
			wantListed := make([]storedPatchRow, count)
			for i := range rows {
				rows[i] = slices.Clone(values)
				rows[i][id] = int64(i) + 1
				wantListed[i] = wantItems[0]
				wantListed[i].ID = int64(i) + 1
			}
			req := backend.InsertRequest{Resource: desc, Columns: columns, Rows: rows, Catalog: s.Catalog(t, desc.Table)}
			require.NoError(t, s.Exec.Insert(t.Context(), req, nil, newWrittenRows(desc)))
			for i := range count {
				got := f.rowWithID(t, i+1)
				got["id"] = want["id"]
				for _, c := range f.table.Columns {
					assert.Equal(t, want[c.Name], got[c.Name], "column %s of row %d of %d", c.Name, i+1, count)
				}
			}
			assert.Equal(t, wantListed, kit.ListPage(t, f.r, kit.ListAll(t, f.r), quarry.Scope{}).Items)
		}
	})
}

// writeStages: an insert's statements are stages of operation create, a
// delete's of operation delete, each naming the resource's table.
func writeStages(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		recorder := &kit.StageRecorder{}
		s, r, catalog := openWrites(t, b.With(kit.Observing(recorder)))
		recorder.Take(t)
		ctx := t.Context()

		insert := insertRequest(t, s, catalog, []any{"w3", "c", "three"})
		require.NoError(t, s.Exec.Insert(ctx, insert, nil, newWrittenRows(insert.Resource)))
		stages := recorder.Take(t)
		inserts := kit.StagesNamed(stages, quarry.OperationCreate, observe.StageInsert)
		require.Len(t, inserts, 1)
		assert.Equal(t, "write_items", inserts[0].Table)
		assert.Equal(t, int64(1), inserts[0].Rows, "the rows the insert wrote")

		del := deleteRequest(t, s, catalog, r, map[string]any{"id": "w3"}, "w3")
		require.NoError(t, s.Exec.Delete(ctx, del, newWrittenRows(del.Resource)))
		stages = recorder.Take(t)
		deletes := kit.StagesNamed(stages, quarry.OperationDelete, observe.StageDelete)
		require.Len(t, deletes, 1)
		assert.Equal(t, "write_items", deletes[0].Table)
		assert.Equal(t, int64(1), deletes[0].Rows, "the rows the delete removed")
		for _, stage := range stages {
			assert.Contains(t, []quarry.Operation{quarry.OperationDelete, observe.OperationTransaction}, stage.Operation, "stage %s", stage.Name)
		}
	})
}
