//go:build unit

package filtersql

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

func memberSchema() *filter.ResourceSchema {
	schema := &filter.ResourceSchema{Name: "docs", Fields: map[string]*filter.FieldSchema{
		"id":        {ExternalName: "id", Table: "docs", Column: "id", DataType: core.FieldTypeString},
		"parent_id": {ExternalName: "parent_id", Table: "docs", Column: "parent_id", DataType: core.FieldTypeUUID},
		"count":     {ExternalName: "count", Table: "docs", Column: "count", DataType: core.FieldTypeInt},
		"at":        {ExternalName: "at", Table: "docs", Column: "at", DataType: core.FieldTypeTimestamp},
		"doc":       {ExternalName: "doc", Table: "docs", Column: "doc", DataType: core.FieldTypeJSON},
	}}
	return schema
}

func memberAST(t *testing.T, field string, l *filter.Lookup, negate bool) *filter.FilterAST {
	t.Helper()
	ast, err := filter.ApplyPolicyConstraints(memberSchema(), nil, &filter.PolicyConstraints{
		Constraints: []*filter.PolicyConstraint{{Field: field, Member: l, Negate: negate}},
	})
	require.NoError(t, err)
	return ast
}

func TestMembership_CompilesToAnInSubquery(t *testing.T) {
	l := &filter.Lookup{Table: "authz.node_closure", Project: "descendant_id", Where: filter.WhereAll(
		filter.WhereIn("root_id", "r1", "r2"),
		filter.WhereAny(filter.WhereEq("user_id", "u1"), filter.WhereNull("ended_at")),
	)}
	for name, tc := range map[string]struct {
		d     Dialect
		where string
		args  []any
	}{
		"postgres": {Postgres(PostgresConfig{}), `"docs"."parent_id" IN (SELECT "authz"."node_closure"."descendant_id" FROM "authz"."node_closure" WHERE ("authz"."node_closure"."root_id" = ANY($1) AND ("authz"."node_closure"."user_id" = $2 OR "authz"."node_closure"."ended_at" IS NULL)))`, []any{`{r1,r2}`, "u1"}},
		"sqlite":   {SQLite(), `"docs"."parent_id" IN (SELECT "authz"."node_closure"."descendant_id" FROM "authz"."node_closure" WHERE ("authz"."node_closure"."root_id" IN (SELECT +value AS v FROM json_each(?1)) AND ("authz"."node_closure"."user_id" = ?2 OR "authz"."node_closure"."ended_at" IS NULL)))`, []any{`["r1","r2"]`, "u1"}},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := NewSQLBuilder(memberSchema(), tc.d).Build(memberAST(t, "parent_id", l, false))
			require.NoError(t, err)
			assert.Equal(t, tc.where, res.Where)
			assert.Equal(t, tc.args, res.Args)
		})
	}
}

// A lookup's filter reads the lookup's own table, which a subquery on a table
// named with its schema calls by the table's name alone. Its fields name the
// table either way, a column, a document's path and a list's elements alike.
func TestMembership_FiltersATableNamedWithItsSchema(t *testing.T) {
	for _, named := range []string{"authz.grants", "grants"} {
		schema := &filter.ResourceSchema{Name: "authz.grants", Fields: map[string]*filter.FieldSchema{
			"role": {ExternalName: "role", Table: named, Column: "role", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpEq}},
			"site": {
				ExternalName: "site", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpEq},
				Path: &filter.JSONPath{Table: named, Column: "attrs", Segments: []string{"site"}, Storage: filter.StorageJSONB},
			},
			"rights": {
				ExternalName: "rights", Table: named, Column: "rights", DataType: core.FieldTypeArray, Elem: core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpSome},
			},
		}}
		ast, err := filter.NewFilterParser(schema, nil).Parse(`{"role":"admin","site":"north","rights":{"$some":{"$in":["read","*"]}}}`)
		require.NoError(t, err)
		l := &filter.Lookup{Table: "authz.grants", Project: "resource_id", Filter: filter.NewParsedFilterFor(schema, ast)}
		for name, d := range map[string]Dialect{"postgres": Postgres(PostgresConfig{}), "sqlite": SQLite()} {
			t.Run(named+" on "+name, func(t *testing.T) {
				res, err := NewSQLBuilder(memberSchema(), d).Build(memberAST(t, "id", l, false))
				require.NoError(t, err)
				assert.Contains(t, res.Where, `FROM "authz"."grants" WHERE `)
				assert.NotContains(t, res.Where, `"authz.grants"`)
				for _, column := range []string{"role", "attrs", "rights"} {
					assert.Contains(t, res.Where, `"grants"."`+column+`"`)
				}
			})
		}
	}
}

