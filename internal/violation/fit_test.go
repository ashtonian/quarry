//go:build unit

package violation

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/quarryerr"
)

// A column holds a value or not by its type, its length and its digits; of a
// type whose range is not known, or a value that is no such type's, the
// answer is neither.
func TestValue_Fit(t *testing.T) {
	five := core.CatalogColumn{Base: "character varying", Length: 5}
	price := core.CatalogColumn{Base: "numeric", Numeric: &core.Numeric{Precision: 5, Scale: 2}}
	of := func(base string) core.CatalogColumn {
		column := core.CatalogColumn{Base: base}
		return column
	}
	for _, tt := range []struct {
		name   string
		column core.CatalogColumn
		stored any
		want   fit
	}{
		{"NULL", five, nil, fitHeld},
		{"a string of its length", five, "abcde", fitHeld},
		{"characters, not bytes", five, "ééééé", fitHeld},
		{"spaces past its length", five, "abcde   ", fitHeld},
		{"a string past its length", five, "abcdef", fitRefused},
		{"spaces before a character past its length", five, "abcde  f", fitRefused},
		{"no declared length", of("character varying"), strings.Repeat("a", 1000), fitHeld},
		{"a text column", of("text"), strings.Repeat("a", 1000), fitHeld},
		{"a bit string of another length", core.CatalogColumn{Base: "bit", Length: 3}, "10", fitRefused},
		{"a shorter varying bit string", core.CatalogColumn{Base: "bit varying", Length: 3}, "10", fitHeld},
		{"a longer varying bit string", core.CatalogColumn{Base: "bit varying", Length: 3}, "1010", fitRefused},
		{"the least smallint", of("smallint"), int64(-32768), fitHeld},
		{"below the least smallint", of("smallint"), int64(-32769), fitRefused},
		{"the greatest integer", of("integer"), int64(2147483647), fitHeld},
		{"past the greatest integer", of("integer"), int64(2147483648), fitRefused},
		{"past the greatest bigint, as text", of("bigint"), "9223372036854775808", fitRefused},
		{"a fraction for an integer", of("integer"), "1.5", fitUnknown},
		{"no number for an integer", of("integer"), "one", fitUnknown},
		{"digits that round to the precision", price, "999.994", fitHeld},
		{"digits that round past the precision", price, "999.995", fitRefused},
		{"any digits of a bare numeric", of("numeric"), strings.Repeat("9", 1000), fitHeld},
		{"a real", of("real"), 1.5, fitHeld},
		{"past a real", of("real"), 1e300, fitRefused},
		{"a number a real holds only as zero", of("real"), 1e-300, fitRefused},
		{"zero in a real", of("real"), 0.0, fitHeld},
		{"past a double", of("double precision"), "1e400", fitRefused},
		{"a list of fitting elements", core.CatalogColumn{Base: "character varying[]", Length: 5}, `["a","abcde",null]`, fitHeld},
		{"a list with an element past its length", core.CatalogColumn{Base: "character varying[]", Length: 5}, `["a","abcdef"]`, fitRefused},
		{"a list with a number past its range", of("smallint[]"), `[1,40000]`, fitRefused},
		{"a list that is no JSON", of("smallint[]"), `{1,2}`, fitUnknown},
		{"a document", of("jsonb"), `{"a":[1,{"b":2.5e3}],"c":"1e200000"}`, fitHeld},
		{"a document's number past a numeric", of("jsonb"), `{"a":[1,{"b":1e200000}]}`, fitRefused},
		{"a document's number of too many places", of("jsonb"), `{"a":1e-20000}`, fitRefused},
		{"a document's zero of any exponent", of("jsonb"), `{"a":0e200000}`, fitHeld},
		{"an enum's label", core.CatalogColumn{Base: "mood", Enum: true}, "ok", fitHeld},
		{"a type not known", of("tsvector"), "a", fitUnknown},
		{"a column of no type", core.CatalogColumn{}, "a", fitUnknown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := Value{Declared: tt.column, Stored: tt.stored}
			assert.Equal(t, tt.want, v.fit())
			v.Evaluated = true
			evaluated := v.fit()
			assert.NotEqual(t, fitRefused, evaluated, "a value not held here is refused by none")
		})
	}
	part := Value{Declared: five, Stored: `{"a":"abcdef"}`, Part: true}
	assert.Equal(t, fitUnknown, part.fit(), "a part of the text a column holds")
}

