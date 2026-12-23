//go:build unit

package filtersql

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

var statusField = &filter.FieldSchema{ExternalName: "status", Table: "items", Column: "status", DataType: core.FieldTypeString} //nolint:gochecknoglobals // read-only

var colorField = &filter.FieldSchema{ExternalName: "attrs.color", DataType: core.FieldTypeString, //nolint:gochecknoglobals // read-only
	Path: &filter.JSONPath{Table: "items", Column: "attrs", Segments: []string{"color"}, Storage: filter.StorageJSONB}}

func buildWhere(t *testing.T, d Dialect, root *filter.FilterNode) *filter.SQLResult {
	t.Helper()
	res, err := NewSQLBuilder(&filter.ResourceSchema{Name: "items"}, d).Build(&filter.FilterAST{Root: root})
	require.NoError(t, err)
	return res
}

func notNode(c *filter.FilterNode) *filter.FilterNode {
	node := &filter.FilterNode{Op: filter.OpNot, Children: []*filter.FilterNode{c}}
	return node
}

func members(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = fmt.Sprintf("v%06d", i)
	}
	return out
}

func TestSetsBindOneParameter(t *testing.T) {
	for _, d := range []Dialect{Postgres(PostgresConfig{}), SQLite()} {
		for _, field := range []*filter.FieldSchema{statusField, colorField} {
			for _, op := range []filter.FilterOperator{filter.OpIn, filter.OpNin} {
				t.Run(d.Name()+" "+field.ExternalName+" "+string(op), func(t *testing.T) {
					small := buildWhere(t, d, &filter.FilterNode{Field: field, Op: op, Value: members(1)})
					large := buildWhere(t, d, &filter.FilterNode{Field: field, Op: op, Value: members(100_000)})
					assert.Equal(t, 1, small.ParamCount)
					assert.Equal(t, 1, large.ParamCount)
					assert.Len(t, large.Args, 1)
				})
			}
		}
	}
}

// An array's `$contains` list binds as one set: the statement is the same
// text and one parameter whatever the list's size.
func TestContainsBindsOneSet(t *testing.T) {
	tagsPath := &filter.FieldSchema{ExternalName: "attrs.tags", DataType: core.FieldTypeArray, Elem: core.FieldTypeString,
		Path: &filter.JSONPath{Table: "items", Column: "attrs", Segments: []string{"tags"}, Storage: filter.StorageJSONB}}
	labels := &filter.FieldSchema{ExternalName: "labels", Table: "items", Column: "labels", DataType: core.FieldTypeArray, Elem: core.FieldTypeString}
	contains := func(f *filter.FieldSchema, n int) *filter.FilterNode {
		contains := &filter.FilterNode{Field: f, Op: filter.OpContains, Value: members(n)}
		return contains
	}
	tests := []struct {
		name string
		d    Dialect
		Node func(n int) *filter.FilterNode
	}{
		{"pg path", Postgres(PostgresConfig{}), func(n int) *filter.FilterNode {
			node := notNode(contains(tagsPath, n))
			return node
		}},
		{"pg path by containment", Postgres(PostgresConfig{}), func(n int) *filter.FilterNode {
			filterNode := contains(tagsPath, n)
			return filterNode
		}},
		{"pg column", Postgres(PostgresConfig{}), func(n int) *filter.FilterNode {
			filterNode := contains(labels, n)
			return filterNode
		}},
		{"sqlite path", SQLite(), func(n int) *filter.FilterNode {
			filterNode := contains(tagsPath, n)
			return filterNode
		}},
		{"sqlite column", SQLite(), func(n int) *filter.FilterNode {
			filterNode := contains(labels, n)
			return filterNode
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			small := buildWhere(t, tt.d, tt.Node(2))
			large := buildWhere(t, tt.d, tt.Node(100_000))
			assert.Equal(t, small.Where, large.Where)
			assert.Equal(t, 1, large.ParamCount)
			assert.Len(t, large.Args, 1)
		})
	}
}

