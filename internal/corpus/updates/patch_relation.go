//go:build integration

package updates

import (
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// The cases of patch's relation statements (patchsql.RenderRelationOp),
// executed on the engine and the pairs they leave read back. Owners are
// integers, targets and tenants UUIDs (PostgreSQL's uuid, SQLite's text)
// given as Go strings, as a resource's string key of a uuid column is.

const (
	tagA     = "00000000-0000-0000-0000-00000000000a"
	tagB     = "00000000-0000-0000-0000-00000000000b"
	tagC     = "00000000-0000-0000-0000-00000000000c"
	tagGone  = "00000000-0000-0000-0000-00000000000d" // a deleted tag
	tenant1  = "00000000-0000-0000-0000-000000000101"
	tenant2  = "00000000-0000-0000-0000-000000000102"
	tagOther = "00000000-0000-0000-0000-0000000000e0" // another tenant's tag
)

// relationTablesOn creates widgets (id, tenant_id), tags (id, tenant_id,
// deleted_at) and widget_tags (widget_id, tag_id, tenant_id), the pair
// table keyed on (widget_id, tag_id), on an engine. On PostgreSQL the pair
// table's target and tenant are uuid columns its Go keys give as strings:
// every statement types its values by the columns.
func relationTablesOn(engine kit.Kind) []string {
	if engine == kit.SQLite {
		tables := []string{
			`CREATE TABLE widgets (id INTEGER PRIMARY KEY, tenant_id TEXT NOT NULL)`,
			`CREATE TABLE tags (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, deleted_at TEXT)`,
			`CREATE TABLE widget_tags (widget_id INTEGER NOT NULL, tag_id TEXT NOT NULL, tenant_id TEXT, PRIMARY KEY (widget_id, tag_id))`,
		}
		return tables
	}
	tables := []string{
		`CREATE TABLE widgets (id BIGINT PRIMARY KEY, tenant_id UUID NOT NULL)`,
		`CREATE TABLE tags (id UUID PRIMARY KEY, tenant_id UUID NOT NULL, deleted_at TIMESTAMPTZ)`,
		`CREATE TABLE widget_tags (widget_id BIGINT NOT NULL, tag_id UUID NOT NULL, tenant_id UUID, PRIMARY KEY (widget_id, tag_id))`,
	}
	return tables
}

// relationOpStart is every case's pairs: owner, target, tenant.
func relationOpStart() [][3]any {
	pairs := [][3]any{
		{1, tagA, tenant1}, {1, tagB, tenant1}, {1, tagGone, tenant1}, {2, tagA, tenant1}, {1, tagOther, tenant2},
	}
	return pairs
}

type relationOpCase struct {
	name   string
	verb   patch.RelationVerb
	owners []core.Key
	values []any
	// tenant scopes the pair table to tenant1; guarded reaches targets
	// through the tags table, live ones only.
	tenant, guarded bool
	want            []string
}

// relationOpCases change the pairs of owners through the pair table, and
// give the pairs that remain, as "owner:tag" with tags by their last
// character.
func relationOpCases() []relationOpCase {
	cases := []relationOpCase{
		{"replace sets the owner's pairs", patch.RelationVerbReplace, []core.Key{{1}}, []any{tagB, tagC}, false, false, []string{"1:b", "1:c", "2:a"}},
		{"replace with none clears", patch.RelationVerbReplace, []core.Key{{1}, {2}}, nil, false, false, nil},
		{"add pairs every owner with every value", patch.RelationVerbAdd, []core.Key{{1}, {2}}, []any{tagC}, false, false, []string{"1:a", "1:b", "1:c", "1:d", "1:e0", "2:a", "2:c"}},
		{"add of a pair already there", patch.RelationVerbAdd, []core.Key{{1}}, []any{tagA}, false, false, []string{"1:a", "1:b", "1:d", "1:e0", "2:a"}},
		{"remove", patch.RelationVerbRemove, []core.Key{{1}}, []any{tagA, tagC}, false, false, []string{"1:b", "1:d", "1:e0", "2:a"}},
		{"tenant: replace keeps another tenant's pairs", patch.RelationVerbReplace, []core.Key{{1}}, []any{tagC}, true, false, []string{"1:c", "1:e0", "2:a"}},
		{"tenant: clear keeps another tenant's pairs", patch.RelationVerbReplace, []core.Key{{1}}, nil, true, false, []string{"1:e0", "2:a"}},
		{"tenant: add", patch.RelationVerbAdd, []core.Key{{2}}, []any{tagB}, true, false, []string{"1:a", "1:b", "1:d", "1:e0", "2:a", "2:b"}},
		{"tenant: remove", patch.RelationVerbRemove, []core.Key{{1}}, []any{tagOther, tagA}, true, false, []string{"1:b", "1:d", "1:e0", "2:a"}},
		{"guarded: replace reaches visible targets", patch.RelationVerbReplace, []core.Key{{1}}, []any{tagC, tagGone}, true, true, []string{"1:c", "1:d", "1:e0", "2:a"}},
		{"guarded: add of an invisible target", patch.RelationVerbAdd, []core.Key{{2}}, []any{tagGone, tagOther, tagB}, true, true, []string{"1:a", "1:b", "1:d", "1:e0", "2:a", "2:b"}},
		{"guarded: remove of an invisible target", patch.RelationVerbRemove, []core.Key{{1}}, []any{tagGone, tagA}, true, true, []string{"1:b", "1:d", "1:e0", "2:a"}},
		{"guarded: clear reaches visible targets", patch.RelationVerbReplace, []core.Key{{1}}, nil, true, true, []string{"1:d", "1:e0", "2:a"}},
	}
	return cases
}

func relationOp(tenant, guarded bool, verb patch.RelationVerb, values []any) (patch.RelationPatchOp, patchsql.RelationOptions) {
	rel := &core.RelationSchema{JoinTable: "widget_tags", SourceColumns: []string{"widget_id"}, TargetColumns: []string{"tag_id"}, SourceTypes: []core.TypeInfo{{Type: core.FieldTypeInt, NumberKind: reflect.Int}}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeUUID}}}
	var opts patchsql.RelationOptions
	if tenant {
		rel.TenantColumn = "tenant_id"
		opts.TenantValue = tenant1
	}
	if guarded {
		rel.TargetTable, rel.TargetKeys, rel.TargetTenant = "tags", []string{"id"}, "tenant_id"
		opts.Owner = patchsql.RelationOwner{Table: "widgets", Key: []string{"id"}, Tenant: "tenant_id"}
		opts.TargetVisible = func(alias string, bind func(any) string) (string, error) {
			s := " AND " + alias + ".tenant_id = " + bind(tenant1) + " AND " + alias + ".deleted_at IS NULL"
			return s, nil
		}
	}
	op := patch.RelationPatchOp{Field: "tags", Schema: rel, Verb: verb, Values: values}
	return op, opts
}

