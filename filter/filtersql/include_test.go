//go:build unit

package filtersql_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/stretchr/testify/require"
)

type widgetIncludable struct {
	ID   string   `db:"id" json:"id" quarry:"filter"`
	Tags []string `db:"-" json:"-" quarry:"filter,include" filter_ops:"eq,in" relation:"widget_tags,widget_id,tag_id,id,tenant_id"`
}

type widgetNoInclude struct {
	ID   string   `db:"id" json:"id" quarry:"filter"`
	Tags []string `db:"-" json:"-" quarry:"filter" filter_ops:"eq,in" relation:"widget_tags,widget_id,tag_id"`
}

func TestBuildIncludeQuery_Postgres_TenantScoped(t *testing.T) {
	g := core.NewSchemaGenerator()
	schema, err := filter.GenerateFilterSchema[widgetIncludable](g)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	withOwnerKeys(schema)
	tags := schema.Fields["tags"]

	q, err := filtersql.BuildIncludeQuery(tags, filtersql.Postgres(filtersql.PostgresConfig{}), []core.Key{{"w1"}, {"w2"}}, filtersql.WithIncludeRelationScope(filtersql.RelationScope{Tenant: "tenant-A"}))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	require.Equal(t, `SELECT CAST("quarry__owners"."quarry__owner" AS TEXT), CAST(include__.quarry__target AS TEXT) `+
		`FROM unnest(COALESCE($1, ARRAY[(NULL::"widget_tags")."widget_id"])) AS "quarry__owners"("quarry__owner") `+
		`CROSS JOIN LATERAL (SELECT DISTINCT ON (quarry__target) "j"."tag_id" COLLATE pg_c_utf8 AS quarry__target FROM "widget_tags" j `+
		`WHERE "j"."widget_id" = "quarry__owners"."quarry__owner" AND "j"."tenant_id" = $2 AND "j"."tag_id" IS NOT NULL ORDER BY quarry__target LIMIT 101) include__ `+
		`ORDER BY "quarry__owners"."quarry__owner" COLLATE pg_c_utf8, include__.quarry__target`, q.SQL,
		"each owner's pairs to the default cap and one past it, in the tenant")
	require.Equal(t, []any{`{w1,w2}`, "tenant-A"}, q.Args, "one owner set and the tenant")
}

// A tenant-scoped include with no tenant bound fails closed; the predicate
// is omitted only on explicit opt-out.
func TestBuildIncludeQuery_NoTenantBound_FailsClosed(t *testing.T) {
	g := core.NewSchemaGenerator()
	schema, err := filter.GenerateFilterSchema[widgetIncludable](g)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	withOwnerKeys(schema)
	_, buildErr := filtersql.BuildIncludeQuery(schema.Fields["tags"], filtersql.Postgres(filtersql.PostgresConfig{}), []core.Key{{"w1"}})
	if buildErr == nil {
		t.Fatal("expected a tenant-scoped error")
	}
	q, err := filtersql.BuildIncludeQuery(schema.Fields["tags"], filtersql.Postgres(filtersql.PostgresConfig{}), []core.Key{{"w1"}}, filtersql.WithIncludeRelationScope(filtersql.RelationScope{Unscoped: true}))
	if err != nil {
		t.Fatalf("unscoped: %v", err)
	}
	if strings.Contains(q.SQL, "tenant_id") {
		t.Errorf("unscoped include carried a tenant predicate: %s", q.SQL)
	}
}

// Includable is the request's capability: a client's include of a
// relation without quarry:"include" is refused, and the server's own read
// of its keys compiles.
func TestIncludable_GatesTheRequestNotTheRead(t *testing.T) {
	g := core.NewSchemaGenerator()
	schema, err := filter.GenerateFilterSchema[widgetNoInclude](g)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	withOwnerKeys(schema)
	_, err = filtersql.ParseIncludeNames(schema, []string{"tags"})
	if !errors.Is(err, quarryerr.CodeInvalidRelation) {
		t.Errorf("a client's include of a relation without quarry:\"include\": got %v, want E2083", err)
	}
	q, err := filtersql.BuildIncludeQuery(schema.Fields["tags"], filtersql.Postgres(filtersql.PostgresConfig{}), []core.Key{{"w1"}})
	if err != nil {
		t.Fatalf("the server's read of its keys: %v", err)
	}
	if q.SQL == "" {
		t.Error("the server's read compiled no statement")
	}
}

func TestBuildIncludeQuery_RejectsNonRelation(t *testing.T) {
	scalarField := &filter.FieldSchema{
		ExternalName: "name", Table: "items", Column: "name",
		DataType: core.FieldTypeString, Includable: true,
		// No Relation.
	}
	_, err := filtersql.BuildIncludeQuery(scalarField, filtersql.Postgres(filtersql.PostgresConfig{}), []core.Key{{"x"}})
	if err == nil {
		t.Error("expected error on non-relation field")
	}
}

