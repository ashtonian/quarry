//go:build unit

package filtersql_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
)

// compileRaw compiles a raw fragment for dialect after three parameters of
// the statement's own.
func compileRaw(dialect filtersql.Dialect, rawSQL string, args ...any) (*filter.SQLResult, error) {
	b := filtersql.NewSQLBuilder(nil, dialect, filtersql.WithStartParam(3))
	res, err := b.Build(&filter.FilterAST{Root: &filter.FilterNode{
		Op:      filter.OpRawSQL,
		RawSQL:  rawSQL,
		RawArgs: args,
	}})
	return res, err
}

func buildRaw(t *testing.T, rawSQL string, args ...any) *filter.SQLResult {
	t.Helper()
	b := filtersql.NewSQLBuilder(nil, filtersql.Postgres(filtersql.PostgresConfig{}))
	res, err := b.Build(&filter.FilterAST{Root: &filter.FilterNode{
		Op:      filter.OpRawSQL,
		RawSQL:  rawSQL,
		RawArgs: args,
	}})
	if err != nil {
		t.Fatalf("Build(%q): %v", rawSQL, err)
	}
	return res
}

func argsEqual(a, b []any) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !reflect.DeepEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func TestBuildRawSQL_Renumber(t *testing.T) {
	tests := []struct {
		name      string
		rawSQL    string
		args      []any
		wantWhere string
		wantArgs  []any
	}{
		{"ordered", "$1 AND $2", []any{"a", "b"}, "($1 AND $2)", []any{"a", "b"}},
		// $10 survives the renumber: "$1" is not a match inside "$10".
		{
			"multi-digit list",
			"x IN ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)",
			[]any{1, 2, 3, 4, 5, 6, 7, 8, 9, 10},
			"(x IN ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10))",
			[]any{1, 2, 3, 4, 5, 6, 7, 8, 9, 10},
		},
		// A lone "$11" maps to RawArgs[10], not "$1" followed by "1".
		{
			"single multi-digit",
			"v = $11",
			[]any{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, "eleven"},
			"(v = $1)",
			[]any{"eleven"},
		},
		// Renumber follows left-to-right appearance order.
		{"out of order", "$2 = $1", []any{"first", "second"}, "($1 = $2)", []any{"second", "first"}},
		// Each occurrence of a repeated placeholder gets its own slot + arg, so
		// the result is correct for positional (?) dialects too.
		{"repeated", "$1 OR $1", []any{"x", "y"}, "($1 OR $2)", []any{"x", "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := buildRaw(t, tt.rawSQL, tt.args...)
			if res.Where != tt.wantWhere {
				t.Errorf("Where = %q, want %q", res.Where, tt.wantWhere)
			}
			if !argsEqual(res.Args, tt.wantArgs) {
				t.Errorf("Args = %#v, want %#v", res.Args, tt.wantArgs)
			}
		})
	}
}

func TestBuildRawSQL_PlaceholderOutOfRange(t *testing.T) {
	b := filtersql.NewSQLBuilder(nil, filtersql.Postgres(filtersql.PostgresConfig{}))
	_, err := b.Build(&filter.FilterAST{Root: &filter.FilterNode{
		Op:      filter.OpRawSQL,
		RawSQL:  "x = $5",
		RawArgs: []any{"only-one"},
	}})
	if err == nil {
		t.Fatal("expected an error for out-of-range placeholder $5 with 1 arg, got nil")
	}
}

// A raw node without SQL is a build error, not a predicate that admits
// every row.
func TestBuildRawSQL_EmptyIsRefused(t *testing.T) {
	for _, raw := range []string{"", "  "} {
		b := filtersql.NewSQLBuilder(nil, filtersql.Postgres(filtersql.PostgresConfig{}))
		_, err := b.Build(&filter.FilterAST{Root: &filter.FilterNode{Op: filter.OpAnd, Children: []*filter.FilterNode{
			{Op: filter.OpRawSQL, RawSQL: raw},
			{Op: filter.OpRawSQL, RawSQL: "x = $1", RawArgs: []any{1}},
		}}})
		if err == nil {
			t.Fatalf("Build(%q): expected an error, got nil", raw)
		}
	}
}

