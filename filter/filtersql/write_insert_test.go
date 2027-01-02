//go:build unit

package filtersql_test

import (
	"cmp"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/sqlwrite"
	"github.com/ashtonian/quarry/rowtype"
)

// insertDialects are catalogDialects, and PostgreSQL's without a catalog.
func insertDialects(t *testing.T, catalog core.Catalog) []sqlwrite.Dialect {
	t.Helper()
	dialects := append(catalogDialects(t, catalog), writing(t, filtersql.Postgres(filtersql.PostgresConfig{})))
	return dialects
}

// insertedRows are rows as d inserts them: the source an INSERT INTO table reads
// them from, and the parameters it binds.
func insertedRows(d sqlwrite.Dialect, table string, columns []string, types []core.TypeInfo, rows [][]any) (source string, args []any, err error) {
	inserted, err := d.InsertRows(table, columns, types, nil)
	if err != nil {
		return "", nil, err
	}
	args, err = inserted.Args(rows)
	if err != nil {
		return "", nil, err
	}
	params := inserted.Params(len(rows))
	if params != len(args) {
		err = fmt.Errorf("%d rows bind %d parameters, where Params says %d", len(rows), len(args), params)
		return "", nil, err
	}
	source = inserted.SQL(len(rows))
	return source, args, nil
}

// values is an array parameter's values, its pointers followed.
func values(t *testing.T, array any) []any {
	t.Helper()
	switch typed := array.(type) {
	case dialect.ArrayParam[uuid.UUID]:
		out := elements(typed)
		return out
	case dialect.ArrayParam[dialect.Date]:
		out := elements(typed)
		return out
	case dialect.ArrayParam[dialect.Timestamp]:
		out := elements(typed)
		return out
	case dialect.ArrayParam[dialect.TimeOfDay]:
		out := elements(typed)
		return out
	case dialect.ArrayParam[rowtype.Interval]:
		out := elements(typed)
		return out
	}
	held := reflect.ValueOf(array)
	require.Equal(t, reflect.Slice, held.Kind(), "%T", array)
	out := make([]any, held.Len())
	for i := range out {
		element := held.Index(i)
		kind := element.Kind()
		if kind == reflect.Pointer || kind == reflect.Slice {
			if element.IsNil() {
				continue
			}
		}
		if kind == reflect.Pointer {
			element = element.Elem()
		}
		out[i] = element.Interface()
	}
	return out
}

// elements is a typed array's values, nil for its NULLs.
func elements[T dialect.Element](array dialect.ArrayParam[T]) []any {
	out := make([]any, len(array))
	for i, element := range array {
		if element.Valid {
			out[i] = element.V
		}
	}
	return out
}