// widgetRows is a query of the widgets owners name.
func widgetRows(owners []core.Key) string {
	ids := make([]string, len(owners))
	for i, owner := range owners {
		ids[i] = fmt.Sprint(owner[0])
	}
	query := "SELECT id FROM widgets WHERE id IN (" + strings.Join(ids, ", ") + ")"
	return query
}

// relationDB is the database relation statements execute on.
type relationDB struct {
	db      *sql.DB
	dialect kit.SQLDialect
	tables  []string
}

// create creates the tables, once per test.
func (rdb relationDB) create(t *testing.T) {
	t.Helper()
	for _, stmt := range rdb.tables {
		_, err := rdb.db.ExecContext(t.Context(), stmt)
		require.NoError(t, err, stmt)
	}
}

// reset empties the tables and stores every case's rows. The rows are
// deleted, not the tables dropped: CockroachDB drops a table in the
// background, and a statement right after may still find the dropped one
// by its name.
func (rdb relationDB) reset(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	for _, stmt := range []string{"DELETE FROM widget_tags", "DELETE FROM tags", "DELETE FROM widgets"} {
		_, err := rdb.db.ExecContext(ctx, stmt)
		require.NoError(t, err, stmt)
	}
	ph := rdb.dialect.Placeholder
	for _, w := range [][2]any{{1, tenant1}, {2, tenant1}, {3, tenant1}, {4, tenant1}} {
		_, err := rdb.db.ExecContext(ctx, "INSERT INTO widgets (id, tenant_id) VALUES ("+ph(1)+", "+ph(2)+")", w[0], w[1])
		require.NoError(t, err)
	}
	for _, tag := range [][3]any{{tagA, tenant1, nil}, {tagB, tenant1, nil}, {tagC, tenant1, nil}, {tagGone, tenant1, "2026-01-01"}, {tagOther, tenant2, nil}} {
		_, err := rdb.db.ExecContext(ctx, "INSERT INTO tags (id, tenant_id, deleted_at) VALUES ("+ph(1)+", "+ph(2)+", "+ph(3)+")", tag[0], tag[1], tag[2])
		require.NoError(t, err)
	}
	for _, pair := range relationOpStart() {
		_, err := rdb.db.ExecContext(ctx, "INSERT INTO widget_tags (widget_id, tag_id, tenant_id) VALUES ("+ph(1)+", "+ph(2)+", "+ph(3)+")", pair[0], pair[1], pair[2])
		require.NoError(t, err)
	}
}