// The refused value is the first its column cannot hold: one a body gave
// before one the server filled. With none, every member may have given it,
// or the ones not known to fit, unless a value the server filled may be the
// one.
func TestError_NamesTheValueItsColumnCannotHold(t *testing.T) {
	short := core.CatalogColumn{Base: "character varying", Length: 2}
	whole := core.CatalogColumn{Base: "integer"}
	unknown := core.CatalogColumn{Base: "tsvector"}
	fits := Value{Column: "name", Declared: short, Stored: "ab", Member: "title"}
	number := Value{Column: "rank", Declared: whole, Stored: int64(1), Member: "rank"}
	unsettled := Value{Column: "terms", Declared: unknown, Stored: "a", Member: "terms"}
	tooLong := Value{Column: "name", Declared: short, Stored: "abc", Member: "title"}
	filled := Value{Column: "stamp", Declared: short, Stored: "abc"}
	key := Value{Column: "id", Declared: short, Stored: "k"}
	counter := Value{Column: "version", Declared: whole, Evaluated: true}
	for _, tt := range []struct {
		name    string
		rows    []Row
		columns []string
		members []string
		index   int
	}{
		{"a body's", []Row{{Index: 4, Values: []Value{key, number, tooLong}}}, []string{"name"}, []string{"title"}, 4},
		{"a later row's", []Row{{Index: 0, Values: []Value{fits}}, {Index: 1, Values: []Value{tooLong}}}, []string{"name"}, []string{"title"}, 1},
		{"the server's", []Row{{Index: 0, Values: []Value{fits}}, {Index: 1, Values: []Value{fits, filled}}}, []string{"stamp"}, nil, 1},
		{"a body's before the server's", []Row{{Index: 0, Values: []Value{filled, tooLong}}}, []string{"name"}, []string{"title"}, 0},
		{"none known, a counter among them", []Row{{Index: -1, Values: []Value{fits, counter}}}, nil, nil, -1},
		{"none known", []Row{{Index: 0, Values: []Value{key, fits, number}}}, nil, []string{"title", "rank"}, 0},
		{"none known, one not settled", []Row{{Index: 0, Values: []Value{fits, unsettled}}}, nil, []string{"terms"}, 0},
		{"none known of several rows", []Row{{Index: 0, Values: []Value{fits}}, {Index: 1, Values: []Value{fits}}}, nil, []string{"title"}, -1},
		{"nothing written", nil, nil, nil, -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := &backend.Resource{Table: "items"}
			got := Error(res, backend.Violation{Kind: quarryerr.ConstraintRange, Err: assert.AnError}, Written{Index: -1, Rows: tt.rows})
			want := &quarryerr.ConstraintError{Table: "items", Kind: quarryerr.ConstraintRange, Columns: tt.columns, Members: tt.members, Index: tt.index, Err: assert.AnError}
			assert.Equal(t, want, got)
		})
	}
}