// A lookup that projects text reads its columns as text, the tested column
// as it is, so an index on it still serves; only a string column tests one.
func TestMembership_ProjectsText(t *testing.T) {
	keys := &filter.Lookup{Table: "grants", Project: "resource_id", ProjectText: true}
	nested := &filter.Lookup{Table: "shares", Project: "doc_id", Where: filter.WhereKeyMember([]string{"owner", "doc_key"}, &filter.Lookup{
		Table: "grants", ProjectKey: []string{"grantor_id", "resource_id"}, ProjectText: true,
	})}
	for name, tc := range map[string]struct {
		d            Dialect
		field, tuple string
	}{
		"postgres": {
			Postgres(PostgresConfig{}),
			`"docs"."id" IN (SELECT "grants"."resource_id"::text FROM "grants")`,
			`"docs"."id" IN (SELECT "shares"."doc_id" FROM "shares" WHERE ("shares"."owner", "shares"."doc_key") IN (SELECT "grants"."grantor_id"::text, "grants"."resource_id"::text FROM "grants"))`,
		},
		"sqlite": {
			SQLite(),
			`"docs"."id" IN (SELECT CAST("grants"."resource_id" AS TEXT) FROM "grants")`,
			`"docs"."id" IN (SELECT "shares"."doc_id" FROM "shares" WHERE ("shares"."owner", "shares"."doc_key") IN (SELECT CAST("grants"."grantor_id" AS TEXT), CAST("grants"."resource_id" AS TEXT) FROM "grants"))`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := NewSQLBuilder(memberSchema(), tc.d).Build(memberAST(t, "id", keys, false))
			require.NoError(t, err)
			assert.Equal(t, tc.field, res.Where)
			res, err = NewSQLBuilder(memberSchema(), tc.d).Build(memberAST(t, "id", nested, false))
			require.NoError(t, err)
			assert.Equal(t, tc.tuple, res.Where)
			_, err = NewSQLBuilder(memberSchema(), tc.d).Build(memberAST(t, "parent_id", keys, false))
			require.ErrorIs(t, err, filter.ErrPolicyInvalid)
		})
	}
}

// A key's columns, together, are tested against the columns a lookup
// projects for them, each pair compared by the tested column's type: where
// the lookup projects text, a string column reads its projected one as text
// and a UUID column does not. A key of one column is a membership of a field.
func TestKeyMembership_ComparesColumnsTogether(t *testing.T) {
	member := func(fields []string, l *filter.Lookup, negate bool) *filter.PolicyConstraint {
		c := &filter.PolicyConstraint{Fields: fields, Member: l, Negate: negate}
		return c
	}
	granted := filter.WhereEq("grantee_id", "g")
	pairs := &filter.Lookup{Table: "shares", ProjectKey: []string{"owner_id", "resource_id"}, Where: granted}
	text := &filter.Lookup{Table: "shares", ProjectKey: []string{"owner_id", "resource_id"}, ProjectText: true, Where: granted}
	one := &filter.Lookup{Table: "shares", Project: "owner_id", Where: granted}
	for name, tc := range map[string]struct {
		c                *filter.PolicyConstraint
		postgres, sqlite string
	}{
		"as stored": {
			member([]string{"parent_id", "count"}, pairs, false),
			`("docs"."parent_id", "docs"."count") IN (SELECT "shares"."owner_id", "shares"."resource_id" FROM "shares" WHERE "shares"."grantee_id" = $1)`,
			`("docs"."parent_id", "docs"."count") IN (SELECT "shares"."owner_id", "shares"."resource_id" FROM "shares" WHERE "shares"."grantee_id" = ?1)`,
		},
		"a text id beside a UUID": {
			member([]string{"parent_id", "id"}, text, false),
			`("docs"."parent_id", "docs"."id") IN (SELECT "shares"."owner_id", "shares"."resource_id"::text FROM "shares" WHERE "shares"."grantee_id" = $1)`,
			`("docs"."parent_id", "docs"."id") IN (SELECT "shares"."owner_id", CAST("shares"."resource_id" AS TEXT) FROM "shares" WHERE "shares"."grantee_id" = ?1)`,
		},
		"negated": {
			member([]string{"parent_id", "id"}, text, true),
			`NOT (("docs"."parent_id", "docs"."id") IN (SELECT "shares"."owner_id", "shares"."resource_id"::text FROM "shares" WHERE "shares"."grantee_id" = $1))`,
			`NOT (("docs"."parent_id", "docs"."id") IN (SELECT "shares"."owner_id", CAST("shares"."resource_id" AS TEXT) FROM "shares" WHERE "shares"."grantee_id" = ?1))`,
		},
		"one column": {
			member([]string{"parent_id"}, one, false),
			`"docs"."parent_id" IN (SELECT "shares"."owner_id" FROM "shares" WHERE "shares"."grantee_id" = $1)`,
			`"docs"."parent_id" IN (SELECT "shares"."owner_id" FROM "shares" WHERE "shares"."grantee_id" = ?1)`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			ast, err := filter.ApplyPolicyConstraints(memberSchema(), nil, &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{tc.c}})
			require.NoError(t, err)
			for d, want := range map[Dialect]string{Postgres(PostgresConfig{}): tc.postgres, SQLite(): tc.sqlite} {
				res, err := NewSQLBuilder(memberSchema(), d).Build(ast)
				require.NoError(t, err)
				assert.Equal(t, want, res.Where)
				assert.Equal(t, []any{"g"}, res.Args)
			}
		})
	}

	ast, err := filter.ApplyPolicyConstraints(memberSchema(), nil, &filter.PolicyConstraints{
		Constraints: []*filter.PolicyConstraint{member([]string{"parent_id", "count"}, text, false)},
	})
	require.NoError(t, err)
	_, err = NewSQLBuilder(memberSchema(), Postgres(PostgresConfig{})).Build(ast)
	require.ErrorIs(t, err, filter.ErrPolicyInvalid, "no string column reads the text")
}

