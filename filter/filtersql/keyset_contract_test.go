//go:build unit

package filtersql_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/quarryerr"
)

// mintCursor builds an encoded token whose field list mirrors the given
// keys, the way a prior page under the same sort would have minted it.
func mintCursor(t *testing.T, reverse bool, fields ...filter.CursorField) string {
	t.Helper()
	cur, err := filter.EncodeCursor(&filter.PageToken{Fields: fields, Reverse: reverse})
	if err != nil {
		t.Fatal(err)
	}
	return cur
}

func assertParseCode(t *testing.T, err error, code quarryerr.Code) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var pe *quarryerr.Error
	if !errors.As(err, &pe) {
		t.Fatalf("expected *quarryerr.Error, got %T: %v", err, err)
	}
	codeString := code.String()
	if pe.Code != codeString {
		t.Fatalf("expected code %s, got %s (%v)", code.String(), pe.Code, err)
	}
}

// TestPostgresRowValueSeek covers a uniform-direction composite keyset
// emitting a row-value comparison, and the tie-breaker joining the ORDER BY
// so emitted order matches the comparison.
func TestPostgresRowValueSeek(t *testing.T) {
	cur := mintCursor(t, false,
		filter.CursorField{Name: "created_at", Value: "2026-01-15T10:30:00Z", Direction: filter.SortDesc},
		filter.CursorField{Name: "id", Value: "01HF3K", Direction: filter.SortDesc},
	)
	lq := mustListQuery(t, testSchema(), testSortSchema(), filtersql.Postgres(filtersql.PostgresConfig{}))
	result, err := lq.Build(
		filtersql.ListSort("-created_at"),
		filtersql.ListCursor(cur),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Where, `("items"."created_at", "items"."id" COLLATE pg_c_utf8) < ($1, $2)`) {
		t.Errorf("expected native row comparison, got %q", result.Where)
	}
	if result.OrderBy != `ORDER BY "items"."created_at" DESC, "items"."id" COLLATE pg_c_utf8 DESC` {
		t.Errorf("expected tie-breaker in ORDER BY, got %q", result.OrderBy)
	}
	if len(result.Args) != 2 {
		t.Errorf("expected 2 cursor args, got %d: %v", len(result.Args), result.Args)
	}
}

// TestSQLiteRowValueSeek: SQLite, like PostgreSQL, seeks a
// uniform-direction composite keyset with a row-value comparison, its text
// keys compared by code point through the operand's collation, which
// leaves the columns bare for the planner.
func TestSQLiteRowValueSeek(t *testing.T) {
	cur := mintCursor(t, false,
		filter.CursorField{Name: "created_at", Value: "2026-01-15T10:30:00Z", Direction: filter.SortDesc},
		filter.CursorField{Name: "id", Value: "01HF3K", Direction: filter.SortDesc},
	)
	lq := mustListQuery(t, testSchema(), testSortSchema(), filtersql.SQLite())
	result, err := lq.Build(
		filtersql.ListSort("-created_at"),
		filtersql.ListCursor(cur),
	)
	require.NoError(t, err)
	assert.Contains(t, result.Where, `("items"."created_at", "items"."id") < (?1, ?2 COLLATE BINARY)`, "the operand carries the collation")
	assert.Equal(t, `ORDER BY "items"."created_at" DESC, "items"."id" COLLATE BINARY DESC`, result.OrderBy)
	assert.Len(t, result.Args, 2)
}

// loweredNames reads the name column through lower(), an expression an
// index on lower(name) serves.
type loweredNames struct{}

func (loweredNames) MapColumn(table, column string, _ core.FieldType) string {
	expr := `"` + table + `"."` + column + `"`
	if column == "name" {
		mapColumn := "lower(" + expr + ")"
		return mapColumn
	}
	return expr
}

// A row-value seek led by an expression also bounds that key on its own, on
// both dialects: SQLite seeks no row value led by an expression, and the
// bound, which the row value implies, is what an index on the expression
// seeks. A seek led by a bare column is the row value alone.
func TestRowValueSeek_LedByAnExpressionBoundsItsFirstKey(t *testing.T) {
	g := core.NewSchemaGenerator(core.WithColumnMapper(loweredNames{}), core.WithSQLTableName("walk_items"))
	fs, err := filter.GenerateFilterSchema[walkItem](g)
	require.NoError(t, err)
	fs.PrimaryKey = []string{"id"}
	ss, err := filter.GenerateSortSchema[walkItem](g)
	require.NoError(t, err)
	cursor := mintCursor(t, false,
		filter.CursorField{Name: "name", Value: "m", Direction: filter.SortAsc},
		filter.CursorField{Name: "id", Value: int64(7), Direction: filter.SortAsc},
	)
	for _, tt := range []struct {
		name    string
		dialect filtersql.Dialect
		want    string
	}{
		{"SQLite", filtersql.SQLite(), `(lower("walk_items"."name") COLLATE BINARY >= ?1 AND (lower("walk_items"."name") COLLATE BINARY, "walk_items"."id") > (?1, ?2))`},
		{"PostgreSQL", filtersql.Postgres(filtersql.PostgresConfig{}), `(lower("walk_items"."name") COLLATE pg_c_utf8 >= $1 AND (lower("walk_items"."name") COLLATE pg_c_utf8, "walk_items"."id") > ($1, $2::bigint))`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lq := mustListQuery(t, fs, ss, tt.dialect)
			result, err := lq.Build(filtersql.ListSort("name"), filtersql.ListCursor(cursor))
			require.NoError(t, err)
			assert.Contains(t, result.Where, tt.want)
			assert.Len(t, result.Args, 2, "the bound reuses the key's placeholder")

			bare, err := lq.Build(filtersql.ListSort("id"), filtersql.ListCursor(mintCursor(t, false,
				filter.CursorField{Name: "id", Value: int64(7), Direction: filter.SortAsc})))
			require.NoError(t, err)
			assert.NotContains(t, bare.Where, ">=", "a single bare key seeks alone")
		})
	}
}

