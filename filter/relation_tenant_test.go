//go:build unit

package filter_test

import (
	"testing"

	"github.com/ashtonian/quarry/core"
)

func TestParseRelationTag_TenantSlot(t *testing.T) {
	cases := []struct {
		name       string
		tag        string
		wantTenant string
		wantErr    bool
	}{
		{"3-arg", "widget_tags,widget_id,tag_id", "", false},
		{"4-arg", "widget_tags,widget_id,tag_id,id", "", false},
		{"5-arg tenant", "widget_tags,widget_id,tag_id,id,tenant_id", "tenant_id", false},
		{"5-arg opt-out", "widget_tags,widget_id,tag_id,id,-", "", false},
		{"6-arg rejected", "widget_tags,widget_id,tag_id,id,subquery,tenant_id", "", true},
		{"identifier injection", "widget_tags; DROP TABLE x,widget_id,tag_id", "", true},
		{"bad tenant identifier", "widget_tags,widget_id,tag_id,id,tenant id", "", true},
		{"empty parts", ",,", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rel, err := core.ParseRelationTag(tc.tag)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error parsing %q", tc.tag)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if rel.TenantColumn != tc.wantTenant {
				t.Errorf("TenantColumn = %q, want %q", rel.TenantColumn, tc.wantTenant)
			}
		})
	}
}
