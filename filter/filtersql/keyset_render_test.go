//go:build unit

package filtersql_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/quarryerr"
)

// rankKeys orders by a computed score, highest first, then by id: a
// keyset no ListQuery sort declares.
func rankKeys() []filter.CursorKey {
	cursorKeys := []filter.CursorKey{
		{Name: "score", Column: "score", DataType: core.FieldTypeFloat, Direction: filter.SortDesc},
		{Name: "label", Table: "items", Column: "label", DataType: core.FieldTypeString, Direction: filter.SortAsc, Nullable: true},
		{Name: "id", Table: "items", Column: "id", DataType: core.FieldTypeString, Direction: filter.SortAsc},
	}
	return cursorKeys
}

func rankToken(score, label, id any) *filter.PageToken {
	token := &filter.PageToken{Fields: []filter.CursorField{
		{Name: "score", Value: score, Direction: filter.SortDesc},
		{Name: "label", Value: label, Direction: filter.SortAsc},
		{Name: "id", Value: id, Direction: filter.SortAsc},
	}}
	return token
}

func TestOrderByKeys_NoKeysIsNoClause(t *testing.T) {
	assert.Empty(t, filtersql.OrderByKeys(filtersql.Postgres(filtersql.PostgresConfig{}), nil, false))
}

// The walk backwards is the walk forwards inverted, NULL placement too.
func TestOrderByKeys_ReverseInvertsEveryKey(t *testing.T) {
	for _, d := range []filtersql.Dialect{filtersql.Postgres(filtersql.PostgresConfig{}), filtersql.SQLite()} {
		forward := filtersql.OrderByKeys(d, rankKeys(), false)
		backward := filtersql.OrderByKeys(d, rankKeys(), true)
		assert.Contains(t, forward, `"score" DESC`)
		assert.Contains(t, forward, "ASC NULLS LAST")
		assert.Contains(t, backward, `"score" ASC`)
		assert.Contains(t, backward, "DESC NULLS FIRST")
	}
}

// A token that does not match the keyset is refused before anything is
// bound.
func TestSeekPredicate_RefusesAForeignToken(t *testing.T) {
	for name, token := range map[string]*filter.PageToken{
		"no token":           nil,
		"too few fields":     {Fields: rankToken(0.5, "a", "b").Fields[:2]},
		"another key":        {Fields: []filter.CursorField{{Name: "score", Value: 0.5, Direction: filter.SortDesc}, {Name: "name", Value: "a", Direction: filter.SortAsc}, {Name: "id", Value: "b", Direction: filter.SortAsc}}},
		"another direction":  {Fields: []filter.CursorField{{Name: "score", Value: 0.5, Direction: filter.SortAsc}, {Name: "label", Value: "a", Direction: filter.SortAsc}, {Name: "id", Value: "b", Direction: filter.SortAsc}}},
		"a mistyped value":   rankToken("high", "a", "b"),
		"null on a non-null": rankToken(0.5, "a", nil),
	} {
		t.Run(name, func(t *testing.T) {
			bound := 0
			_, err := filtersql.SeekPredicate(filtersql.Postgres(filtersql.PostgresConfig{}), rankKeys(), token, func(any) string {
				bound++
				return "$x"
			})
			assertParseCode(t, err, quarryerr.CodeInvalidCursor)
			assert.Zero(t, bound)
		})
	}
}

// Every non-null value is bound once, in key order, normalized and as the
// text PostgreSQL reads as its column's type, a float's NaN and infinities
// as float8 spells them, and a null boundary is matched with IS NULL, never
// bound.
func TestSeekPredicate_BindsEachValueOnce(t *testing.T) {
	for _, tt := range []struct {
		name  string
		token *filter.PageToken
		want  []any
	}{
		{"every value", rankToken(float32(0.5), "a", "b"), []any{"0.5", "a", "b"}},
		{"a null label", rankToken(2.0, nil, "b"), []any{"2", "b"}},
		{"a NaN score", rankToken(math.NaN(), "a", "b"), []any{"NaN", "a", "b"}},
		{"an infinite score", rankToken(math.Inf(1), "a", "b"), []any{"Infinity", "a", "b"}},
		{"a negative infinite score", rankToken(math.Inf(-1), "a", "b"), []any{"-Infinity", "a", "b"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var args []any
			where, err := filtersql.SeekPredicate(filtersql.Postgres(filtersql.PostgresConfig{}), rankKeys(), tt.token, func(v any) string {
				args = append(args, v)
				bind := filtersql.Postgres(filtersql.PostgresConfig{}).Placeholder(len(args))
				return bind
			})
			require.NoError(t, err)
			assert.Equal(t, tt.want, args)
			assert.NotContains(t, where, "'", "values are bound, never spliced")
		})
	}
}