func TestSetRendering(t *testing.T) {
	decimalPath := &filter.FieldSchema{ExternalName: "attrs.price", DataType: core.FieldTypeDecimal,
		Path: &filter.JSONPath{Table: "items", Column: "attrs", Segments: []string{"price"}, Storage: filter.StorageJSONB}}
	boolPath := &filter.FieldSchema{ExternalName: "attrs.on", DataType: core.FieldTypeBool,
		Path: &filter.JSONPath{Table: "items", Column: "attrs", Segments: []string{"on"}, Storage: filter.StorageJSONB}}
	textColor := &filter.FieldSchema{ExternalName: "attrs.color", DataType: core.FieldTypeString,
		Path: &filter.JSONPath{Table: "items", Column: "attrs", Segments: []string{"color"}, Storage: filter.StorageText}}
	tagsPath := &filter.FieldSchema{ExternalName: "attrs.tags", DataType: core.FieldTypeArray, Elem: core.FieldTypeString,
		Path: &filter.JSONPath{Table: "items", Column: "attrs", Segments: []string{"tags"}, Storage: filter.StorageJSONB}}
	noContainment := Postgres(PostgresConfig{ContainmentMaxValues: -1})
	// A column's set on CockroachDB is typed by the catalog: a STRING
	// column's binds as it is, a CITEXT column's is cast to CITEXT[].
	crdbText := Cockroach(CockroachConfig{}).WithCatalog(core.Catalog{"items": {"status": {Type: "text", Base: "text"}}})
	crdbCitext := Cockroach(CockroachConfig{}).WithCatalog(core.Catalog{"items": {"status": {Type: "citext", Base: "citext"}}})
	tests := []struct {
		name  string
		d     Dialect
		Node  *filter.FilterNode
		where string
		args  []any
	}{
		{"pg column", Postgres(PostgresConfig{}), &filter.FilterNode{Field: statusField, Op: filter.OpIn, Value: []any{"a", "b"}},
			`"items"."status" = ANY($1)`, []any{`{a,b}`}},
		{"pg column nin", Postgres(PostgresConfig{}), &filter.FilterNode{Field: statusField, Op: filter.OpNin, Value: []any{"a"}},
			`"items"."status" <> ALL($1)`, []any{`{a}`}},
		{"pg NULL member makes a miss unknown", Postgres(PostgresConfig{}), &filter.FilterNode{Field: statusField, Op: filter.OpIn, Value: []any{"a", nil}},
			`("items"."status" = ANY($1) OR NULL)`, []any{`{a}`}},
		{"pg NULL member in nin", Postgres(PostgresConfig{}), &filter.FilterNode{Field: statusField, Op: filter.OpNin, Value: []any{nil, "a"}},
			`("items"."status" <> ALL($1) AND NULL)`, []any{`{a}`}},
		{"pg members array_out quotes", Postgres(PostgresConfig{}), &filter.FilterNode{Field: statusField, Op: filter.OpIn, Value: []any{"NULL", "null", "", "a b", "a,b", "{a}", `say "hi"`, `back\slash`, "Ωmega"}},
			`"items"."status" = ANY($1)`, []any{`{"NULL","null","","a b","a,b","{a}","say \"hi\"","back\\slash",Ωmega}`}},
		{"only NULL members", Postgres(PostgresConfig{}), &filter.FilterNode{Field: statusField, Op: filter.OpNin, Value: []any{nil}}, "NULL", []any{}},
		{"empty in", Postgres(PostgresConfig{}), &filter.FilterNode{Field: statusField, Op: filter.OpIn, Value: []any{}}, "1=0", []any{}},
		{"pg path string set by containment", Postgres(PostgresConfig{}), &filter.FilterNode{Field: colorField, Op: filter.OpIn, Value: []any{"red", "blue"}},
			`"items"."attrs" @> ANY($1::jsonb[])`, []any{`{"{\"color\":\"red\"}","{\"color\":\"blue\"}"}`}},
		{"pg path set beyond the containment bound", Postgres(PostgresConfig{ContainmentMaxValues: 1}), &filter.FilterNode{Field: colorField, Op: filter.OpIn, Value: []any{"red", "blue"}},
			`(CASE WHEN jsonb_typeof("items"."attrs" -> 'color') = 'string' THEN ("items"."attrs" ->> 'color') END) IN (SELECT unnest($1::text[]) AS v)`, []any{`{red,blue}`}},
		{"pg path set without containment", noContainment, &filter.FilterNode{Field: colorField, Op: filter.OpNin, Value: []any{"red"}},
			`(CASE WHEN jsonb_typeof("items"."attrs" -> 'color') = 'string' THEN ("items"."attrs" ->> 'color') END) NOT IN (SELECT unnest($1::text[]) AS v)`, []any{`{red}`}},
		{"pg path decimal set", Postgres(PostgresConfig{}), &filter.FilterNode{Field: decimalPath, Op: filter.OpIn, Value: []any{"9.5", "100"}},
			FieldExpr(Postgres(PostgresConfig{}), decimalPath) + " IN (SELECT unnest($1::text[])::numeric AS v)", []any{`{9.5,100}`}},
		{"pg path bool set", noContainment, &filter.FilterNode{Field: boolPath, Op: filter.OpIn, Value: []any{true}},
			FieldExpr(Postgres(PostgresConfig{}), boolPath) + " IN (SELECT unnest($1::text[])::boolean AS v)", []any{`{true}`}},
		{"pg text storage keeps the typed set", Postgres(PostgresConfig{}), &filter.FilterNode{Field: textColor, Op: filter.OpIn, Value: []any{"red"}},
			FieldExpr(Postgres(PostgresConfig{}), textColor) + " IN (SELECT unnest($1::text[]) AS v)", []any{`{red}`}},
		{"crdb column", crdbText, &filter.FilterNode{Field: statusField, Op: filter.OpIn, Value: []any{"a", "b"}},
			`"items"."status" = ANY($1)`, []any{`{a,b}`}},
		{"crdb citext column", crdbCitext, &filter.FilterNode{Field: statusField, Op: filter.OpIn, Value: []any{"a", "b"}},
			`"items"."status" = ANY($1::CITEXT[])`, []any{`{a,b}`}},
		{"crdb path string set by member", Cockroach(CockroachConfig{}), &filter.FilterNode{Field: colorField, Op: filter.OpIn, Value: []any{"red", "blue"}},
			`"items"."attrs" -> 'color' = ANY($1::JSONB[])`, []any{`{"\"red\"","\"blue\""}`}},
		{"crdb element set by containment", Cockroach(CockroachConfig{}), &filter.FilterNode{Field: tagsPath, Op: filter.OpSome,
			Children: []*filter.FilterNode{{Field: filter.ElementOf(tagsPath), Op: filter.OpIn, Value: []any{"a", "b"}}}},
			`("items"."attrs" IS NOT NULL AND ("items"."attrs" @> ($1::JSONB[])[1] OR "items"."attrs" @> ($1::JSONB[])[2]))`,
			[]any{`{"{\"tags\":[\"a\"]}","{\"tags\":[\"b\"]}"}`}},
		{"sqlite column", SQLite(), &filter.FilterNode{Field: statusField, Op: filter.OpIn, Value: []any{"a", "b"}},
			`"items"."status" IN (SELECT +value AS v FROM json_each(?1))`, []any{`["a","b"]`}},
		{"sqlite floats are REAL", SQLite(), &filter.FilterNode{Field: &filter.FieldSchema{ExternalName: "score", Table: "items", Column: "score", DataType: core.FieldTypeFloat}, Op: filter.OpNin, Value: []any{2.5, 8.172340535545245e18, 1.0}},
			`"items"."score" NOT IN (SELECT +value AS v FROM json_each(?1))`, []any{`[2.5,8.172340535545245e+18,1.0]`}},
		{"sqlite decimals", SQLite(), &filter.FilterNode{Field: &filter.FieldSchema{ExternalName: "amount", Table: "items", Column: "amount", DataType: core.FieldTypeDecimal}, Op: filter.OpIn, Value: []any{"9.5"}},
			`parse_decimal_key("items"."amount") IN (SELECT parse_decimal_key(value) FROM json_each(?1))`, []any{`["9.5"]`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := buildWhere(t, tt.d, tt.Node)
			assert.Equal(t, tt.where, res.Where)
			assert.Equal(t, tt.args, res.Args)
		})
	}
}