// TestSQLiteExpansion asserts the lexicographic OR-expansion a keyset of
// mixed directions takes, with numbered (reusable) placeholders and one
// bound arg per key.
func TestSQLiteExpansion(t *testing.T) {
	cur := mintCursor(t, false,
		filter.CursorField{Name: "name", Value: "m", Direction: filter.SortAsc},
		filter.CursorField{Name: "created_at", Value: "2026-01-15T10:30:00Z", Direction: filter.SortDesc},
		filter.CursorField{Name: "id", Value: "01HF3K", Direction: filter.SortAsc},
	)
	lq := mustListQuery(t, testSchema(), testSortSchema(), filtersql.SQLite())
	result, err := lq.Build(
		filtersql.ListSort("name,-created_at"),
		filtersql.ListCursor(cur),
	)
	require.NoError(t, err)
	want := `(("items"."name" > ?1) OR ("items"."name" = ?1 AND "items"."created_at" < ?2) OR ("items"."name" = ?1 AND "items"."created_at" = ?2 AND "items"."id" COLLATE BINARY > ?3))`
	assert.Contains(t, result.Where, want)
	assert.Len(t, result.Args, 3, "placeholders reuse, args don't duplicate")
}

// TestMixedDirectionsExpandOnPostgres: mixed per-field directions cannot
// be a native row comparison — even Postgres takes the OR-expansion.
func TestMixedDirectionsExpandOnPostgres(t *testing.T) {
	cur := mintCursor(t, false,
		filter.CursorField{Name: "name", Value: "m", Direction: filter.SortAsc},
		filter.CursorField{Name: "created_at", Value: "2026-01-15T10:30:00Z", Direction: filter.SortDesc},
		filter.CursorField{Name: "id", Value: "01HF3K", Direction: filter.SortAsc},
	)
	lq := mustListQuery(t, testSchema(), testSortSchema(), filtersql.Postgres(filtersql.PostgresConfig{}))
	result, err := lq.Build(
		filtersql.ListSort("name,-created_at"),
		filtersql.ListCursor(cur),
	)
	if err != nil {
		t.Fatal(err)
	}
	want := `(("items"."name" > $1) OR ("items"."name" = $1 AND "items"."created_at" < $2) OR ("items"."name" = $1 AND "items"."created_at" = $2 AND "items"."id" COLLATE pg_c_utf8 > $3))`
	if !strings.Contains(result.Where, want) {
		t.Errorf("expected mixed-direction expansion %q, got %q", want, result.Where)
	}
}

// TestReverseFlipsComparators: a Reverse token flips every comparator
// while the field list still validates against the active sort.
func TestReverseFlipsComparators(t *testing.T) {
	cur := mintCursor(t, true,
		filter.CursorField{Name: "created_at", Value: "2026-01-15T10:30:00Z", Direction: filter.SortDesc},
		filter.CursorField{Name: "id", Value: "01HF3K", Direction: filter.SortDesc},
	)
	lq := mustListQuery(t, testSchema(), testSortSchema(), filtersql.Postgres(filtersql.PostgresConfig{}))
	result, err := lq.Build(
		filtersql.ListSort("-created_at"),
		filtersql.ListCursor(cur),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Where, `("items"."created_at", "items"."id" COLLATE pg_c_utf8) > ($1, $2)`) {
		t.Errorf("expected flipped comparators, got %q", result.Where)
	}
}

// TestCursorFromDifferentSortRejected: a token minted under one sort is
// rejected under another — name, direction, and arity mismatches all fail
// with quarryerr.CodeInvalidCursor.
func TestCursorFromDifferentSortRejected(t *testing.T) {
	lq := mustListQuery(t, testSchema(), testSortSchema(), filtersql.Postgres(filtersql.PostgresConfig{}))
	cases := []struct {
		name   string
		fields []filter.CursorField
		sort   string
	}{
		{"wrong field", []filter.CursorField{
			{Name: "created_at", Value: "x", Direction: filter.SortAsc},
			{Name: "id", Value: "1", Direction: filter.SortAsc},
		}, "name"},
		{"wrong direction", []filter.CursorField{
			{Name: "created_at", Value: "x", Direction: filter.SortAsc},
			{Name: "id", Value: "1", Direction: filter.SortAsc},
		}, "-created_at"},
		{"wrong arity", []filter.CursorField{
			{Name: "created_at", Value: "x", Direction: filter.SortDesc},
		}, "-created_at"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			cur := mintCursor(t, false, tt.fields...)
			_, err := lq.Build(
				filtersql.ListSort(tt.sort),
				filtersql.ListCursor(cur),
			)
			assertParseCode(t, err, quarryerr.CodeInvalidCursor)
		})
	}
}

// TestTieBreakerOrderByWithoutSort: the key alone still yields a
// deterministic ORDER BY.
func TestTieBreakerOrderByWithoutSort(t *testing.T) {
	noDefault := &filter.SortSchema{Fields: map[string]*filter.SortFieldSchema{
		"name": {Table: "items", Column: "name"},
	}}
	lq := mustListQuery(t, testSchema(), noDefault, filtersql.Postgres(filtersql.PostgresConfig{}))
	result, err := lq.Build()
	if err != nil {
		t.Fatal(err)
	}
	if result.OrderBy != `ORDER BY "items"."id" COLLATE pg_c_utf8 ASC` {
		t.Errorf("expected PK-only ORDER BY, got %q", result.OrderBy)
	}
}