func TestBuildIncludeQuery_EmptyOwners_EmptySQL(t *testing.T) {
	g := core.NewSchemaGenerator()
	schema, err := filter.GenerateFilterSchema[widgetIncludable](g)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	withOwnerKeys(schema)
	q, err := filtersql.BuildIncludeQuery(schema.Fields["tags"], filtersql.Postgres(filtersql.PostgresConfig{}), nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if q.SQL != "" {
		t.Errorf("empty owner set should produce empty SQL, got: %q", q.SQL)
	}
}

// fakeRows is a deterministic Rows for testing
// IncludeQuery.Scan without a database.
type fakeRows struct {
	rows [][2]string
	i    int
	err  error
}

func (f *fakeRows) Next() bool {
	ok := f.i < len(f.rows)
	return ok
}
func (f *fakeRows) Scan(dest ...any) error {
	if len(dest) != 2 {
		err := errors.New("expected 2 dest columns")
		return err
	}
	for i := range dest {
		value, ok := dest[i].(*any)
		if !ok {
			err := errors.New("expected *any destination")
			return err
		}
		*value = f.rows[f.i][i]
	}
	f.i++
	return nil
}
func (f *fakeRows) Err() error { return f.err }

// Scan groups by owner and reports an owner whose IDs exceed the limit —
// the query reads one more than the limit — keeping the first Limit.
func TestIncludeQueryScan_GroupsByOwnerAndReportsTruncation(t *testing.T) {
	rows := &fakeRows{rows: [][2]string{
		{"w1", "t1"}, {"w1", "t2"},
		{"w2", "t1"}, {"w2", "t3"}, {"w2", "t9"},
	}}
	out, err := filtersql.IncludeQuery{Limit: 2}.Scan(rows)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	want := map[string][]string{"w1": {"t1", "t2"}, "w2": {"t1", "t3"}}
	if !reflect.DeepEqual(out.IDs, want) {
		t.Errorf("IDs = %v, want %v", out.IDs, want)
	}
	if !slices.Equal(out.Truncated, []string{"w2"}) {
		t.Errorf("Truncated = %v, want [w2]", out.Truncated)
	}
}

// Two rows of one owner naming one key are two spellings of one target
// row: Scan names it once, and both spend a place of the cap.
func TestIncludeQueryScan_NamesARowOfTwoSpellingsOnce(t *testing.T) {
	rows := &fakeRows{rows: [][2]string{
		{"w1", "abc"}, {"w1", "abc"}, {"w1", "def"},
		{"w2", "abc"}, {"w2", "abc"},
	}}
	out, err := filtersql.IncludeQuery{Limit: 2}.Scan(rows)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	want := map[string][]string{"w1": {"abc"}, "w2": {"abc"}}
	if !reflect.DeepEqual(out.IDs, want) {
		t.Errorf("IDs = %v, want %v", out.IDs, want)
	}
	if !slices.Equal(out.Truncated, []string{"w1"}) {
		t.Errorf("Truncated = %v, want [w1]", out.Truncated)
	}
}

func TestBuildIncludeQuery_CapsInSQL(t *testing.T) {
	schema, err := filter.GenerateFilterSchema[widgetIncludable](core.NewSchemaGenerator())
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	withOwnerKeys(schema)
	q, err := filtersql.BuildIncludeQuery(schema.Fields["tags"], filtersql.SQLite(), []core.Key{{"w1"}},
		filtersql.WithIncludeRelationScope(filtersql.RelationScope{Unscoped: true}), filtersql.WithMaxIncludePerRelation(2))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	require.Equal(t, `SELECT CAST(include__.quarry__owner AS TEXT), CAST(include__.quarry__target AS TEXT) `+
		`FROM (SELECT DISTINCT +"keys__"."value" AS quarry__owner, "pair__"."tag_id" COLLATE BINARY AS quarry__target `+
		`FROM json_each(?1) AS "keys__" JOIN "widget_tags" pair__ ON likelihood("pair__"."widget_id" = +"keys__"."value", 0.000001) `+
		`WHERE "pair__"."tag_id" COLLATE BINARY IN (SELECT DISTINCT "j"."tag_id" COLLATE BINARY AS quarry__target FROM "widget_tags" j `+
		`WHERE likelihood("j"."widget_id" = +"keys__"."value", 0.000001) AND "j"."tag_id" IS NOT NULL ORDER BY "j"."tag_id" COLLATE BINARY LIMIT 3)) include__ `+
		`ORDER BY include__.quarry__owner COLLATE BINARY, include__.quarry__target`, q.SQL,
		"a list of each owner's first distinct pairs, one past the cap of 2, and the junction's rows by it")
	require.Equal(t, []any{`["w1"]`}, q.Args)
}

func TestParseIncludes(t *testing.T) {
	schema, err := filter.GenerateFilterSchema[widgetIncludable](core.NewSchemaGenerator())
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	withOwnerKeys(schema)
	got, err := filtersql.ParseIncludes(schema, " tags, ,tags")
	if err != nil || len(got) != 1 || got[0] != "tags" {
		t.Errorf("ParseIncludes = %v, %v; want [tags]", got, err)
	}
	for param, code := range map[string]string{"nope": quarryerr.CodeUnknownField.String(), "id": quarryerr.CodeInvalidRelation.String()} {
		_, err := filtersql.ParseIncludes(schema, param)
		var pe *quarryerr.Error
		if !errors.As(err, &pe) || pe.Code != code {
			t.Errorf("ParseIncludes(%q) = %v; want %s", param, err, code)
		}
	}
}