// Only a number past a real's range is an overflow: another value its column
// cannot hold is the database's to refuse.
func TestOverflow(t *testing.T) {
	ratio := core.CatalogColumn{Base: "real"}
	price := core.CatalogColumn{Base: "double precision"}
	short := core.CatalogColumn{Base: "character varying", Length: 2}
	given := Value{Column: "ratio", Declared: ratio, Stored: 1e300, Member: "share"}
	listed := Value{Column: "ratios", Declared: core.CatalogColumn{Base: "real[]"}, Stored: `[1.5,1e-300]`, Member: "shares"}
	filled := Value{Column: "scale", Declared: ratio, Stored: -1e300}
	fits := Value{Column: "ratio", Declared: ratio, Stored: 0.1, Member: "share"}
	double := Value{Column: "price", Declared: price, Stored: 1e300, Member: "price"}
	tooLong := Value{Column: "name", Declared: short, Stored: "abc", Member: "title"}
	for _, tt := range []struct {
		name    string
		rows    []Row
		column  string
		members []string
		index   int
	}{
		{"none", []Row{{Index: 0, Values: []Value{fits, double}}}, "", nil, 0},
		{"another column's violation", []Row{{Index: 0, Values: []Value{tooLong}}}, "", nil, 0},
		{"a body's", []Row{{Index: 0, Values: []Value{fits, tooLong}}, {Index: 1, Values: []Value{given}}}, "ratio", []string{"share"}, 1},
		{"an element", []Row{{Index: -1, Values: []Value{listed}}}, "ratios", []string{"shares"}, -1},
		{"the server's", []Row{{Index: 0, Values: []Value{fits, filled}}}, "scale", nil, 0},
		{"a body's before the server's", []Row{{Index: 0, Values: []Value{filled}}, {Index: 1, Values: []Value{given}}}, "ratio", []string{"share"}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := Overflow(&backend.Resource{Table: "items"}, Written{Index: -1, Rows: tt.rows})
			if tt.column == "" {
				assert.Nil(t, got)
				return
			}
			want := &quarryerr.ConstraintError{Table: "items", Kind: quarryerr.ConstraintRange, Columns: []string{tt.column}, Members: tt.members, Index: tt.index, Err: errOverflow}
			assert.Equal(t, want, got)
		})
	}
}

// A limit of the database's own refuses a value for its size, and the values
// long enough to pass one alone tell whose it was.
func TestError_BlamesAValueByItsLength(t *testing.T) {
	long := strings.Repeat("x", leastLimit)
	half := long[:leastLimit/2]
	value := func(column, member, base string, stored any) Value {
		v := Value{Column: column, Member: member, Declared: core.CatalogColumn{Base: base}, Stored: stored}
		return v
	}
	short := Row{Table: "items", Index: 0, Values: []Value{value("id", "id", "text", "a"), value("body", "body", "text", "b"), value("rank", "rank", "integer", int64(1))}}
	type blamed struct {
		Members, Columns []string
		Index            int
	}
	for _, tt := range []struct {
		name string
		rows []Row
		want blamed
	}{
		{"the long one of a batch", []Row{short, {Table: "items", Index: 1, Values: []Value{value("id", "id", "text", "c"), value("body", "body", "text", long)}}},
			blamed{Members: []string{"body"}, Columns: []string{"body"}, Index: 1}},
		{"either of two long ones", []Row{{Table: "items", Values: []Value{value("title", "title", "text", long), value("body", "body", "jsonb", long)}}},
			blamed{Members: []string{"title", "body"}}},
		{"several that pass it together", []Row{{Table: "items", Values: []Value{value("title", "title", "text", half), value("body", "body", "text", half), value("rank", "rank", "integer", int64(1))}}},
			blamed{Members: []string{"title", "body"}}},
		{"a list its elements' headers make long", []Row{{Table: "items", Values: []Value{value("title", "title", "text", half), value("tags", "tags", "text[]", half)}}},
			blamed{Members: []string{"tags"}, Columns: []string{"tags"}}},
		{"a part of a document", []Row{{Table: "items", Index: -1, Values: []Value{{Column: "doc", Member: "doc", Declared: core.CatalogColumn{Base: "jsonb"}, Stored: "a", Part: true}, value("title", "title", "text", "b")}}},
			blamed{Members: []string{"doc"}, Columns: []string{"doc"}, Index: -1}},
		{"one the server filled", []Row{{Table: "items", Values: []Value{value("title", "title", "text", "b"), value("token", "", "text", long)}}},
			blamed{Index: -1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := backend.Violation{Kind: quarryerr.ConstraintRange, TooLong: true}
			err := Error(&backend.Resource{Table: "items"}, v, Written{Index: -1, Rows: tt.rows})
			got := blamed{Members: err.Members, Columns: err.Columns, Index: err.Index}
			assert.Equal(t, tt.want, got)
		})
	}
}
