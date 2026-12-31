//go:build unit

package violation

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/quarryerr"
)

// A NOT NULL violation names the member a body of the write gives its
// column's value by, for a column of the resource's own table alone.
func TestError_NamesTheMemberOfANotNullColumn(t *testing.T) {
	res := &backend.Resource{Table: "items"}
	members := map[string]string{"title": "name", "note": "note"}
	for _, tc := range []struct {
		name    string
		v       backend.Violation
		members map[string]string
		want    string
	}{
		{"a member's column", backend.Violation{Kind: quarryerr.ConstraintNotNull, Columns: []string{"title"}}, members, "name"},
		{"the resource's table named", backend.Violation{Kind: quarryerr.ConstraintNotNull, Table: "items", Columns: []string{"title"}}, members, "name"},
		{"another table's column of the same name", backend.Violation{Kind: quarryerr.ConstraintNotNull, Table: "item_tags", Columns: []string{"title"}}, members, ""},
		{"a column no member is stored in", backend.Violation{Kind: quarryerr.ConstraintNotNull, Columns: []string{"stamp"}}, members, ""},
		{"no column reported", backend.Violation{Kind: quarryerr.ConstraintNotNull}, members, ""},
		{"a write no body gives values to", backend.Violation{Kind: quarryerr.ConstraintNotNull, Columns: []string{"title"}}, nil, ""},
		{"another kind", backend.Violation{Kind: quarryerr.ConstraintCheck, Columns: []string{"title"}}, members, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.v.Err = assert.AnError
			got := Error(res, tc.v, Written{Index: 2, Nullable: tc.members})
			want := &quarryerr.ConstraintError{Table: "items", Kind: tc.v.Kind, Columns: tc.v.Columns, Index: 2, Err: assert.AnError}
			if tc.want != "" {
				want.Members = []string{tc.want}
			}
			assert.Equal(t, want, got)
		})
	}
}
