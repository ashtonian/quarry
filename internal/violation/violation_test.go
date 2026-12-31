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

// A unique, key or foreign key violation names its constraint's columns and
// the members whose values the body gave for them, in the columns' order, by
// the name or the columns the database reports.
func TestError_NamesTheMembersOfAConstraint(t *testing.T) {
	res := &backend.Resource{Table: "items", Key: []string{"id"}, Unique: []backend.Unique{{Name: "items_sku", Columns: []string{"tenant_id", "sku"}}}}
	constraints := backend.Constraints{Key: "items_pkey", Columns: map[string]map[string][]string{
		"items":       {"items_pkey": {"id"}, "items_sku": {"tenant_id", "sku"}, "items_slug": {"region", "slug"}, "items_shelf": {"tenant_id", "shelf_id"}},
		"item_tags":   {"item_tags_tag": {"tag_id"}},
		"order_lines": {"items_shelf": {"item_id"}},
	}}
	value := func(column, member string) Value {
		v := Value{Column: column, Stored: "v", Member: member}
		return v
	}
	owner := []Row{
		{Table: "items", Index: 0, Values: []Value{value("id", ""), value("tenant_id", ""), value("sku", ""), value("shelf_id", "shelf")}},
		{Table: "items", Index: 1, Values: []Value{value("id", "id"), value("tenant_id", ""), value("sku", "SKU"), value("slug", "slug"), value("region", "region")}},
	}
	pairs := []Row{{Table: "item_tags", Index: 0, Values: []Value{value("tag_id", "tags")}}}
	unique, reference := quarryerr.ConstraintUnique, quarryerr.ConstraintReference
	for _, tc := range []struct {
		name string
		v    backend.Violation
		rows []Row
		want quarryerr.ConstraintError
	}{
		{
			"a declared unique by its name", backend.Violation{Kind: unique, Constraint: "items_sku", Table: "items"}, owner,
			quarryerr.ConstraintError{Constraint: "items_sku", Columns: []string{"tenant_id", "sku"}, Members: []string{"SKU"}},
		},
		{
			"a declared unique by its columns", backend.Violation{Kind: unique, Columns: []string{"sku", "tenant_id"}, Table: "Items"}, owner,
			quarryerr.ConstraintError{Constraint: "items_sku", Columns: []string{"tenant_id", "sku"}, Members: []string{"SKU"}},
		},
		{
			"another table's of the same columns", backend.Violation{Kind: unique, Columns: []string{"id"}, Table: "audit"}, owner,
			quarryerr.ConstraintError{Columns: []string{"id"}},
		},
		{
			"the key", backend.Violation{Kind: unique, Constraint: "items_pkey"}, owner,
			quarryerr.ConstraintError{Key: true, Columns: []string{"id"}, Members: []string{"id"}},
		},
		{
			"a key the server gave", backend.Violation{Kind: unique, Constraint: "items_pkey"}, owner[:1],
			quarryerr.ConstraintError{Key: true, Columns: []string{"id"}},
		},
		{
			"a unique only the catalog declares", backend.Violation{Kind: unique, Constraint: "items_slug", Table: "items"}, owner,
			quarryerr.ConstraintError{Constraint: "items_slug", Columns: []string{"region", "slug"}, Members: []string{"region", "slug"}},
		},
		{
			"a foreign key", backend.Violation{Kind: reference, Constraint: "items_shelf", Table: "items"}, owner,
			quarryerr.ConstraintError{Constraint: "items_shelf", Columns: []string{"tenant_id", "shelf_id"}, Members: []string{"shelf"}},
		},
		{
			"a foreign key of a partition", backend.Violation{Kind: reference, Constraint: "items_shelf", Table: "items_2026"}, owner,
			quarryerr.ConstraintError{Constraint: "items_shelf", Columns: []string{"tenant_id", "shelf_id"}, Members: []string{"shelf"}},
		},
		{
			"another table's foreign key of the same name", backend.Violation{Kind: reference, Constraint: "items_shelf", Table: "order_lines"}, owner,
			quarryerr.ConstraintError{Constraint: "items_shelf"},
		},
		{
			"a pair table's foreign key", backend.Violation{Kind: reference, Constraint: "item_tags_tag", Table: "item_tags"}, pairs,
			quarryerr.ConstraintError{Constraint: "item_tags_tag", Columns: []string{"tag_id"}, Members: []string{"tags"}},
		},
		{
			"a foreign key a delete violates", backend.Violation{Kind: reference, Constraint: "items_shelf"}, nil,
			quarryerr.ConstraintError{Constraint: "items_shelf"},
		},
		{"a foreign key the database does not name", backend.Violation{Kind: reference}, owner, quarryerr.ConstraintError{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.v.Err = assert.AnError
			got := Error(res, tc.v, Written{Constraints: constraints, Index: -1, Rows: tc.rows})
			tc.want.Table, tc.want.Kind, tc.want.Index, tc.want.Err = "items", tc.v.Kind, -1, assert.AnError
			assert.Equal(t, &tc.want, got)
		})
	}
}