func TestContainmentOnlyWhereSelectionIsTwoValued(t *testing.T) {
	eq := func(f *filter.FieldSchema, v any) *filter.FilterNode {
		eq := &filter.FilterNode{Field: f, Op: filter.OpEq, Value: v}
		return eq
	}
	typed := FieldExpr(Postgres(PostgresConfig{}), colorField) + " = $1"
	nested := &filter.FieldSchema{ExternalName: "attrs.dims.w", DataType: core.FieldTypeFloat,
		Path: &filter.JSONPath{Table: "items", Column: "attrs", Segments: []string{"dims", "w"}, Storage: filter.StorageJSONB}}
	numbered := &filter.FieldSchema{ExternalName: "attrs.list.0", DataType: core.FieldTypeString,
		Path: &filter.JSONPath{Table: "items", Column: "attrs", Segments: []string{"list", "0"}, Storage: filter.StorageJSONB}}
	decimalPath := &filter.FieldSchema{ExternalName: "attrs.price", DataType: core.FieldTypeDecimal,
		Path: &filter.JSONPath{Table: "items", Column: "attrs", Segments: []string{"price"}, Storage: filter.StorageJSONB}}
	tests := []struct {
		name  string
		Node  *filter.FilterNode
		where string
		args  []any
	}{
		{"selected", eq(colorField, "red"), `"items"."attrs" @> $1::jsonb`, []any{`{"color":"red"}`}},
		{"nested members nest the fragment", eq(nested, 2.5), `"items"."attrs" @> $1::jsonb`, []any{`{"dims":{"w":2.5}}`}},
		{"under and / or", &filter.FilterNode{Op: filter.OpOr, Children: []*filter.FilterNode{eq(colorField, "red"), {Op: filter.OpAnd, Children: []*filter.FilterNode{eq(colorField, "blue"), eq(nested, 1.0)}}}},
			`("items"."attrs" @> $1::jsonb OR ("items"."attrs" @> $2::jsonb AND "items"."attrs" @> $3::jsonb))`, []any{`{"color":"red"}`, `{"color":"blue"}`, `{"dims":{"w":1}}`}},
		{"under not, typed", notNode(eq(colorField, "red")), "NOT (" + typed + ")", []any{"red"}},
		{"under not of or, typed", notNode(&filter.FilterNode{Op: filter.OpOr, Children: []*filter.FilterNode{eq(colorField, "red"), eq(colorField, "blue")}}),
			"NOT ((" + typed + " OR " + FieldExpr(Postgres(PostgresConfig{}), colorField) + " = $2))", []any{"red", "blue"}},
		{"double negation selects again", notNode(notNode(eq(colorField, "red"))), `NOT (NOT ("items"."attrs" @> $1::jsonb))`, []any{`{"color":"red"}`}},
		{"NULL equality stays typed", eq(colorField, nil), FieldExpr(Postgres(PostgresConfig{}), colorField) + " = $1", []any{nil}},
		{"a numeric member is an object key", eq(numbered, "x"), `"items"."attrs" @> $1::jsonb`, []any{`{"list":{"0":"x"}}`}},
		{"decimals stay typed", eq(decimalPath, "9.5"), FieldExpr(Postgres(PostgresConfig{}), decimalPath) + " = $1::numeric", []any{"9.5"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := buildWhere(t, Postgres(PostgresConfig{}), tt.Node)
			assert.Equal(t, tt.where, res.Where)
			assert.Equal(t, tt.args, res.Args)
		})
	}
}