func (rdb relationDB) execute(t *testing.T, stmts []patchsql.RelationStatement) {
	t.Helper()
	ctx := t.Context()
	tx, err := rdb.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	for _, st := range stmts {
		_, err := tx.ExecContext(ctx, st.SQL, st.Args...)
		require.NoError(t, err, st.SQL)
	}
	require.NoError(t, tx.Commit())
}

func (rdb relationDB) pairs(t *testing.T) []string {
	t.Helper()
	pairs := dbtest.QueryRows[string](t, rdb.db,
		"SELECT CAST(widget_id AS TEXT) || ':' || CAST(tag_id AS TEXT) FROM widget_tags ORDER BY CAST(widget_id AS TEXT), CAST(tag_id AS TEXT)")
	var out []string
	for _, pair := range pairs {
		owner, tag, _ := strings.Cut(pair, ":")
		out = append(out, owner+":"+strings.TrimLeft(tag[len(tag)-2:], "0"))
	}
	return out
}

// Each case's statements are executed and the pairs left asserted, then a
// limit-sized change of four owners: owners times values pairs, in
// statements whose arguments do not grow with either.
func renderRelationOpExecutes(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		rdb := relationDB{db: b.DB(t), tables: relationTablesOn(b.Engine)}
		rdb.create(t)
		rdb.dialect = kit.PatchDialectOn(t, b, rdb.db)
		for _, tc := range relationOpCases() {
			t.Run(tc.name, func(t *testing.T) {
				rdb.reset(t)
				op, opts := relationOp(tc.tenant, tc.guarded, tc.verb, tc.values)
				stmts, err := patchsql.RenderRelationOp(op, rdb.dialect, tc.owners, opts)
				require.NoError(t, err)
				rdb.execute(t, stmts)
				assert.Equal(t, tc.want, rdb.pairs(t))

				rdb.reset(t)
				opts.OwnerRows = widgetRows(tc.owners)
				stmts, err = patchsql.RenderRelationOp(op, rdb.dialect, nil, opts)
				require.NoError(t, err)
				rdb.execute(t, stmts)
				assert.Equal(t, tc.want, rdb.pairs(t), "the owners read from SQL")
			})
		}

		for _, guarded := range []bool{false, true} {
			t.Run(fmt.Sprintf("each owner's own targets, guarded %t", guarded), func(t *testing.T) {
				op, opts := relationOp(true, guarded, patch.RelationVerbAdd, nil)
				pairs := patch.RelationPairs{Field: op.Field, Schema: op.Schema, Owners: []core.Key{{4}, {3}, {2}}, Targets: [][]any{{tagA, tagB}, nil, {tagC, tagA}}}
				want := []string{"1:a", "1:b", "1:d", "1:e0", "2:a", "2:c", "4:a", "4:b"}
				rdb.reset(t)
				st, err := patchsql.RenderRelationPairs(pairs, rdb.dialect, opts)
				require.NoError(t, err)
				rdb.execute(t, []patchsql.RelationStatement{st})
				assert.Equal(t, want, rdb.pairs(t))

				rdb.reset(t)
				pairs.Owners = nil
				// The rows come in another order than the positions they hold.
				opts.OwnerRows = "SELECT 4 - id, id FROM widgets WHERE id > 1"
				st, err = patchsql.RenderRelationPairs(pairs, rdb.dialect, opts)
				require.NoError(t, err)
				rdb.execute(t, []patchsql.RelationStatement{st})
				assert.Equal(t, want, rdb.pairs(t), "the owners read from SQL")
			})
		}

		for _, tc := range []struct {
			name            string
			tenant, guarded bool
			owners          []core.Key
			targets         [][]any
			want            []string
			// moved are the owners whose pairs the statements change.
			moved []string
		}{
			// Owner 1 loses tag a, which is owner 2's to keep.
			{"each owner keeps its own", true, false, []core.Key{{1}, {2}, {3}}, [][]any{{tagB, tagC}, {tagA}, {tagA}}, []string{"1:b", "1:c", "1:e0", "2:a", "3:a"}, []string{"1", "1", "1", "3"}},
			{"a pair to a hidden target stays", true, true, []core.Key{{1}, {2}, {3}}, [][]any{{tagB, tagC}, {tagA}, {tagA}}, []string{"1:b", "1:c", "1:d", "1:e0", "2:a", "3:a"}, []string{"1", "1", "3"}},
			{"no tenant", false, false, []core.Key{{1}, {2}}, [][]any{{tagB}, {tagB, tagA}}, []string{"1:b", "2:a", "2:b"}, []string{"1", "1", "1", "2"}},
			{"an owner of no targets", true, false, []core.Key{{1}, {2}}, [][]any{nil, {tagB}}, []string{"1:e0", "2:b"}, []string{"1", "1", "1", "2", "2"}},
			{"no owner has a target", true, true, []core.Key{{1}, {2}}, [][]any{nil, nil}, []string{"1:d", "1:e0"}, []string{"1", "1", "2"}},
			{"an owner named twice", true, false, []core.Key{{1}, {1}}, [][]any{{tagA}, {tagC}}, []string{"1:a", "1:c", "1:e0", "2:a"}, []string{"1", "1", "1"}},
			{"another owner's pairs", true, false, []core.Key{{2}}, [][]any{{tagC}}, []string{"1:a", "1:b", "1:d", "1:e0", "2:c"}, []string{"2", "2"}},
		} {
			t.Run("replace of each owner's own targets: "+tc.name, func(t *testing.T) {
				op, opts := relationOp(tc.tenant, tc.guarded, patch.RelationVerbReplace, nil)
				opts.ReturnOwners = true
				pairs := patch.RelationPairs{Field: op.Field, Schema: op.Schema, Owners: tc.owners, Targets: tc.targets}
				replace := func(label string) {
					t.Helper()
					rdb.reset(t)
					stmts, err := patchsql.RenderRelationReplacePairs(pairs, rdb.dialect, opts)
					require.NoError(t, err)
					var moved []string
					for _, st := range stmts {
						moved = append(moved, dbtest.QueryRows[string](t, rdb.db, st.SQL, st.Args...)...)
					}
					slices.Sort(moved)
					assert.Equal(t, tc.want, rdb.pairs(t), label)
					assert.Equal(t, tc.moved, moved, label)
				}
				replace("owners bound")
				if tc.name == "an owner named twice" {
					return
				}
				positions := make([]string, len(tc.owners))
				for i, owner := range tc.owners {
					positions[i] = fmt.Sprintf("SELECT %d, %v", i, owner[0])
				}
				pairs.Owners, opts.OwnerRows = nil, strings.Join(positions, " UNION ALL ")
				replace("owners read from SQL")
			})
		}

		t.Run("owners the query returns none of", func(t *testing.T) {
			for _, guarded := range []bool{false, true} {
				rdb.reset(t)
				before := rdb.pairs(t)
				op, opts := relationOp(true, guarded, patch.RelationVerbReplace, []any{tagC})
				opts.OwnerRows = "SELECT id FROM widgets WHERE id > 100"
				stmts, err := patchsql.RenderRelationOp(op, rdb.dialect, nil, opts)
				require.NoError(t, err)
				rdb.execute(t, stmts)
				assert.Equal(t, before, rdb.pairs(t))
			}
		})

		// The query's rows are a CTE, which would hide a table of its name.
		t.Run("tables named as the rows of the owners' query", func(t *testing.T) {
			integer := []core.TypeInfo{{Type: core.FieldTypeInt, NumberKind: reflect.Int64}}
			dbtest.Exec(t, rdb.db,
				`CREATE TABLE "quarry__owners" (owner_id BIGINT NOT NULL, target_id BIGINT NOT NULL, PRIMARY KEY (owner_id, target_id))`,
				`CREATE TABLE "quarry__owners_1" (id BIGINT NOT NULL PRIMARY KEY)`,
				`INSERT INTO "quarry__owners_1" VALUES (1), (2), (3)`,
				`INSERT INTO "quarry__owners" VALUES (1, 2), (2, 2)`)
			rel := &core.RelationSchema{
				JoinTable: "quarry__owners", SourceColumns: []string{"owner_id"}, SourceTypes: integer, TargetColumns: []string{"target_id"}, TargetTypes: integer,
				TargetTable: "quarry__owners_1", TargetKeys: []string{"id"},
			}
			opts := patchsql.RelationOptions{
				OwnerRows: "SELECT 1", Owner: patchsql.RelationOwner{Table: "quarry__owners_1", Key: []string{"id"}},
				TargetVisible: func(string, func(any) string) (string, error) { return "", nil },
			}
			op := patch.RelationPatchOp{Field: "targets", Schema: rel, Verb: patch.RelationVerbReplace, Values: []any{1, 3}}
			stmts, err := patchsql.RenderRelationOp(op, kit.PatchDialectOn(t, b, rdb.db), nil, opts)
			require.NoError(t, err)
			rdb.execute(t, stmts)
			pairs := dbtest.QueryRows[string](t, rdb.db, `SELECT CAST(owner_id AS TEXT) || ':' || CAST(target_id AS TEXT) FROM "quarry__owners" ORDER BY 1`)
			assert.Equal(t, []string{"1:1", "1:3", "2:2"}, pairs)
		})

		t.Run("a limit-sized change of four owners", func(t *testing.T) {
			values := make([]any, patch.DefaultMaxRelationValues)
			for i := range values {
				values[i] = fmt.Sprintf("00000000-0000-0000-0001-%012d", i)
			}
			owners := []core.Key{{1}, {2}, {3}, {4}}
			for _, guarded := range []bool{false, true} {
				rdb.reset(t)
				if guarded {
					for _, v := range values {
						_, err := rdb.db.ExecContext(t.Context(), "INSERT INTO tags (id, tenant_id) VALUES ("+rdb.dialect.Placeholder(1)+", "+rdb.dialect.Placeholder(2)+")", v, tenant1)
						require.NoError(t, err)
					}
				}
				for _, verb := range []patch.RelationVerb{patch.RelationVerbAdd, patch.RelationVerbReplace, patch.RelationVerbRemove} {
					op, opts := relationOp(true, guarded, verb, values)
					stmts, err := patchsql.RenderRelationOp(op, rdb.dialect, owners, opts)
					require.NoError(t, err)
					small, smallOpts := relationOp(true, guarded, verb, values[:1])
					few, err := patchsql.RenderRelationOp(small, rdb.dialect, owners[:1], smallOpts)
					require.NoError(t, err)
					require.Len(t, few, len(stmts))
					for i := range stmts {
						assert.Len(t, stmts[i].Args, len(few[i].Args), "%s %s: arguments grow with owners and values", verb, stmts[i].SQL)
					}
					rdb.execute(t, stmts)
				}
				// The replace and the remove reach visible targets only: a guarded
				// relation keeps the pair to the deleted tag.
				want := []string{"1:e0"}
				if guarded {
					want = []string{"1:d", "1:e0"}
				}
				assert.Equal(t, want, rdb.pairs(t), "add, replace and remove of one set")
			}
		})
	})
}

