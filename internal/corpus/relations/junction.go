//go:build integration

package relations

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// End-to-end smoke on each engine. Exercises every surface the relation tag
// activates — filter / patch (replace, add, remove) / facet / include /
// sort — through a fixture entity with one tenant-scoped junction. The
// cases double as the cross-tenant proof: rows owned by tenant B are
// unreachable from tenant A's perspective regardless of whether the user
// knows their target IDs.
//
// Junction shape:
//
//	widgets    (id, tenant_id, name, color)
//	tags       (id, tenant_id, label)
//	widget_tags(widget_id, tag_id, tenant_id)
//
// Fixture entity opts into the full activation matrix on the Tags field.
type widget struct {
	ID       string   `db:"id" json:"id" quarry:"sort" sort_default:"asc"`
	TenantID string   `db:"tenant_id" json:"tenant_id" quarry:"filter"`
	Name     string   `db:"name" json:"name" quarry:"filter,patch,sort"`
	Color    string   `db:"color" json:"color" quarry:"filter,patch,facet" facet:"terms:10"`
	Tags     []string `db:"-" json:"-" quarry:"filter,patch,facet,include" filter_ops:"eq,in,nin" facet:"terms:10" relation:"widget_tags,widget_id,tag_id,id,tenant_id"`
}

// widgetDB is a fresh database of b holding the widgets: t1 owns w1, w2 and
// w3 (untagged), t2 owns w9, tagged only with t2's tag. b is returned
// typed by their catalog (kit.SQLBackend.Typed).
func widgetDB(t *testing.T, b kit.SQLBackend) (*sql.DB, kit.SQLBackend) {
	t.Helper()
	db := b.DB(t)
	text := func(name string) kit.SQLColumn {
		text := kit.Column[string](name).Required()
		return text
	}
	b.Load(t, db, kit.SQLTable{Name: "widgets", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("tenant_id"), text("name"), text("color")}},
		[][]any{{"w1", "t1", "alpha", "red"}, {"w2", "t1", "bravo", "blue"}, {"w3", "t1", "charlie", "red"}, {"w9", "t2", "secret", "red"}})
	b.Load(t, db, kit.SQLTable{Name: "tags", Key: []string{"id"}, Columns: []kit.SQLColumn{text("id"), text("tenant_id"), text("label")}},
		[][]any{{"tag-foo", "t1", "foo"}, {"tag-bar", "t1", "bar"}, {"tag-baz", "t1", "baz"}, {"tag-other", "t2", "other"}})
	b.Load(t, db, kit.SQLTable{Name: "widget_tags", Key: []string{"widget_id", "tag_id"}, Columns: []kit.SQLColumn{text("widget_id"), text("tag_id"), text("tenant_id")}},
		[][]any{{"w1", "tag-foo", "t1"}, {"w1", "tag-bar", "t1"}, {"w2", "tag-bar", "t1"}, {"w2", "tag-baz", "t1"}, {"w9", "tag-other", "t2"}})
	typed := b.Typed(t, db)
	return db, typed
}

func widgetSchema(t *testing.T) (*filter.ResourceSchema, *patch.PatchSchema) {
	t.Helper()
	g := core.NewSchemaGenerator()
	rs, err := filter.GenerateFilterSchema[widget](g)
	require.NoError(t, err)
	withOwnerKeys(rs)
	ps, err := patch.GeneratePatchSchema[widget](g)
	require.NoError(t, err)
	return rs, ps
}

// withOwnerKeys reads each relation's owner columns from schema's table, as
// a resource declares them: a schema built outside one names none.
func withOwnerKeys(schema *filter.ResourceSchema) {
	for _, f := range schema.Fields {
		if f.Relation != nil && f.RelatedBy == nil {
			for _, key := range f.Relation.OwnerColumns() {
				f.RelatedBy = append(f.RelatedBy, &filter.FieldSchema{ExternalName: key, Table: schema.Name, Column: key, DataType: core.FieldTypeString})
			}
		}
	}
}

// widgetTags is w1's tags in id order.
func widgetTags(t *testing.T, db *sql.DB) []string {
	t.Helper()
	tags := dbtest.QueryRows[string](t, db, `SELECT tag_id FROM widget_tags WHERE widget_id = 'w1' ORDER BY tag_id`)
	return tags
}

