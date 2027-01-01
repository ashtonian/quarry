//go:build unit

package patch_test

import (
	"testing"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// benchSpec is the document column of benchDevice, whose members a patch
// reaches one at a time.
type benchSpec struct {
	Model    string   `json:"model"`
	Firmware string   `json:"firmware"`
	Ports    []string `json:"ports"`
}

type benchDevice struct {
	ID      string            `json:"id"      db:"id"`
	Name    string            `json:"name"    db:"name"    quarry:"patch"`
	Status  string            `json:"status"  db:"status"  quarry:"patch" enum:"active,inactive"`
	Rank    int64             `json:"rank"    db:"rank"    quarry:"patch"`
	SeenAt  *time.Time        `json:"seen_at" db:"seen_at" quarry:"patch"`
	Labels  map[string]string `json:"labels"  db:"labels"  quarry:"patch"`
	Spec    benchSpec         `json:"spec"    db:"spec"    quarry:"patch"`
	Enabled bool              `json:"enabled" db:"enabled" quarry:"patch"`
}

const (
	benchColumnsMerge = `{"name":"pump","status":"inactive","rank":7,"seen_at":"2026-11-23T08:00:00Z"}`
	benchColumnsPatch = `[{"op":"replace","path":"/name","value":"pump"},{"op":"replace","path":"/status","value":"inactive"},` +
		`{"op":"replace","path":"/rank","value":7},{"op":"replace","path":"/seen_at","value":"2026-11-23T08:00:00Z"}]`
	benchDocumentMerge = `{"labels":{"site":"north","rack":"7"},"spec":{"firmware":"4.3.0"}}`
)

func benchSchema(b *testing.B) (*patch.PatchSchema, *core.SchemaGenerator) {
	b.Helper()
	gen := core.NewSchemaGenerator()
	schema, err := patch.GeneratePatchSchema[benchDevice](gen)
	if err != nil {
		b.Fatal(err)
	}
	return schema, gen
}

func benchParsed(b *testing.B, schema *patch.PatchSchema, body string) *patch.ParsedPatch {
	b.Helper()
	parsed, err := patch.ParseMergePatch([]byte(body), schema, nil)
	if err != nil {
		b.Fatal(err)
	}
	return parsed
}

// BenchmarkParse parses and validates a request's patch: four columns as a
// JSON Patch and as a merge patch, and a merge into two document columns.
func BenchmarkParse(b *testing.B) {
	schema, _ := benchSchema(b)
	for _, bb := range []struct {
		name  string
		parse func() (*patch.ParsedPatch, error)
	}{
		{"json patch", func() (*patch.ParsedPatch, error) {
			parsed, err := patch.NewParser(schema, nil).Parse([]byte(benchColumnsPatch))
			return parsed, err
		}},
		{"merge patch", func() (*patch.ParsedPatch, error) {
			parsed, err := patch.ParseMergePatch([]byte(benchColumnsMerge), schema, nil)
			return parsed, err
		}},
		{"merge into documents", func() (*patch.ParsedPatch, error) {
			parsed, err := patch.ParseMergePatch([]byte(benchDocumentMerge), schema, nil)
			return parsed, err
		}},
	} {
		b.Run(bb.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, err := bb.parse()
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkApply applies a parsed patch to a row in memory, which a policy on
// the row a write leaves does: to columns alone, and into documents.
func BenchmarkApply(b *testing.B) {
	schema, gen := benchSchema(b)
	applier, err := patch.NewApplier[benchDevice](gen, nil)
	if err != nil {
		b.Fatal(err)
	}
	row := benchDevice{
		ID: "dev-1", Name: "valve", Status: "active", Rank: 3,
		Labels: map[string]string{"site": "south", "rack": "2"},
		Spec:   benchSpec{Model: "m-200", Firmware: "4.2.0", Ports: []string{"a", "b"}},
	}
	for _, bb := range []struct{ name, body string }{
		{"columns", benchColumnsMerge},
		{"documents", benchDocumentMerge},
	} {
		b.Run(bb.name, func(b *testing.B) {
			parsed := benchParsed(b, schema, bb.body)
			b.ReportAllocs()
			for b.Loop() {
				_, err := applier.Apply(parsed, row)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkComposeAndRender compiles a parsed patch to an UPDATE's SET clause
// on each dialect.
func BenchmarkComposeAndRender(b *testing.B) {
	schema, _ := benchSchema(b)
	for _, dialect := range []struct {
		name string
		d    filtersql.Dialect
	}{
		{"sqlite", filtersql.SQLite()},
		{"postgres", filtersql.Postgres(filtersql.PostgresConfig{})},
	} {
		for _, bb := range []struct{ name, body string }{
			{"columns", benchColumnsMerge},
			{"documents", benchDocumentMerge},
		} {
			b.Run(dialect.name+"/"+bb.name, func(b *testing.B) {
				parsed := benchParsed(b, schema, bb.body)
				b.ReportAllocs()
				for b.Loop() {
					composed, err := patch.ComposePatch(parsed)
					if err != nil {
						b.Fatal(err)
					}
					_, err = patchsql.Render(composed, dialect.d)
					if err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
