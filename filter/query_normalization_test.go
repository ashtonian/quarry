//go:build unit

package filter_test

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// TestJSONDefaultOpsAndNinSymmetry verifies a bare
// quarry:"filter" JSON field is filterable with a portable op set, and every
// type that admits $in also admits $nin.
func TestJSONDefaultOpsAndNinSymmetry(t *testing.T) {
	type Doc struct {
		Meta  map[string]any `json:"meta"  quarry:"filter"`
		Name  string         `json:"name"  quarry:"filter"`
		Count int            `json:"count" quarry:"filter"`
	}
	schema, err := filter.GenerateFilterSchema[Doc](core.NewSchemaGenerator())
	if err != nil {
		t.Fatalf("GenerateFilterSchema: %v", err)
	}

	meta := schema.Fields["meta"]
	if meta == nil {
		t.Fatal("expected meta field in schema")
	}
	// A document field is filterable by default, containment included,
	// which every backend answers alike.
	for _, want := range []filter.FilterOperator{filter.OpEq, filter.OpNe, filter.OpContains, filter.OpExists, filter.OpNull} {
		if !slices.Contains(meta.AllowedOperators, want) {
			t.Errorf("JSON field missing default op %v; got %v", want, meta.AllowedOperators)
		}
	}

	// $in / $nin symmetry.
	for _, name := range []string{"name", "count"} {
		f := schema.Fields[name]
		if f == nil {
			t.Fatalf("expected %s field", name)
		}
		if slices.Contains(f.AllowedOperators, filter.OpIn) && !slices.Contains(f.AllowedOperators, filter.OpNin) {
			t.Errorf("%s allows $in but not $nin: %v", name, f.AllowedOperators)
		}
	}
}

// TestFieldNamedLikeSuffixNotSplit: the suffix grammar collided with
// real fields named *_like / *_gt etc.
func TestFieldNamedLikeSuffixNotSplit(t *testing.T) {
	schema := &filter.ResourceSchema{
		Name: "items",
		Fields: map[string]*filter.FieldSchema{
			"email_like": {
				ExternalName: "email_like", Table: "items", Column: "email_like", DataType: core.FieldTypeString,
				AllowedOperators: []filter.FilterOperator{filter.OpEq},
			},
		},
	}
	p := queryParams(t, schema)
	ast, err := p.Parse(url.Values{"email_like": {"x@y.z"}})
	if err != nil {
		t.Fatalf("exact field name split as suffix: %v", err)
	}
	if ast.Root == nil {
		t.Fatal("no condition produced")
	}
	if ast.Root.Op != filter.OpEq {
		t.Errorf("op = %s; want eq (exact field match takes precedence over _like suffix)", ast.Root.Op)
	}
}

// TestSearchSchemaPtrTimeDetection: the search generator didn't
// pointer-strip for time detection (the filter generator does) — a
// *time.Time search field reached the ColumnMapper with kind "ptr" instead
// of FieldTypeTimestamp.
func TestSearchSchemaPtrTimeDetection(t *testing.T) {
	type withTime struct {
		SeenAt time.Time `json:"seen_at" quarry:"search"`
	}
	type withPtrTime struct {
		SeenAt *time.Time `json:"seen_at" quarry:"search"`
	}
	rec := &recordingMapper{}
	gen := core.NewSchemaGenerator(core.WithColumnMapper(rec))
	_, err := filter.GenerateSearchSchema[withTime](gen)
	if err != nil {
		t.Fatal(err)
	}
	_, err = filter.GenerateSearchSchema[withPtrTime](gen)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.types) != 2 {
		t.Fatalf("mapper called %d times; want 2", len(rec.types))
	}
	if rec.types[0] != rec.types[1] {
		t.Errorf("field type diverges: time.Time=%q *time.Time=%q (ptr not stripped)", rec.types[0], rec.types[1])
	}
	if rec.types[0] != core.FieldTypeTimestamp {
		t.Errorf("time.Time mapped as %q; want %q", rec.types[0], core.FieldTypeTimestamp)
	}
}

type recordingMapper struct{ types []core.FieldType }

func (r *recordingMapper) MapColumn(table, field string, ft core.FieldType) string {
	r.types = append(r.types, ft)
	mapColumn := table + "." + field
	return mapColumn
}

// TestEnumTagValuesTrimmed: enum:"a, b" admitted " b" and rejected "b".
func TestEnumTagValuesTrimmed(t *testing.T) {
	type withEnum struct {
		Status string `json:"status" quarry:"filter" filter_ops:"eq" enum:"active, inactive"`
	}
	gen := core.NewSchemaGenerator()
	schema, err := filter.GenerateFilterSchema[withEnum](gen)
	if err != nil {
		t.Fatal(err)
	}
	p := filter.NewFilterParser(schema, nil)
	_, err = p.Parse(`{"status": "inactive"}`)
	if err != nil {
		t.Errorf("trimmed enum value rejected: %v", err)
	}
	_, err = p.Parse(`{"status": " inactive"}`)
	if err == nil {
		t.Error("space-prefixed value accepted; want rejection")
	}
}

// TestErrorIndexZeroSurvivesWire: op index 0 vanished from wire errors
// via omitempty.
func TestErrorIndexZeroSurvivesWire(t *testing.T) {
	pe := quarryerr.NewError(quarryerr.CodePatchValueInvalid, "x", quarryerr.WithIndex(0))
	b, err := json.Marshal(pe)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"index":0`) {
		t.Errorf("wire %s; want index:0 present", b)
	}

	noIdx := quarryerr.NewError(quarryerr.CodeInvalidJSON, "y")
	b2, _ := json.Marshal(noIdx)
	if strings.Contains(string(b2), `"index"`) {
		t.Errorf("wire %s; want index absent when unset", b2)
	}
}