// Filter: widgets with tag_id IN ('tag-foo','tag-bar'), bound to tenant t1.
// The outer tenant predicate is redundant with the junction-side predicate
// the bound tenant emits — w9 (tenant t2) is unreachable because its sole
// junction row carries tenant_id=t2.
func relationE2EFilterTenantScopedJunction(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db, b := widgetDB(t, b)
		rs, _ := widgetSchema(t)
		ast := &filter.FilterAST{Root: &filter.FilterNode{
			Field: rs.Fields["tags"], Op: filter.OpIn, Value: []any{"tag-foo", "tag-bar"},
		}}
		got, err := b.ScopedIDs(t, db, rs, filtersql.RelationScope{Tenant: "t1"})(t, filter.NewParsedFilter(ast))
		require.NoError(t, err)
		slices.Sort(got)
		assert.Equal(t, []string{"w1", "w2"}, got)
	})
}

// Tenant t2 owns the only widget tagged 'tag-other'. Even when t1 asks for
// that tag explicitly, the junction subquery's tenant predicate excludes
// it; no outer tenant_id filter is needed for this proof.
func relationE2EFilterCrossTenantBlocked(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db, b := widgetDB(t, b)
		rs, _ := widgetSchema(t)
		ast := &filter.FilterAST{Root: &filter.FilterNode{
			Field: rs.Fields["tags"], Op: filter.OpEq, Value: "tag-other",
		}}
		got, err := b.ScopedIDs(t, db, rs, filtersql.RelationScope{Tenant: "t1"})(t, filter.NewParsedFilter(ast))
		require.NoError(t, err)
		assert.Empty(t, got, "junction tenant scope leaked across tenants")
	})
}

// A relation patch replaces w1's tags atomically in a transaction, then adds
// and removes one, each as the statements RenderRelationOp writes.
func relationE2EPatchReplaceAddRemoveAtomic(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db, b := widgetDB(t, b)
		_, ps := widgetSchema(t)
		d := b.Dialect
		parser := patch.NewParser(ps, nil)
		statements := func(t *testing.T, op patch.RawPatchOp) []patchsql.RelationStatement {
			t.Helper()
			parsed, err := parser.ParseOps([]patch.RawPatchOp{op})
			require.NoError(t, err)
			update, err := patch.ComposePatch(parsed)
			require.NoError(t, err)
			changes := update.RelationOps()
			require.Len(t, changes, 1)
			stmts, err := patchsql.RenderRelationOp(changes[0], d, []core.Key{{"w1"}}, patchsql.RelationOptions{TenantValue: "t1"})
			require.NoError(t, err)
			return stmts
		}

		// Replace w1's tags from {foo,bar} to {bar,baz}, atomic via Tx.
		tx, err := db.BeginTx(t.Context(), nil)
		require.NoError(t, err)
		for _, s := range statements(t, patch.RawPatchOp{Op: "replace", Path: "/tags", Value: []any{"tag-bar", "tag-baz"}}) {
			_, err := tx.ExecContext(t.Context(), s.SQL, s.Args...)
			require.NoError(t, err, s.SQL)
		}
		require.NoError(t, tx.Commit())
		assert.Equal(t, []string{"tag-bar", "tag-baz"}, widgetTags(t, db), "after replace")

		for _, op := range []patch.RawPatchOp{
			{Op: "add", Path: "/tags", Value: []any{"tag-foo"}},
			{Op: "remove", Path: "/tags", Value: []any{"tag-bar"}},
		} {
			for _, s := range statements(t, op) {
				_, err := db.ExecContext(t.Context(), s.SQL, s.Args...)
				require.NoError(t, err, "%s: %s", op.Op, s.SQL)
			}
		}
		assert.Equal(t, []string{"tag-baz", "tag-foo"}, widgetTags(t, db), "after add and remove")
	})
}