// An unsigned operand above int64 is a value an integer column on no
// provider holds (corevalue.ErrIntegerBeyondStorage): each dialect refuses it,
// alone, in a set or in an integer array's $contains, as the request's
// E2073 naming the field, before a statement runs.
func TestSetMembersOutsideTheDialect(t *testing.T) {
	big := uint64(math.MaxInt64) + 1
	count := &filter.FieldSchema{ExternalName: "count", Table: "items", Column: "count", DataType: core.FieldTypeInt, NumberKind: reflect.Uint64}
	native := &filter.FieldSchema{ExternalName: "counts", Table: "items", Column: "counts", DataType: core.FieldTypeArray, Elem: core.FieldTypeInt, NumberKind: reflect.Uint64}
	for _, d := range []Dialect{Postgres(PostgresConfig{}), SQLite()} {
		for name, node := range map[string]*filter.FilterNode{
			"eq":       {Field: count, Op: filter.OpEq, Value: big},
			"in":       {Field: count, Op: filter.OpIn, Value: []any{uint64(1), big}},
			"contains": {Field: native, Op: filter.OpContains, Value: []any{uint64(1), big}},
		} {
			_, err := NewSQLBuilder(&filter.ResourceSchema{Name: "items"}, d).Build(&filter.FilterAST{Root: node})
			assertValueMismatch(t, err, node.Field.ExternalName, d.Name()+" "+name)
		}
	}

	// A document's number is no integer column's: PostgreSQL reads the
	// member as numeric, which holds it, while SQLite's driver binds no
	// integer above int64.
	member := &filter.FieldSchema{ExternalName: "doc.n", DataType: core.FieldTypeInt, NumberKind: reflect.Uint64,
		Path: &filter.JSONPath{Table: "items", Column: "doc", Segments: []string{"n"}, Storage: filter.StorageJSONB}}
	_, err := NewSQLBuilder(&filter.ResourceSchema{Name: "items"}, Postgres(PostgresConfig{})).Build(&filter.FilterAST{Root: &filter.FilterNode{Field: member, Op: filter.OpGt, Value: big}})
	require.NoError(t, err)
	counts := &filter.FieldSchema{ExternalName: "doc.counts", DataType: core.FieldTypeArray, Elem: core.FieldTypeInt,
		Path: &filter.JSONPath{Table: "items", Column: "doc", Segments: []string{"counts"}, Storage: filter.StorageJSON}}
	_, err = NewSQLBuilder(&filter.ResourceSchema{Name: "items"}, SQLite()).Build(&filter.FilterAST{Root: &filter.FilterNode{Field: counts, Op: filter.OpContains, Value: []any{big}}})
	assertValueMismatch(t, err, "doc.counts", "a document array's set ends at int64 on SQLite")
}

func assertValueMismatch(t *testing.T, err error, field, msg string) {
	t.Helper()
	require.ErrorIs(t, err, quarryerr.CodeValueTypeMismatch, msg)
	pe, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, msg)
	assert.Equal(t, field, pe.Details[quarryerr.DetailField], msg)
}
