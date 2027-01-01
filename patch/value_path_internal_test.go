//go:build unit

package patch

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValuePath_IsTheJSONPointerOfItsMembers(t *testing.T) {
	var value *valuePath
	assert.Empty(t, value.pointer())
	assert.Equal(t, "/a~1b/~0/", value.member("a/b").member("~").member("").pointer())
	assert.Equal(t, "/a/0", pathOf("a", "0").pointer())
}

func TestValuePath_JoinContinuesAPathFromAnother(t *testing.T) {
	var value *valuePath
	holder := pathOf("a", "b")
	assert.Same(t, holder, holder.join(nil))
	assert.Same(t, holder, value.join(holder))
	joined := holder.join(pathOf("c", "d")).member("e")
	assert.Equal(t, "/a/b/c/d/e", joined.pointer())
	assert.Equal(t, []string{"x", "a", "b", "c", "d", "e"}, pathOf("x").join(joined).tokens())
}

// What the members a write is refused for cover is every path that is one of
// theirs or below it, by whole names, and nothing for a container.
func TestOfOtherMembers_DropsTheViolationsOfRefusedMembers(t *testing.T) {
	holder := pathOf("list")
	tests := []struct {
		name    string
		refused []*memberError
		want    []string
	}{
		{"nothing refused", nil, []string{"", "/list", "/list/0", "/list/0/n", "/list/01/n", "/list/0~1n"}},
		{"a member and what it holds", []*memberError{{below: pathOf("list", "0")}}, []string{"", "/list", "/list/01/n", "/list/0~1n"}},
		{"a member by another path to it", []*memberError{{below: holder.join(pathOf("0", "n"))}}, []string{"", "/list", "/list/0", "/list/01/n", "/list/0~1n"}},
		{"a member named with a slash", []*memberError{{below: pathOf("list", "0/n")}}, []string{"", "/list", "/list/0", "/list/0/n", "/list/01/n"}},
		{"a container", []*memberError{{below: pathOf("list", "0"), container: true}}, []string{"", "/list", "/list/0", "/list/0/n", "/list/01/n", "/list/0~1n"}},
		{"a member and one within it", []*memberError{{below: pathOf("list", "0", "n")}, {below: pathOf("list", "0")}}, []string{"", "/list", "/list/01/n", "/list/0~1n"}},
		{"the value itself", []*memberError{{}}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			violations := []stepFailure{
				{}, {below: holder}, {below: holder.member("0")}, {below: holder.member("0").member("n")},
				{below: pathOf("list", "01", "n")}, {below: pathOf("list", "0/n")},
			}
			var left []string
			for _, violation := range ofOtherMembers(violations, tt.refused) {
				left = append(left, violation.below.pointer())
			}
			assert.Equal(t, tt.want, left)
		})
	}
}

// Members of one list share the path to it, which the set follows once: what
// it holds and what it is asked grow with their number, whatever the path's
// length.
func TestMemberSet_FollowsASharedPathOnce(t *testing.T) {
	const elements = 20_000
	list := pathOf(strings.Split(strings.Repeat("name ", 50), " ")...)
	refused := make([]*memberError, elements)
	violations := make([]stepFailure, elements)
	for i := range elements {
		element := list.member(strconv.Itoa(i))
		refused[i] = &memberError{below: element.member("name")}
		violations[i] = stepFailure{below: element.member("n")}
	}
	set := refusedMembers(refused)
	for _, violation := range violations {
		assert.False(t, set.covers(violation.below))
	}
	assert.LessOrEqual(t, len(set.added), 2*elements+51)
	assert.LessOrEqual(t, len(set.asked), 2*elements+51)
}