// A tenant-scoped relation facet counts t1's junction rows alone: foo=1
// (w1), bar=2 (w1,w2), baz=1 (w2).
func relationE2EFacetTenantScoped(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db, b := widgetDB(t, b)
		rs, _ := widgetSchema(t)
		results := kit.FacetsOfTenant(t, b, db, rs, "t1", filtersql.RelationScope{Tenant: "t1"}, filtersql.FacetRequest{Field: "tags"})
		require.Len(t, results, 1)
		assert.Equal(t, map[string]map[string]int64{"tags": {"tag-foo": 1, "tag-bar": 2, "tag-baz": 1}}, kit.BucketCounts(results))
	})
}

// A tenant-scoped include names each owner's t1 targets in id order; an
// owner without junction rows is absent.
func relationE2EIncludeTenantScoped(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db, b := widgetDB(t, b)
		rs, _ := widgetSchema(t)
		res := b.IncludeOf(t, db, rs.Fields["tags"], []core.Key{{"w1"}, {"w2"}, {"w3"}},
			filtersql.WithIncludeRelationScope(filtersql.RelationScope{Tenant: "t1"}))
		assert.Equal(t, map[string][]string{"w1": {"tag-bar", "tag-foo"}, "w2": {"tag-bar", "tag-baz"}}, res.IDs)
	})
}

// The per-owner cap keeps each owner's lowest target IDs.
func relationE2EIncludeCapPerOwner(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db, b := widgetDB(t, b)
		rs, _ := widgetSchema(t)
		res := b.IncludeOf(t, db, rs.Fields["tags"], []core.Key{{"w1"}, {"w2"}},
			filtersql.WithIncludeRelationScope(filtersql.RelationScope{Tenant: "t1"}), filtersql.WithMaxIncludePerRelation(1))
		assert.Equal(t, map[string][]string{"w1": {"tag-bar"}, "w2": {"tag-bar"}}, res.IDs)
		assert.Equal(t, []string{"w1", "w2"}, res.Truncated, "both owners")
	})
}

type widgetEdges struct {
	ID      string   `db:"id" json:"id" quarry:"filter"`
	Targets []string `db:"-" json:"-" quarry:"filter,include,facet" filter_ops:"eq,in" relation:"widget_edges,from_id,to_id"`
}

// Two typed edges between one owner and one target are one pair: the
// include names the target once and the facet counts the owner once.
func relationTypedEdgesCountOnce(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		b.Load(t, db, kit.SQLTable{Name: "widgets", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id")}}, [][]any{{"w1"}})
		b.Load(t, db, kit.SQLTable{Name: "widget_edges", Columns: []kit.SQLColumn{kit.Column[string]("from_id"), kit.Column[string]("to_id"), kit.Column[string]("kind")}},
			[][]any{{"w1", "t1", "feeds"}, {"w1", "t1", "powers"}, {"w1", "t2", "feeds"}})
		schema, err := filter.GenerateFilterSchema[widgetEdges](core.NewSchemaGenerator(core.WithSQLTableName("widgets")))
		require.NoError(t, err)
		withOwnerKeys(schema)

		assert.Equal(t, []string{"t1", "t2"}, b.IncludeOf(t, db, schema.Fields["targets"], []core.Key{{"w1"}}).IDs["w1"])

		typed := b.Typed(t, db)
		facets := kit.FacetCounts(t, db, typed.Dialect, schema, "targets")
		assert.Equal(t, map[string]int64{"t1": 1, "t2": 1}, facets["targets"], "one owner per target")
	})
}

// An include names its text targets in code-point order, its cap keeping
// the lowest, whatever the junction column's collation: a case-insensitive
// column's "B" and "b" are two targets.
func buildIncludeQueryTextKeysUseCodePointOrder(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		target := kit.Column[string]("target").Holding(b.Engine, kit.CaseInsensitiveText(t, b, db))
		b.Load(t, db, kit.SQLTable{Name: "pairs", Columns: []kit.SQLColumn{kit.Column[string]("owner"), target}},
			[][]any{{"owner", "a"}, {"owner", "Z"}, {"owner", "B"}, {"owner", "b"}})
		field := &filter.FieldSchema{
			ExternalName: "tags", DataType: core.FieldTypeString, Includable: true,
			Relation:  &core.RelationSchema{JoinTable: "pairs", SourceColumns: []string{"owner"}, TargetColumns: []string{"target"}, SourceTypes: kit.TextKey(), TargetTypes: kit.TextKey()},
			RelatedBy: []*filter.FieldSchema{{ExternalName: "id", Table: "owners", Column: "id", DataType: core.FieldTypeString}},
		}
		got := b.IncludeOf(t, db, field, []core.Key{{"owner"}}, filtersql.WithMaxIncludePerRelation(3))
		require.Equal(t, map[string][]string{"owner": {"B", "Z", "a"}}, got.IDs)
		require.Equal(t, []string{"owner"}, got.Truncated)
	})
}