// An insert refuses what no column stores, naming the row and the column,
// whether it binds one row or several: a row of another width than the columns,
// bytes for text, an integer past int64, text of no encoding for a column of
// text; on CockroachDB, a table its catalog lacks.
func TestInsertRows_RefusesWhatNoColumnStores(t *testing.T) {
	catalog := core.Catalog{"items": {
		"id":   {Type: "text", Base: "text"},
		"blob": {Type: "text", Base: "text"},
		"n":    {Type: "bigint", Base: "bigint"},
	}}
	text := core.TypeInfo{Type: core.FieldTypeString}
	integer := core.TypeInfo{Type: core.FieldTypeInt}
	document := core.TypeInfo{Type: core.FieldTypeObject}
	held := []any{"a", "b"}
	for _, d := range insertDialects(t, catalog) {
		t.Run(d.Name(), func(t *testing.T) {
			_, _, err := insertedRows(d, "items", []string{"id", "n"}, []core.TypeInfo{text, integer}, [][]any{{"a", int64(1)}, {"b"}})
			require.EqualError(t, err, "row 1 holds 1 values for 2 columns")
			for _, tt := range []struct {
				name, column string
				kind         core.TypeInfo
				stored       any
				want         string
			}{
				{"bytes for text", "blob", text, []byte{1}, "column blob: expected a string, got an array"},
				{"an integer past int64", "n", integer, uint64(math.MaxUint64), "column n: " + corevalue.ErrIntegerBeyondStorage.Error() + ": 18446744073709551615"},
			} {
				t.Run(tt.name, func(t *testing.T) {
					columns, types := []string{"id", tt.column}, []core.TypeInfo{text, tt.kind}
					_, _, err := insertedRows(d, "items", columns, types, [][]any{{held[0], tt.stored}})
					require.ErrorContains(t, err, "row 0: "+tt.want)
					_, _, err = insertedRows(d, "items", columns, types, [][]any{{held[0], nil}, {held[1], tt.stored}})
					require.ErrorContains(t, err, "row 1: "+tt.want)
				})
			}
		})
	}
	for _, d := range catalogDialects(t, catalog) {
		for _, stored := range []any{"\xff", []byte{0xff}} {
			_, _, err := insertedRows(d, "items", []string{"blob"}, []core.TypeInfo{document}, [][]any{{stored}})
			require.EqualError(t, err, "row 0: column blob: the stored text is not valid UTF-8, which no column of text holds", d.Name())
		}
	}
	d, err := sqlwrite.Of(filtersql.Cockroach(filtersql.CockroachConfig{}).WithCatalog(catalog))
	require.NoError(t, err)
	_, _, err = insertedRows(d, "absent", []string{"id"}, []core.TypeInfo{text}, [][]any{{"a"}})
	require.ErrorIs(t, err, core.ErrCatalogUnchecked)
	assert.ErrorContains(t, err, "column id: ")
}

// One row is a VALUES list. More are one array per column, whose statement is
// the same for any number of them, where the catalog declares every column, and
// a longer VALUES list where it does not.
func TestInsertRows_BindsAnArrayAColumnForSeveralRows(t *testing.T) {
	catalog := core.Catalog{"items": {
		"id":   {Type: "text", Base: "text"},
		"n":    {Type: "integer", Base: "integer"},
		"cost": {Type: "numeric", Base: "numeric"},
	}}
	columns := []string{"id", "n", "cost"}
	types := []core.TypeInfo{{Type: core.FieldTypeString}, {Type: core.FieldTypeInt}, {Type: core.FieldTypeDecimal}}
	stamps := []string{"NOW()"}
	const (
		one      = "VALUES ($1, $2, $3, NOW())"
		unnested = "SELECT c1, c2, c3::numeric, NOW() FROM unnest($1::text[], $2::bigint[], $3::text[]) AS v(c1, c2, c3)"
	)
	for _, d := range catalogDialects(t, catalog) {
		inserted, err := d.InsertRows("items", columns, types, stamps)
		require.NoError(t, err)
		typed := map[string]string{"cockroachdb": strings.Replace(one, "$2", "$2::INT8", 1)}
		assert.Equal(t, cmp.Or(typed[d.Name()], one), inserted.SQL(1), d.Name())
		assert.Equal(t, 3, inserted.Params(1), d.Name())
		for _, rows := range []int{2, 3, 5000} {
			assert.Equal(t, unnested, inserted.SQL(rows), d.Name())
			assert.Equal(t, 3, inserted.Params(rows), d.Name())
		}
	}
	for _, catalog := range []core.Catalog{nil, {}, {"items": {"id": {Type: "text", Base: "text"}}}} {
		d, err := sqlwrite.Of(filtersql.Postgres(filtersql.PostgresConfig{}).WithCatalog(catalog))
		require.NoError(t, err)
		inserted, err := d.InsertRows("items", columns, types, stamps)
		require.NoError(t, err)
		assert.Equal(t, one, inserted.SQL(1))
		assert.Equal(t, one+", ($4, $5, $6, NOW())", inserted.SQL(2))
		assert.Equal(t, 6, inserted.Params(2))
	}
}

