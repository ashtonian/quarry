//go:build unit

package filter_test

import (
	"reflect"
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// FacetBuckets is the order a backend counting in Go returns, the order
// the SQL facet query returns.
func TestFacetBuckets_OrderAsTheQueryDoes(t *testing.T) {
	got := filter.FacetBuckets(quarrytest.FacetSchema().Fields["price"], map[string]int64{"100+": 2, "0-50": 2, "50-100": 1, "unused": 0}, 0)
	want := []filter.FacetBucket{{Key: "0-50", Count: 2}, {Key: "50-100", Count: 1}, {Key: "100+", Count: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ranges = %+v, want %+v", got, want)
	}
	counts := map[string]int64{"u3": 1, "u1": 3, "u2": 1, "Z": 1, "zero": 0}
	got = filter.FacetBuckets(nil, counts, 3)
	want = []filter.FacetBucket{{Key: "u1", Count: 3}, {Key: "Z", Count: 1}, {Key: "u2", Count: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("terms = %+v, want %+v", got, want)
	}
}

// A numeric terms facet breaks count ties by value, as the keyset orders
// numbers; the limit keeps the lowest values, not the lowest texts.
func TestFacetBuckets_NumbersTieByValue(t *testing.T) {
	keys := func(field *filter.FieldSchema, counts map[string]int64, limit int) []string {
		var out []string
		for _, b := range filter.FacetBuckets(field, counts, limit) {
			out = append(out, b.Key)
		}
		return out
	}
	field := func(t, elem core.FieldType) *filter.FieldSchema {
		field := &filter.FieldSchema{ExternalName: "n", DataType: t, Elem: elem, Facetable: true}
		return field
	}
	ones := func(ks ...string) map[string]int64 {
		m := map[string]int64{}
		for _, k := range ks {
			m[k] = 1
		}
		return m
	}
	for _, tc := range []struct {
		name   string
		field  *filter.FieldSchema
		counts map[string]int64
		limit  int
		want   []string
	}{
		{"int", field(core.FieldTypeInt, ""), ones("9", "10", "100", "-1", "-10"), 4, []string{"-10", "-1", "9", "10"}},
		{"decimal beyond a double", field(core.FieldTypeDecimal, ""), ones("9007199254740993", "9007199254740992.5", "0.5", "10"), 0,
			[]string{"0.5", "10", "9007199254740992.5", "9007199254740993"}},
		{"count first", field(core.FieldTypeDecimal, ""), map[string]int64{"100": 2, "9": 1, "10": 1}, 2, []string{"100", "9"}},
		{"float, infinities and NaN", field(core.FieldTypeFloat, ""), ones("NaN", "Infinity", "1e+21", "-Infinity", "2"), 0,
			[]string{"-Infinity", "2", "1e+21", "Infinity", "NaN"}},
		{"array elements", field(core.FieldTypeArray, core.FieldTypeInt), ones("10", "9"), 1, []string{"9"}},
		{"strings by code point", field(core.FieldTypeString, ""), ones("9", "10"), 1, []string{"10"}},
	} {
		got := keys(tc.field, tc.counts, tc.limit)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: keys = %v, want %v", tc.name, got, tc.want)
		}
	}
}