// A pair table's insert without a target table writes the pair and tenant
// columns alone, each value read as its column's own type: a column the
// pairs leave out takes its default though its type is a NOT NULL domain,
// and a date key the table stores as text is written as the date's text.
func renderRelationOpWritesThePairColumnsAlone(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		dbtest.Exec(t, db,
			"CREATE DOMAIN pair_code AS text NOT NULL CHECK (VALUE <> '')",
			"CREATE DOMAIN pair_note AS text NOT NULL",
			`CREATE TABLE dated_pairs (owner_id pair_code, day text NOT NULL, tenant_id pair_code, note pair_note DEFAULT 'kept',
				PRIMARY KEY (owner_id, day, tenant_id))`,
			`INSERT INTO dated_pairs (owner_id, day, tenant_id) VALUES ('o1', '2026-01-01', 't1')`)
		b = b.Typed(t, db)
		d := b.Dialect
		rel := &core.RelationSchema{
			JoinTable: "dated_pairs", SourceColumns: []string{"owner_id"}, TargetColumns: []string{"day"}, TenantColumn: "tenant_id",
			SourceTypes: []core.TypeInfo{{Type: core.FieldTypeString}}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeDate}},
		}
		for _, op := range []patch.RelationPatchOp{
			{Field: "days", Schema: rel, Verb: patch.RelationVerbAdd, Values: []any{"2026-01-02", "2026-01-03"}},
			{Field: "days", Schema: rel, Verb: patch.RelationVerbReplace, Values: []any{"2026-01-03", "2026-01-04"}},
			{Field: "days", Schema: rel, Verb: patch.RelationVerbRemove, Values: []any{"2026-01-04"}},
		} {
			stmts, err := patchsql.RenderRelationOp(op, d, []core.Key{{"o1"}, {"o2"}}, patchsql.RelationOptions{TenantValue: "t1"})
			require.NoError(t, err)
			rdb := relationDB{db: db, dialect: d}
			rdb.execute(t, stmts)
		}
		got := dbtest.QueryRows[[]any](t, db, `SELECT owner_id, day, tenant_id, note FROM dated_pairs ORDER BY owner_id, day`)
		assert.Equal(t, [][]any{
			{"o1", "2026-01-03", "t1", "kept"},
			{"o2", "2026-01-03", "t1", "kept"},
		}, got)
	})
}