// A column of several rows binds as an array of its own type where the values'
// storage form is that type's Go value, and as texts cast to the column's type
// otherwise, NULL a nil among them.
func TestInsertRows_TypesEachColumnsArray(t *testing.T) {
	scalar := func(kind core.FieldType) core.TypeInfo {
		t := core.TypeInfo{Type: kind}
		return t
	}
	list := core.TypeInfo{Type: core.FieldTypeArray, Elem: core.FieldTypeString}
	for _, tt := range []struct {
		name          string
		base          string
		kind          core.TypeInfo
		stored        any
		element, cast string
		want          any
	}{
		{"an integer", "bigint", scalar(core.FieldTypeInt), int64(7), "bigint", "", int64(7)},
		{"a narrower integer", "smallint", scalar(core.FieldTypeInt), int64(7), "bigint", "", int64(7)},
		{"an integer in a column of text", "text", scalar(core.FieldTypeInt), int64(7), "text", "", "7"},
		{"a double", "double precision", scalar(core.FieldTypeFloat), 0.5, "double precision", "", 0.5},
		{"a real, which rounds the text", "real", scalar(core.FieldTypeFloat), 0.5, "text", "real", "0.5"},
		{"a boolean", "boolean", scalar(core.FieldTypeBool), true, "boolean", "", true},
		{"a timestamp", "timestamp with time zone", scalar(core.FieldTypeTimestamp), "2026-01-02T03:04:05.000001700Z", "timestamp with time zone", "", time.Date(2026, time.January, 2, 3, 4, 5, 2000, time.UTC)},
		{"a UUID", "uuid", scalar(core.FieldTypeUUID), "00000000-0000-0000-0000-0000000000ff", "uuid", "", uuid.UUID{15: 0xff}},
		{"a UUID in a column of text", "text", scalar(core.FieldTypeUUID), "00000000-0000-0000-0000-0000000000FF", "text", "", "00000000-0000-0000-0000-0000000000ff"},
		{"bytes", "bytea", scalar(core.FieldTypeBytes), []byte{0, 1}, "bytea", "", []byte{0, 1}},
		{"a decimal", "numeric", scalar(core.FieldTypeDecimal), "1.50", "text", "numeric", "1.5"},
		{"a date in a column of text", "text", scalar(core.FieldTypeDate), "2026-01-02", "text", "", "2026-01-02"},
		{"text in a character column, whose cast would cut it", "character", scalar(core.FieldTypeString), "ab", "text", "", "ab"},
		{"text in a varchar column", "character varying", scalar(core.FieldTypeString), "ab", "text", "character varying", "ab"},
		{"text in an enum column", `app."Mood"`, scalar(core.FieldTypeString), "ok", "text", `app."Mood"`, "ok"},
		{"a bit string", "bit", scalar(core.FieldTypeString), "101", "text", "bit varying", "101"},
		{"a list, which unnest would flatten", "text[]", list, `["a b","c"]`, "text", "text[]", `{"a b",c}`},
		{"a list of a declared length", "character[]", list, `["a"]`, "text", "text[]", `{a}`},
		{"a document", "jsonb", scalar(core.FieldTypeObject), `{"a":1}`, "text", "jsonb", `{"a":1}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			catalog := core.Catalog{"docs": {"held": {Type: tt.base, Base: tt.base, Length: 5}}}
			for _, d := range catalogDialects(t, catalog) {
				query, args, err := insertedRows(d, "docs", []string{"held"}, []core.TypeInfo{tt.kind}, [][]any{{tt.stored}, {nil}})
				require.NoError(t, err)
				selected := "c1"
				if tt.cast != "" {
					selected += "::" + tt.cast
				}
				assert.Equal(t, "SELECT "+selected+" FROM unnest($1::"+tt.element+"[]) AS v(c1)", query, d.Name())
				assert.Equal(t, []any{tt.want, nil}, values(t, args[0]), d.Name())
			}
		})
	}
}

// Dates and times bind in their columns' binary forms on PostgreSQL, which reads
// those faster than it parses their texts, and as texts on CockroachDB, which
// does not. In a column of another type they are texts on both.
func TestInsertRows_BindsTimesInTheFormTheDatabaseReadsFastest(t *testing.T) {
	stamp := time.Date(2026, time.January, 2, 3, 4, 5, 2000, time.UTC)
	day := time.Date(2026, time.January, 2, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name   string
		base   string
		kind   core.FieldType
		stored string
		text   string
		binary any
	}{
		{"a timestamp", "timestamp without time zone", core.FieldTypeTimestamp, "2026-01-02T03:04:05.000001700Z", "2026-01-02T03:04:05.000001700Z", dialect.Timestamp(stamp)},
		{"a date", "date", core.FieldTypeDate, "2026-01-02", "2026-01-02", dialect.Date(day)},
		{"a time of day", "time without time zone", core.FieldTypeTime, "23:59:59.999999", "23:59:59.999999", dialect.TimeOfDay(24*time.Hour - time.Microsecond)},
		{"an interval", "interval", core.FieldTypeInterval, "P1Y-2DT-0.5S", "P1Y-2DT-0.5S", rowtype.Interval{Months: 12, Days: -2, Microseconds: -500_000}},
		{"a date in a timestamp column", "timestamp without time zone", core.FieldTypeDate, "2026-01-02", "2026-01-02", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			catalog := core.Catalog{"docs": {"held": {Type: tt.base, Base: tt.base}}}
			for _, d := range catalogDialects(t, catalog) {
				query, args, err := insertedRows(d, "docs", []string{"held"}, []core.TypeInfo{{Type: tt.kind}}, [][]any{{tt.stored}, {nil}})
				require.NoError(t, err)
				name := d.Name()
				if name == "postgres" && tt.binary != nil {
					assert.Equal(t, "SELECT c1 FROM unnest($1::"+tt.base+"[]) AS v(c1)", query)
					assert.Equal(t, []any{tt.binary, nil}, values(t, args[0]))
					continue
				}
				assert.Equal(t, "SELECT c1::"+tt.base+" FROM unnest($1::text[]) AS v(c1)", query, d.Name())
				assert.Equal(t, []any{tt.text, nil}, values(t, args[0]), d.Name())
			}
		})
	}
}

// A list binds as the literal of its elements' texts, whatever its JSON text
// escapes or its elements hold, and one with a NULL element is refused.
func TestInsertRows_WritesAListAsItsLiteral(t *testing.T) {
	for _, tt := range []struct {
		name, base string
		elem       core.FieldType
		stored     string
		want       string
		refused    string
	}{
		{name: "an empty list", base: "text[]", elem: core.FieldTypeString, stored: `[]`, want: `{}`},
		{name: "plain texts", base: "text[]", elem: core.FieldTypeString, stored: `["a","b"]`, want: `{a,b}`},
		{name: "texts a literal quotes", base: "text[]", elem: core.FieldTypeString, stored: `["", "null", "a,b", "{}", " "]`, want: `{"","null","a,b","{}"," "}`},
		{name: "texts JSON escapes", base: "text[]", elem: core.FieldTypeString, stored: `["\"\\","\u003c\n","\u00e9\ud83d\ude00"]`, want: "{\"\\\"\\\\\",\"<\n\",\u00e9\U0001f600}"},
		{name: "integers past a double's", base: "bigint[]", elem: core.FieldTypeInt, stored: `[9007199254740993,-1]`, want: `{9007199254740993,-1}`},
		{name: "booleans", base: "boolean[]", elem: core.FieldTypeBool, stored: `[true,false]`, want: `{true,false}`},
		{name: "documents", base: "jsonb[]", elem: core.FieldTypeObject, stored: `[{"a":"b c"},[1]]`, want: `{"{\"a\":\"b c\"}",[1]}`},
		{name: "a NULL element", base: "text[]", elem: core.FieldTypeString, stored: `["a",null]`, refused: "array element 1 is NULL"},
		{name: "no list", base: "text[]", elem: core.FieldTypeString, stored: `{"a":1}`, refused: "no JSON array"},
		{name: "a list cut short", base: "text[]", elem: core.FieldTypeString, stored: `["a"`, refused: "no JSON array"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			catalog := core.Catalog{"docs": {"held": {Type: tt.base, Base: tt.base}}}
			for _, d := range catalogDialects(t, catalog) {
				_, args, err := insertedRows(d, "docs", []string{"held"}, []core.TypeInfo{{Type: core.FieldTypeArray, Elem: tt.elem}}, [][]any{{tt.stored}, {nil}})
				if tt.refused != "" {
					require.ErrorContains(t, err, tt.refused, d.Name())
					continue
				}
				require.NoError(t, err, d.Name())
				assert.Equal(t, []any{tt.want, nil}, values(t, args[0]), d.Name())
			}
		})
	}
}

// An array of a column's own type binds as its literal where a value is held in
// another form than the type's Go value, or is a timestamp halfway between two
// microseconds, which the database rounds.
func TestInsertRows_WritesAnArrayOfAnotherFormAsItsLiteral(t *testing.T) {
	catalog := core.Catalog{"docs": {
		"n":    {Type: "bigint", Base: "bigint"},
		"blob": {Type: "bytea", Base: "bytea"},
		"at":   {Type: "timestamp with time zone", Base: "timestamp with time zone"},
	}}
	columns := []string{"n", "blob"}
	types := []core.TypeInfo{{Type: core.FieldTypeInt}, {Type: core.FieldTypeJSON, Valuer: true}}
	for _, d := range catalogDialects(t, catalog) {
		_, args, err := insertedRows(d, "docs", columns, types, [][]any{{int64(1), "a b"}, {"2", nil}, {nil, []byte("c")}})
		require.NoError(t, err)
		assert.Equal(t, []any{"{1,2,NULL}", `{"a b",NULL,c}`}, args, d.Name())
		_, args, err = insertedRows(d, "docs", []string{"at"}, []core.TypeInfo{{Type: core.FieldTypeTimestamp}}, [][]any{{"2026-01-02T03:04:05.000000500Z"}, {nil}})
		require.NoError(t, err)
		assert.Equal(t, []any{"{2026-01-02T03:04:05.000000500Z,NULL}"}, args, d.Name())
	}
}

// Each storage form (corevalue.StorageValue) binds alike in one row and in
// several: what a type writes itself is its text, whatever it spells; a
// document's JSON null is SQL NULL but in a column the resource declares JSON,
// and in one of text where the type wrote the text itself; a byte field's bytes
// are their base64 text in a column of JSON, and their text in one of text.
func TestInsertRows_WritesEachStorageForm(t *testing.T) {
	catalog := core.Catalog{"docs": {
		"json":   {Type: "jsonb", Base: "jsonb"},
		"domain": {Type: "held", Domain: true, Base: "json"},
		"text":   {Type: "text", Base: "text"},
		"folded": {Type: "citext", Base: "citext"},
		"list":   {Type: "numeric[]", Base: "numeric[]"},
	}}
	document := core.TypeInfo{Type: core.FieldTypeObject}
	written := core.TypeInfo{Type: core.FieldTypeObject, Valuer: true}
	declared := core.TypeInfo{Type: core.FieldTypeJSON, SQLType: core.SQLJSON}
	bytes := core.TypeInfo{Type: core.FieldTypeBytes}
	list := core.TypeInfo{Type: core.FieldTypeArray, Elem: core.FieldTypeString}
	stamp := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	for _, tt := range []struct {
		name       string
		kind       core.TypeInfo
		stored     any
		json, text any
	}{
		{"an object", document, `{"b":1, "a":2}`, `{"b":1, "a":2}`, `{"b":1, "a":2}`},
		{"a string", document, `"q"`, `"q"`, `"q"`},
		{"the JSON null", document, `null`, nil, nil},
		{"the JSON null of a column declared JSON", declared, `null`, `null`, `null`},
		{"NULL", document, nil, nil, nil},
		{"a null a type writes itself", written, `null`, nil, `null`},
		{"bytes a type writes itself", written, []byte(`[1]`), `[1]`, `[1]`},
		{"text that is no JSON", written, `v1`, `v1`, `v1`},
		{"a number a type writes itself", written, int64(7), `7`, `7`},
		{"a time a type writes itself", written, stamp, `"2026-01-02T03:04:05Z"`, `2026-01-02T03:04:05Z`},
		{"a list", list, `["x",1]`, `["x",1]`, `["x",1]`},
		{"bytes", bytes, []byte(`{"b":2}`), `"eyJiIjoyfQ=="`, `{"b":2}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for column, want := range map[string]any{"json": tt.json, "domain": tt.json, "text": tt.text, "folded": tt.text} {
				for _, d := range catalogDialects(t, catalog) {
					columns, types := []string{column}, []core.TypeInfo{tt.kind}
					_, args, err := insertedRows(d, "docs", columns, types, [][]any{{tt.stored}})
					require.NoError(t, err)
					assert.Equal(t, []any{want}, args, "%s, column %s", d.Name(), column)
					_, args, err = insertedRows(d, "docs", columns, types, [][]any{{tt.stored}, {tt.stored}})
					require.NoError(t, err)
					assert.Equal(t, []any{want, want}, values(t, args[0]), "%s, column %s", d.Name(), column)
				}
			}
		})
	}
	// An array column takes the text a type writes itself as it is, and a list
	// of scalars as its elements.
	for _, d := range catalogDialects(t, catalog) {
		for _, held := range []struct {
			kind   core.TypeInfo
			stored any
		}{
			{core.TypeInfo{Type: core.FieldTypeJSON, Valuer: true}, "{1}"},
			{core.TypeInfo{Type: core.FieldTypeArray, Elem: core.FieldTypeString, Valuer: true}, `["1"]`},
		} {
			_, args, err := insertedRows(d, "docs", []string{"list"}, []core.TypeInfo{held.kind}, [][]any{{held.stored}})
			require.NoError(t, err)
			assert.Equal(t, []any{"{1}"}, args, d.Name())
		}
	}
}