// A pair whose key is NULL names no row, so it takes no place of an
// include's cap, neither cutting a key nor flagging an owner whose keys fit,
// and an owner of no other pair is given no key and filters as unrelated.
func buildIncludeQueryPairsOfNoKey(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		text := core.TypeInfo{Type: core.FieldTypeString}
		b.Load(t, db, kit.SQLTable{Name: "pairs", Columns: []kit.SQLColumn{kit.Column[string]("owner").Required(), {Name: "region", Kind: text}, {Name: "code", Kind: text}}},
			[][]any{
				{"fits", "eu", nil}, {"fits", "eu", "a"}, {"fits", "eu", "b"},
				{"over", "eu", nil}, {"over", "eu", "a"}, {"over", "eu", "b"}, {"over", "eu", "c"},
				{"none", "eu", nil},
			})
		b.Load(t, db, kit.SQLTable{Name: "owners", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id")}}, [][]any{{"fits"}, {"over"}, {"none"}})
		tests := []struct {
			name    string
			columns []string
			want    map[string][]string
		}{
			{"a key of one column", []string{"code"}, map[string][]string{"fits": {"a", "b"}, "over": {"a", "b"}}},
			{"a key of several columns", []string{"region", "code"}, map[string][]string{"fits": {`["eu","a"]`, `["eu","b"]`}, "over": {`["eu","a"]`, `["eu","b"]`}}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				types := make([]core.TypeInfo, len(tt.columns))
				for i := range types {
					types[i] = text
				}
				field := &filter.FieldSchema{
					ExternalName: "codes", DataType: core.FieldTypeString, Includable: true,
					Relation:  &core.RelationSchema{JoinTable: "pairs", SourceColumns: []string{"owner"}, TargetColumns: tt.columns, SourceTypes: kit.TextKey(), TargetTypes: types},
					RelatedBy: []*filter.FieldSchema{{ExternalName: "id", Table: "owners", Column: "id", DataType: core.FieldTypeString}},
				}
				got := b.IncludeOf(t, db, field, []core.Key{{"fits"}, {"over"}, {"none"}}, filtersql.WithMaxIncludePerRelation(2))
				assert.Equal(t, tt.want, got.IDs)
				assert.Equal(t, []string{"over"}, got.Truncated)

				schema := &filter.ResourceSchema{
					Name: "owners", PrimaryKey: []string{"id"},
					SystemFields: map[string]*filter.FieldSchema{"id": field.RelatedBy[0]},
					Fields:       map[string]*filter.FieldSchema{"codes": field},
				}
				unrelated := &filter.FilterAST{Root: &filter.FilterNode{Field: field, Op: filter.OpNull}}
				assert.Equal(t, []string{"none"}, ownersSelected(t, b, db, schema, unrelated))
				related := &filter.FilterAST{Root: &filter.FilterNode{Field: field, Op: filter.OpNotNull}}
				assert.Equal(t, []string{"fits", "over"}, ownersSelected(t, b, db, schema, related))
			})
		}
	})
}

// ownersSelected are the ids of schema's rows ast selects on db, in order.
func ownersSelected(t *testing.T, b kit.SQLBackend, db *sql.DB, schema *filter.ResourceSchema, ast *filter.FilterAST) []string {
	t.Helper()
	typed := b.Typed(t, db)
	res, err := filtersql.NewSQLBuilder(schema, typed.Dialect).Build(ast)
	require.NoError(t, err)
	ids := dbtest.QueryRows[string](t, db, "SELECT id FROM "+schema.Name+" WHERE "+res.Where+" ORDER BY id", res.Args...)
	return ids
}