// A decimal lookup value compares its column by value, as a decimal
// field's `$eq` and `$in` do: through DecimalOrder on both sides, so on
// SQLite a stored "1.50" equals 1.5 and digits beyond float64's precision
// count.
func TestMembership_DecimalValuesCompareByValue(t *testing.T) {
	dec := decimal.RequireFromString
	l := &filter.Lookup{Table: "billing.prices", Project: "doc_id", Where: filter.WhereAll(
		filter.WhereEq("amount", dec("1.50")),
		filter.WhereIn("amount", dec("2"), dec("12345678901234567890.50")),
	)}
	for name, tc := range map[string]struct {
		d     Dialect
		where string
		args  []any
	}{
		"postgres": {Postgres(PostgresConfig{}), `"docs"."id" IN (SELECT "billing"."prices"."doc_id" FROM "billing"."prices" WHERE ("billing"."prices"."amount" = $1::numeric AND "billing"."prices"."amount" = ANY($2)))`, []any{"1.5", `{2,12345678901234567890.5}`}},
		"sqlite":   {SQLite(), `"docs"."id" IN (SELECT "billing"."prices"."doc_id" FROM "billing"."prices" WHERE (parse_decimal_key("billing"."prices"."amount") = parse_decimal_key(?1) AND parse_decimal_key("billing"."prices"."amount") IN (SELECT parse_decimal_key(value) FROM json_each(?2))))`, []any{"1.5", `["2","12345678901234567890.5"]`}},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := NewSQLBuilder(memberSchema(), tc.d).Build(memberAST(t, "id", l, false))
			require.NoError(t, err)
			assert.Equal(t, tc.where, res.Where)
			assert.Equal(t, tc.args, res.Args)
		})
	}
}

// A filter.WhereIn list binds as one parameter, as `$in` does, so the
// statement's text and parameter count are those of a one-value list however
// long it is: 70,000 values are past PostgreSQL's 65,535 bind parameters.
func TestMembership_InListBindsOneSet(t *testing.T) {
	ids := make([]any, 70_000)
	for i := range ids {
		ids[i] = int64(i)
	}
	for name, d := range map[string]Dialect{"postgres": Postgres(PostgresConfig{}), "sqlite": SQLite()} {
		t.Run(name, func(t *testing.T) {
			one, err := NewSQLBuilder(memberSchema(), d).Build(memberAST(t, "parent_id", &filter.Lookup{Table: "t", Project: "p", Where: filter.WhereIn("c", int64(0))}, false))
			require.NoError(t, err)
			res, err := NewSQLBuilder(memberSchema(), d).Build(memberAST(t, "parent_id", &filter.Lookup{Table: "t", Project: "p", Where: filter.WhereIn("c", ids...)}, false))
			require.NoError(t, err)
			assert.Equal(t, one.Where, res.Where)
			assert.Equal(t, 1, res.ParamCount)
		})
	}
	res, err := NewSQLBuilder(memberSchema(), Postgres(PostgresConfig{})).Build(memberAST(t, "parent_id", &filter.Lookup{Table: "t", Project: "p", Where: filter.WhereIn("c", 1, int32(2), uint8(3))}, false))
	require.NoError(t, err)
	assert.Equal(t, []any{`{1,2,3}`}, res.Args, "integers of any Go kind are one integer set")
}