// Where the walk stands on a nullable key decides the ranges after it: an
// ascending walk has the key's NULLs ahead of it from a value, and a
// descending one every value from a NULL. Neither has a bound on that key that
// would hold them all; every other walk does.
func TestSeekPredicate_RangesOfANullableKey(t *testing.T) {
	keys := func(label, id filter.SortDirection) []filter.CursorKey {
		cursorKeys := []filter.CursorKey{
			{Name: "label", Table: "items", Column: "label", DataType: core.FieldTypeString, Direction: label, Nullable: true},
			{Name: "id", Table: "items", Column: "id", DataType: core.FieldTypeString, Direction: id},
		}
		return cursorKeys
	}
	const label, id = `"items"."label" COLLATE pg_c_utf8`, `"items"."id" COLLATE pg_c_utf8`
	for _, tt := range []struct {
		name    string
		keys    []filter.CursorKey
		at      any
		reverse bool
		want    string
	}{
		{"ascending from a value", keys(filter.SortAsc, filter.SortAsc), "m", false,
			"((" + label + ", " + id + ") > ($1, $2) OR " + label + " IS NULL)"},
		{"ascending from a NULL", keys(filter.SortAsc, filter.SortAsc), nil, false,
			"(" + label + " IS NULL AND " + id + " > $1)"},
		{"descending from a value", keys(filter.SortDesc, filter.SortDesc), "m", false,
			"(" + label + ", " + id + ") < ($1, $2)"},
		{"descending from a NULL", keys(filter.SortDesc, filter.SortDesc), nil, false,
			"((" + label + " IS NULL AND " + id + " < $1) OR " + label + " IS NOT NULL)"},
		{"mixed, ascending from a value", keys(filter.SortAsc, filter.SortDesc), "m", false,
			"((" + label + " = $1 AND " + id + " < $2) OR " + label + " > $1 OR " + label + " IS NULL)"},
		{"mixed, descending from a value", keys(filter.SortDesc, filter.SortAsc), "m", false,
			"(" + label + " <= $1 AND ((" + label + " = $1 AND " + id + " > $2) OR " + label + " < $1))"},
		{"mixed, descending from a NULL", keys(filter.SortDesc, filter.SortAsc), nil, false,
			"((" + label + " IS NULL AND " + id + " > $1) OR " + label + " IS NOT NULL)"},
		{"backwards, ascending from a value", keys(filter.SortAsc, filter.SortAsc), "m", true,
			"(" + label + ", " + id + ") < ($1, $2)"},
		{"backwards, ascending from a NULL", keys(filter.SortAsc, filter.SortAsc), nil, true,
			"((" + label + " IS NULL AND " + id + " < $1) OR " + label + " IS NOT NULL)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := filtersql.Postgres(filtersql.PostgresConfig{})
			token := &filter.PageToken{Reverse: tt.reverse, Fields: []filter.CursorField{
				{Name: "label", Value: tt.at, Direction: tt.keys[0].Direction},
				{Name: "id", Value: "b", Direction: tt.keys[1].Direction},
			}}
			bound := 0
			where, err := filtersql.SeekPredicate(d, tt.keys, token, func(any) string {
				bound++
				placeholder := d.Placeholder(bound)
				return placeholder
			})
			require.NoError(t, err)
			assert.Equal(t, tt.want, where)
		})
	}
}

// A page read as ranges evaluates a key read through an expression in the
// table's own rows, and orders by what it named the result: the expression may
// read a system column or the row, which the ranges' rows do not have.
func TestListPage_ReadsAnExpressionKeyInTheTable(t *testing.T) {
	g := core.NewSchemaGenerator(core.WithColumnMapper(loweredNames{}), core.WithSQLTableName("walk_items"))
	fs, err := filter.GenerateFilterSchema[walkItem](g)
	require.NoError(t, err)
	fs.PrimaryKey = []string{"id"}
	ss, err := filter.GenerateSortSchema[walkItem](g)
	require.NoError(t, err)
	lq := mustListQuery(t, fs, ss, filtersql.SQLite())
	cursor := mintCursor(t, false,
		filter.CursorField{Name: "name", Value: "m", Direction: filter.SortDesc},
		filter.CursorField{Name: "id", Value: int64(7), Direction: filter.SortAsc},
	)
	result, err := lq.Build(filtersql.ListSort("-name,id"), filtersql.ListLimit(2), filtersql.ListCursor(cursor))
	require.NoError(t, err)

	// The mapper reads the key through an expression too, its column itself.
	const terms = `lower("walk_items"."name") AS "quarry__key0", "walk_items"."id" AS "quarry__key1"`
	arm := func(selected, where string) string {
		sql := `SELECT * FROM (SELECT ` + selected + ` FROM "walk_items" WHERE 1=1 AND ` + where +
			` ORDER BY lower("walk_items"."name") COLLATE BINARY DESC, "walk_items"."id" ASC LIMIT 3) AS segment__`
		return sql
	}
	rows := func(selected string) string {
		sql := "FROM (" + arm(selected, `(lower("walk_items"."name") COLLATE BINARY = ?1 AND "walk_items"."id" > ?2)`) +
			" UNION ALL " + arm(selected, `lower("walk_items"."name") COLLATE BINARY < ?1`) +
			`) AS "walk_items" ORDER BY "walk_items"."quarry__key0" COLLATE BINARY DESC, "walk_items"."quarry__key1" ASC LIMIT 3`
		return sql
	}
	assert.Equal(t, rows("*, "+terms), result.From)
	assert.Contains(t, result.Fragment, `"walk_items"."id" IN (SELECT "walk_items"."quarry__key1" `+rows(terms)+")")
}