// A `$N` in a literal, a quoted name, a comment or a bare name is text: the
// fragment keeps it, and it takes no argument.
func TestBuildRawSQL_QuotedDollarIsText(t *testing.T) {
	tests := []struct {
		name     string
		rawSQL   string
		postgres string
		sqlite   string
		args     []any
	}{
		{"a literal out of range", "label <> '$5 off' AND owner = $1", "(label <> '$5 off' AND owner = $4)", "(label <> '$5 off' AND owner = ?4)", []any{"a"}},
		{"a literal in range", "name = '$1 off' AND id <> $1", "(name = '$1 off' AND id <> $4)", "(name = '$1 off' AND id <> ?4)", []any{"a"}},
		{"a doubled quote", "name = 'it''s $1' AND id = $1", "(name = 'it''s $1' AND id = $4)", "(name = 'it''s $1' AND id = ?4)", []any{"a"}},
		{"an empty literal", "name <> '' AND id = $1", "(name <> '' AND id = $4)", "(name <> '' AND id = ?4)", []any{"a"}},
		{"a quoted name", `"col$1" = $1`, `("col$1" = $4)`, `("col$1" = ?4)`, []any{"a"}},
		{"a doubled double quote", `"c""$1" = $1`, `("c""$1" = $4)`, `("c""$1" = ?4)`, []any{"a"}},
		{"a backquoted name", "`col $1` = $1", "(`col $1` = $4)", "(`col $1` = ?4)", []any{"a"}},
		{"a bare name", "col$1 = $1", "(col$1 = $4)", "(col$1 = ?4)", []any{"a"}},
		{"an escaped quote", `name = E'it\'s $1' AND id = $1`, `(name = E'it\'s $1' AND id = $4)`, `(name = E'it\'s $1' AND id = ?4)`, []any{"a"}},
		{"a trailing backslash", `name = 'a\' AND id = $1 AND b = 'c'`, `(name = 'a\' AND id = $4 AND b = 'c')`, `(name = 'a\' AND id = ?4 AND b = 'c')`, []any{"a"}},
		{"a dollar-quoted string", "name = $$it's $1$$ AND id = $1", "(name = $$it's $1$$ AND id = $4)", "(name = $$it's $1$$ AND id = ?4)", []any{"a"}},
		{"a tagged dollar-quoted string", "name = $q$a $$ $1$q$ AND id = $1", "(name = $q$a $$ $1$q$ AND id = $4)", "(name = $q$a $$ $1$q$ AND id = ?4)", []any{"a"}},
		{"a line comment", "id = $1 -- not $2, it's $3\nAND b = $2", "(id = $4 -- not $2, it's $3\nAND b = $5)", "(id = ?4 -- not $2, it's $3\nAND b = ?5)", []any{"a", "b"}},
		{"a block comment", "id = $1 /* it's $2 */ AND b = $2", "(id = $4 /* it's $2 */ AND b = $5)", "(id = ?4 /* it's $2 */ AND b = ?5)", []any{"a", "b"}},
		{"a subscript", "tags[$1] = $2", "(tags[$4] = $5)", "(tags[?4] = ?5)", []any{1, "b"}},
		{"repeated and out of order", "b = $2 AND c = '$1' AND a = $1 AND d = $2", "(b = $4 AND c = '$1' AND a = $5 AND d = $6)", "(b = ?4 AND c = '$1' AND a = ?5 AND d = ?6)", []any{"b", "a", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			given := []any{"a", "b"}
			if tt.args[0] == 1 {
				given[0] = 1
			}
			for _, on := range []struct {
				dialect filtersql.Dialect
				want    string
			}{
				{filtersql.Postgres(filtersql.PostgresConfig{}), tt.postgres},
				{filtersql.SQLite(), tt.sqlite},
			} {
				res, err := compileRaw(on.dialect, tt.rawSQL, given...)
				require.NoError(t, err)
				assert.Equal(t, on.want, res.Where)
				assert.Equal(t, tt.args, res.Args)
			}
		})
	}
}

// A fragment that leaves a quote or a comment open would read the rest of the
// statement as part of it, and one the databases read differently would be
// two policies.
func TestBuildRawSQL_RefusesWhatItCannotRead(t *testing.T) {
	tests := []struct{ name, rawSQL, want string }{
		{"a literal", "a = 'b", "raw SQL leaves the string literal at byte 4 open"},
		{"a literal a doubled quote does not end", "a = 'b''", "raw SQL leaves the string literal at byte 4 open"},
		{"an escaped literal", `a = E'b\'`, "raw SQL leaves the string literal at byte 5 open"},
		{"a quoted name", `"a = $1`, "raw SQL leaves the quoted name at byte 0 open"},
		{"a dollar-quoted string", "a = $q$b$$", "raw SQL leaves the dollar-quoted string at byte 4 open"},
		{"a line comment", "a = $1 -- b", "raw SQL leaves the comment at byte 7 open"},
		{"a block comment", "a = $1 /* b", "raw SQL leaves the comment at byte 7 open"},
		{"a nested comment", "a = $1 /* b /* c */ */", "raw SQL has a comment within the comment at byte 7, which not every database reads as one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := compileRaw(filtersql.Postgres(filtersql.PostgresConfig{}), tt.rawSQL, "x")
			require.ErrorContains(t, err, tt.want)
		})
	}
}