// A filter.WhereIn list is one set of one scalar type; the lookup is the
// server's, so a list it cannot bind is a plain error, never a request's.
func TestMembership_InListOfOneScalarType(t *testing.T) {
	for name, vs := range map[string][]any{
		"mixed types":  {"a", int64(1)},
		"a document":   {map[string]any{"a": 1}},
		"a byte slice": {[]byte("a")},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewSQLBuilder(memberSchema(), Postgres(PostgresConfig{})).Build(memberAST(t, "parent_id", &filter.Lookup{Table: "t", Project: "p", Where: filter.WhereIn("c", vs...)}, false))
			require.ErrorIs(t, err, filter.ErrPolicyInvalid)
			_, isCodedError := errors.AsType[*quarryerr.Error](err)
			assert.False(t, isCodedError)
		})
	}
}

func TestMembership_SQLShapes(t *testing.T) {
	for name, tc := range map[string]struct {
		l      *filter.Lookup
		negate bool
		where  string
	}{
		"every row":      {&filter.Lookup{Table: "t", Project: "p"}, false, `"docs"."id" IN (SELECT "t"."p" FROM "t")`},
		"empty list":     {&filter.Lookup{Table: "t", Project: "p", Where: filter.WhereIn("c")}, false, `"docs"."id" IN (SELECT "t"."p" FROM "t" WHERE 1=0)`},
		"negated":        {&filter.Lookup{Table: "t", Project: "p", Where: filter.WhereEq("c", "x")}, true, `NOT ("docs"."id" IN (SELECT "t"."p" FROM "t" WHERE "t"."c" = $1))`},
		"one-child And":  {&filter.Lookup{Table: "t", Project: "p", Where: filter.WhereAll(filter.WhereNull("c"))}, false, `"docs"."id" IN (SELECT "t"."p" FROM "t" WHERE ("t"."c" IS NULL))`},
		"placeholder ok": {&filter.Lookup{Table: "t", Project: "p", Where: filter.WhereEq("c", "$1; DROP TABLE t")}, false, `"docs"."id" IN (SELECT "t"."p" FROM "t" WHERE "t"."c" = $1)`},
		"typed member": {&filter.Lookup{Table: "t", Project: "p", Where: typedCond(filter.WhereMember("a", &filter.Lookup{Table: "u", Project: "x"}), decimalType())}, false,
			`"docs"."id" IN (SELECT "t"."p" FROM "t" WHERE "t"."a" IN (SELECT "u"."x" FROM "u"))`},
		"typed in": {&filter.Lookup{Table: "t", Project: "p", Where: typedCond(filter.WhereIn("a", "1.50"), decimalType())}, false,
			`"docs"."id" IN (SELECT "t"."p" FROM "t" WHERE "t"."a" = ANY($1))`},
		"key member": {&filter.Lookup{Table: "t", Project: "p", Where: filter.WhereKeyMember([]string{"a", "b"}, &filter.Lookup{Table: "u", ProjectKey: []string{"x", "y"}, Where: filter.WhereEq("z", "q")})}, false,
			`"docs"."id" IN (SELECT "t"."p" FROM "t" WHERE ("t"."a", "t"."b") IN (SELECT "u"."x", "u"."y" FROM "u" WHERE "u"."z" = $1))`},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := NewSQLBuilder(memberSchema(), Postgres(PostgresConfig{})).Build(memberAST(t, "id", tc.l, tc.negate))
			require.NoError(t, err)
			assert.Equal(t, tc.where, res.Where)
		})
	}
}

func decimalType() []core.TypeInfo {
	types := []core.TypeInfo{{Type: core.FieldTypeDecimal}}
	return types
}

// On SQLite, which stores a decimal as text, a typed member compares both
// sides by value.
func TestMembership_TypedMemberComparesByValueOnSQLite(t *testing.T) {
	l := &filter.Lookup{Table: "t", Project: "p", Where: typedCond(filter.WhereMember("a", &filter.Lookup{Table: "u", Project: "x"}), decimalType())}
	res, err := NewSQLBuilder(memberSchema(), SQLite()).Build(memberAST(t, "id", l, false))
	require.NoError(t, err)
	assert.Equal(t, `"docs"."id" IN (SELECT "t"."p" FROM "t" WHERE parse_decimal_key("t"."a") IN (SELECT parse_decimal_key("u"."x") FROM "u"))`, res.Where)
}

// typedCond is c with its compared columns typed by types
// (filter.LookupCond.Types).
func typedCond(c *filter.LookupCond, types []core.TypeInfo) *filter.LookupCond {
	c.Types = types
	return c
}
