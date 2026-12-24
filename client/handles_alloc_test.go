//go:build unit && !race

// The race detector's instrumentation allocates, so the counts below hold
// only without it.

package client

import "testing"

// A handle is a pointer, and one built where it is used stays on the
// caller's stack: a condition built through it allocates what the same
// condition built by Compare does.
func TestHandles_BuiltInPlaceAreNotAllocated(t *testing.T) {
	tags := NewTextArray[item]("tags")
	// built keeps what a measured function builds, so the compiler cannot
	// drop the call.
	var built Filter
	compared := testing.AllocsPerRun(100, func() {
		built = Compare("status", OpEq, "active")
	})
	tests := []struct {
		name  string
		build func()
	}{
		{"a field", func() {
			built = Filter(NewField[item, string]("status").Eq("active"))
		}},
		{"a sortable text field", func() {
			built = Filter(NewSortableText[item]("status").Eq("active"))
		}},
		{"an array's element", func() {
			built = Filter(tags.Element().Eq("active"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			built = Filter{}
			allocs := testing.AllocsPerRun(100, tt.build)
			if allocs > compared {
				t.Errorf("building through the handle allocates %v times, and Compare %v", allocs, compared)
			}
			if built.IsZero() {
				t.Error("the handle built no condition")
			}
		})
	}
}
