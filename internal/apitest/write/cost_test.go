//go:build unit

package write_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/alloctest"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// maxBytesPerByte is what reading a write may allocate for each byte of its
// body. An element written in three bytes that breaks two rules costs about
// 1,300; what grows with the square of the body costs many times the bound at
// the default body limit.
const maxBytesPerByte = 2000

type costTree struct {
	N    int        `json:"n"`
	Kids []costTree `json:"kids,omitempty"`
}

type costStep struct {
	Name string `json:"name" required:"create,replace,patch"`
	N    int    `json:"n"    min:"1"`
}

type costDoc struct {
	ID    string                `json:"id"    db:"id"    quarry:"filter"`
	Meta  map[string]any        `json:"meta"  db:"meta"  quarry:"patch"`
	Tree  *costTree             `json:"tree"  db:"tree"  quarry:"patch"`
	Steps []costStep            `json:"steps" db:"steps" quarry:"patch"`
	Runs  map[string][]costStep `json:"runs"  db:"runs"  quarry:"patch"`
	Marks map[string][]int      `json:"marks" db:"marks" quarry:"patch"`
}

// costWays parse value, written at field, in each form of a write.
var costWays = []struct { //nolint:gochecknoglobals // read-only
	name  string
	parse func(t *quarry.Table, field, value string, opts ...quarry.PatchOption) error
}{
	{"create", func(t *quarry.Table, field, value string, opts ...quarry.PatchOption) error {
		_, err := t.ParseCreate([]byte(`{"id":"a","`+field+`":`+value+`}`), opts...)
		return err
	}},
	{"batch", func(t *quarry.Table, field, value string, opts ...quarry.PatchOption) error {
		_, err := t.ParseCreateBatch([]byte(`[{"id":"a","`+field+`":`+value+`}]`), opts...)
		return err
	}},
	{"replace", func(t *quarry.Table, field, value string, opts ...quarry.PatchOption) error {
		_, err := t.ParseReplace([]byte(`{"`+field+`":`+value+`}`), opts...)
		return err
	}},
	{"merge patch", func(t *quarry.Table, field, value string, opts ...quarry.PatchOption) error {
		_, err := t.ParseMergePatch([]byte(`{"`+field+`":`+value+`}`), opts...)
		return err
	}},
	{"JSON Patch", func(t *quarry.Table, field, value string, opts ...quarry.PatchOption) error {
		_, err := t.ParsePatch([]byte(`[{"op":"replace","path":"/`+field+`","value":`+value+`}]`), opts...)
		return err
	}},
}

// listOf is a JSON array of n elements.
func listOf(element string, n int) string {
	list := "[" + strings.TrimSuffix(strings.Repeat(element+",", n), ",") + "]"
	return list
}

// nestedIn is inner within levels of open and close.
func nestedIn(levels int, open, inner, closing string) string {
	nested := strings.Repeat(open, levels) + inner + strings.Repeat(closing, levels)
	return nested
}

// Reading a write allocates in proportion to its body, whatever the body
// nests, names or breaks, and the answer stays near its length.
func TestWrites_CostGrowsWithTheBody(t *testing.T) {
	table := quarry.MustNew[costDoc](fixture.OnPostgres, "docs").Table()
	name := strings.Repeat("k", 30_000)
	under := func(value string) string {
		object := `{"` + name + `":` + value + `}`
		return object
	}
	tooDeep := quarryerr.CodeDepthExceeded
	invalid := quarryerr.CodePatchValueInvalid
	tests := []struct {
		name, field, value string
		code               quarryerr.Code
	}{
		{"arrays nested past the bound", "meta", `{"a":` + nestedIn(9_900, "[", `"\u0000"`, "]") + `}`, tooDeep},
		{"a long name below them", "meta", `{"a":` + nestedIn(9_900, "[", under(`"\u0000"`), "]") + `}`, tooDeep},
		{"a type's own documents nested past the bound", "tree", nestedIn(4_900, `{"kids":[`, `{"n":1}`, `]}`), tooDeep},
		{"the same with a misfit at the bottom", "tree", nestedIn(4_900, `{"kids":[`, `{"n":"x"}`, `]}`), tooDeep},
		{"text refused below long names", "meta", `{"a":[` + nestedIn(30, `{"`+name[:1_000]+`":[`, `"\u0000"`, `]}`) + `]}`, invalid},
		{"elements that break two rules", "steps", listOf(`{}`, 21_000), invalid},
		{"elements under a long name that fit no type", "marks", under(listOf(`""`, 10_000)), invalid},
		{"elements under a long name that break a bound", "runs", under(listOf(`{"name":"a"}`, 2_600)), invalid},
		{"elements under a long name that lack a member", "runs", under(listOf(`{"n":1}`, 4_000)), invalid},
		{"elements under a long name that break two rules", "runs", under(listOf(`{}`, 11_000)), invalid},
		{"elements under a long name that are valid", "runs", under(listOf(`{"name":"a","n":1}`, 1_800)), ""},
	}
	for _, tt := range tests {
		for _, way := range costWays {
			t.Run(tt.name+"/"+way.name, func(t *testing.T) {
				var err error
				allocated := alloctest.Bytes(func() { err = way.parse(table, tt.field, tt.value) })
				assert.Less(t, allocated, uint64(maxBytesPerByte*len(tt.value)))
				if tt.code == "" {
					require.NoError(t, err)
					return
				}
				refusal, refused := errors.AsType[*quarryerr.Error](err)
				require.True(t, refused)
				assert.Equal(t, tt.code.String(), refusal.Code)
				// Each of at most ten refusals names its member twice.
				assert.Less(t, len(err.Error()), 25*len(name))
			})
		}
	}
}

// Judging a value by a policy costs its length too, a body the policy takes
// included: a constraint on another field, one that reaches every member,
// and one that names a member each object may lack.
func TestWrites_CostUnderAPolicyGrowsWithTheBody(t *testing.T) {
	table := quarry.MustNew[costDoc](fixture.OnPostgres, "docs").Table()
	long := `{"` + strings.Repeat("k", 30_000) + `":`
	denied := patch.ValueConstraint{DeniedValues: []any{"no"}}
	policies := []struct {
		name   string
		policy patch.PolicyOption
	}{
		{"another field", patch.ConstrainValues("/id", denied)},
		{"every member", patch.ConstrainValues("/meta/*/**", denied)},
		{"a member each object may lack", patch.ConstrainValues("/meta/**/owner/id", denied)},
		{"a forbidden member", patch.ForbidPaths("/marks/*/secret")},
	}
	values := []struct{ name, value string }{
		{"a list under a long name", long + listOf("1", 15_000) + "}"},
		{"objects under a long name", long + listOf(`{"a":1}`, 3_500) + "}"},
		{"a list under nested names", `{"a":[` + nestedIn(4, `{"`+strings.Repeat("k", 7_500)+`":`, listOf("1", 15_000), "}") + `]}`},
	}
	for _, tt := range policies {
		policy, err := patch.NewPatchPolicyConstraints(tt.policy)
		require.NoError(t, err)
		for _, v := range values {
			for _, way := range costWays {
				t.Run(tt.name+"/"+v.name+"/"+way.name, func(t *testing.T) {
					var err error
					allocated := alloctest.Bytes(func() {
						err = way.parse(table, "meta", v.value, quarry.WithPatchConstraints(policy))
					})
					require.NoError(t, err)
					assert.Less(t, allocated, uint64(maxBytesPerByte*len(v.value)))
				})
			}
		}
	}
}