// Without a catalog the driver learns a column's type from the database, so the
// bytes a document's type writes are bound as they are.
func TestInsertRows_BindsBytesAsTheyAreWithoutACatalog(t *testing.T) {
	d := writing(t, filtersql.Postgres(filtersql.PostgresConfig{}))
	written := core.TypeInfo{Type: core.FieldTypeObject, Valuer: true}
	query, args, err := insertedRows(d, "docs", []string{"doc"}, []core.TypeInfo{written}, [][]any{{[]byte(`[1]`)}, {"[2]"}})
	require.NoError(t, err)
	assert.Equal(t, "VALUES ($1), ($2)", query)
	assert.Equal(t, []any{[]byte(`[1]`), "[2]"}, args)
}

// CockroachDB reads a parameter of a domain's column, or of one that declares a
// length, as the type without either, which the column then holds it to.
func TestInsertRows_CastsAParameterCockroachDBWouldMistype(t *testing.T) {
	catalog := core.Catalog{"docs": {
		"held":  {Type: "code", Domain: true, Base: "text"},
		"short": {Type: "character varying", Base: "character varying", Length: 5},
		"tags":  {Type: "citext[]", Base: "citext[]"},
		"plain": {Type: "text", Base: "text"},
	}}
	columns := []string{"held", "short", "tags", "plain"}
	text := core.TypeInfo{Type: core.FieldTypeString}
	types := []core.TypeInfo{text, text, {Type: core.FieldTypeArray, Elem: core.FieldTypeString}, text}
	want := map[string]string{
		"postgres":    "VALUES ($1, $2, $3, $4)",
		"cockroachdb": "VALUES ($1::text, $2::character varying, $3::CITEXT[], $4)",
	}
	for _, d := range catalogDialects(t, catalog) {
		inserted, err := d.InsertRows("docs", columns, types, nil)
		require.NoError(t, err)
		assert.Equal(t, want[d.Name()], inserted.SQL(1), d.Name())
	}
}