// A relation's writes find its keys by the text their columns hold: an
// integer owner and a date target text columns of the pair table hold, so a
// replace keeps the pairs it names, their other columns as they were, and a
// remove deletes the pairs it names.
func renderRelationOpFindsKeysByTheirColumnsText(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		dbtest.Exec(t, db,
			`CREATE TABLE dated_text_pairs (owner_id TEXT NOT NULL, day TEXT NOT NULL, note TEXT NOT NULL DEFAULT 'added', PRIMARY KEY (owner_id, day))`,
			`INSERT INTO dated_text_pairs VALUES ('1', '2026-01-01', 'dropped'), ('1', '2026-01-02', 'kept')`)
		b = b.Typed(t, db)
		d := b.Dialect
		rel := &core.RelationSchema{
			JoinTable: "dated_text_pairs", SourceColumns: []string{"owner_id"}, TargetColumns: []string{"day"},
			SourceTypes: []core.TypeInfo{{Type: core.FieldTypeInt, NumberKind: reflect.Int64}}, TargetTypes: []core.TypeInfo{{Type: core.FieldTypeDate}},
		}
		rdb := relationDB{db: db, dialect: d}
		for _, op := range []patch.RelationPatchOp{
			{Field: "days", Schema: rel, Verb: patch.RelationVerbReplace, Values: []any{"2026-01-02", "2026-01-03"}},
			{Field: "days", Schema: rel, Verb: patch.RelationVerbRemove, Values: []any{"2026-01-03"}},
		} {
			stmts, err := patchsql.RenderRelationOp(op, d, []core.Key{{int64(1)}, {int64(2)}}, patchsql.RelationOptions{})
			require.NoError(t, err)
			rdb.execute(t, stmts)
		}
		got := dbtest.QueryRows[[]any](t, db, `SELECT owner_id, day, note FROM dated_text_pairs ORDER BY owner_id, day`)
		assert.Equal(t, [][]any{{"1", "2026-01-02", "kept"}, {"2", "2026-01-02", "added"}}, got)
	})
}
