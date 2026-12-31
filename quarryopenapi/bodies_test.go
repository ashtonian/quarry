//go:build unit

package quarryopenapi

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
)

// bodyCorpus is one of quarry's body conformance corpora: a resource's
// schema document, and bodies with the verdict the parser gives each.
type bodyCorpus struct {
	Schema client.Schema `json:"schema"`
	Cases  []struct {
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
		Valid     bool            `json:"valid"`
		ErrorCode string          `json:"errorCode"`
	} `json:"cases"`
}

// Every body of the create, replace and merge patch corpora the parser
// accepts validates against the body's schema, and every body it refuses
// for its shape fails to; beyondShape names those it refuses for what no
// JSON Schema states, each of the shape its member takes, and respelled
// those it accepts for more than the member's one spelling the schema
// states.
func TestBodySchemas_HoldTheConformanceCorpora(t *testing.T) {
	const (
		paddedText = "bytes past or under their bound whose base64 text is as long as the text of as many as it admits"
		brokenText = "base64 text across a line break, which the decoder skips"
	)
	wholeBeyond := map[string]string{
		"err_byte_maxlen_in_text_of_as_many_characters": paddedText,
		"err_byte_minlen":                                 paddedText,
		"err_document_member_decimal_max":                 "a decimal's text past its declared maximum",
		"err_document_member_decimal_scale":               "a decimal with more digits after the point than its scale",
		"err_document_member_quoted_bound_past_2_53":      "an integer's text past its declared maximum",
		"err_document_member_past_a_recurrence":           "a type below itself, a component by its Go type, which the corpus does not hold",
		"err_document_member_past_a_recurrence_in_a_list": "a type below itself, a component by its Go type, which the corpus does not hold",
		"err_document_member_unknown":                     "a member the type does not have, which the schema document does not name",
		"err_document_fixed_array_past_a_recurrence":      "a type below itself, a component by its Go type, which the corpus does not hold",
		"err_document_fixed_array_named_in_another_case":  "a member named in another case than the schema states it in",
		"err_document_member_sent_twice":                  "a member sent under two names, which a JSON Schema reads as two members",
	}
	wholeRespelled := map[string]string{
		"byte_bounds_across_a_line_break":        brokenText,
		"document_member_named_in_another_case":  "encoding/json reads a member's name in any case",
		"document_member_null_takes_the_default": "null for a member that holds none is the member left out",
		"document_fixed_array_null_is_left_out":  "null for a member that holds none is the member left out",
		"document_members_left_out_when_empty":   "an empty member its type leaves out is held to no constraint",
		"document_object_left_out_when_empty":    "an empty struct its type leaves out is held to no requirement",
	}
	tests := []struct {
		name        string
		corpus      string
		body        func(b *builder, r *resource) (*Schema, error)
		beyondShape map[string]string
		respelled   map[string]string
		// documents reports a body whose schema states the members of a
		// typed document; a merge patch states one as any JSON, which the
		// merge reaches into.
		documents bool
	}{
		{name: "create", corpus: "create_conformance.json", body: (*builder).createBody, beyondShape: wholeBeyond, respelled: wholeRespelled, documents: true},
		{name: "replace", corpus: "replace_conformance.json", body: (*builder).replaceSchema, beyondShape: wholeBeyond, respelled: wholeRespelled, documents: true},
		{
			name: "merge patch", corpus: "patch_conformance.json", body: (*builder).mergePatchSchema,
			beyondShape: map[string]string{
				"err_quoted_past_int64":                         "an integer's text past int64",
				"err_quoted_bound_past_2_53":                    "an integer's text past its declared maximum",
				"err_decimal_beyond_digits":                     "a decimal's text past 1000 digits",
				"err_decimal_max_exact":                         "a decimal's text past its declared maximum",
				"err_decimal_min":                               "a decimal's text under its declared minimum",
				"err_decimal_scale":                             "a decimal with more digits after the point than its column's scale",
				"err_decimal_precision":                         "a decimal with more digits than its column's precision",
				"err_too_many_operations":                       "more members than a patch's operations, counted through a document",
				"err_byte_maxlen_in_text_of_as_many_characters": paddedText,
				"err_byte_minlen":                               paddedText,
			},
			respelled: map[string]string{"byte_bounds_across_a_line_break": brokenText},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := os.ReadFile("../testdata/" + tt.corpus)
			require.NoError(t, err)
			var corpus bodyCorpus
			require.NoError(t, json.Unmarshal(data, &corpus))
			require.NotEmpty(t, corpus.Cases)

			b := newBuilder(Info{Title: "corpus", Version: "1"}, exchange.NewSchemaRegistry())
			r := &resource{table: corpus.Schema.Resource, name: "Conformance", doc: corpus.Schema}
			body, err := tt.body(b, r)
			require.NoError(t, err)
			b.doc.Components.Schemas["body"] = body
			schema := compileComponent(t, b.doc.Components.Schemas, "body")

			var refused int
			for _, c := range corpus.Cases {
				t.Run(c.Name, func(t *testing.T) {
					input, err := jsonschema.UnmarshalJSON(bytes.NewReader(c.Input))
					require.NoError(t, err)
					verdict := schema.Validate(input)
					_, respelled := tt.respelled[c.Name]
					if respelled {
						assert.True(t, c.Valid, "the parser accepts %s", c.Input)
						assert.Error(t, verdict, "the schema states one spelling")
						return
					}
					if c.Valid {
						assert.NoError(t, verdict, "the parser accepts %s", c.Input)
						return
					}
					_, exempt := tt.beyondShape[c.Name]
					inDocument := strings.HasPrefix(c.Name, "err_document_")
					if exempt || inDocument && !tt.documents {
						return
					}
					refused++
					assert.Error(t, verdict, "the parser refuses %s with %s", c.Input, c.ErrorCode)
				})
			}
			assert.Positive(t, refused)
			for name := range tt.beyondShape {
				found := false
				for _, c := range corpus.Cases {
					found = found || c.Name == name && !c.Valid
				}
				assert.True(t, found, "%s is no refused case of %s", name, tt.corpus)
			}
		})
	}
}

// A decimal's bounds are the tighter of its column's range and its declared
// ones, compared digit by digit.
func TestValue_StatesTheRangeOfANumericColumn(t *testing.T) {
	tests := []struct {
		name             string
		precision, scale int
		minimum, maximum string
		wantLow          string
		wantHigh         string
	}{
		{name: "digits either side of the point", precision: 5, scale: 2, wantLow: "-999.99", wantHigh: "999.99"},
		{name: "no digits after the point", precision: 3, wantLow: "-999", wantHigh: "999"},
		{name: "zeros after the point", precision: 2, scale: 4, wantLow: "-0.0099", wantHigh: "0.0099"},
		{name: "rounded before the point", precision: 2, scale: -3, wantLow: "-99000", wantHigh: "99000"},
		{name: "tighter declared bounds", precision: 5, scale: 2, minimum: "0", maximum: "10.5", wantLow: "0", wantHigh: "10.5"},
		{name: "wider declared bounds", precision: 5, scale: 2, minimum: "-1000", maximum: "1000", wantLow: "-999.99", wantHigh: "999.99"},
		{name: "a declared bound one float apart", precision: 20, maximum: "99999999999999999998", wantLow: "-99999999999999999999", wantHigh: "99999999999999999998"},
		{name: "past every float", precision: 400, maximum: "5", wantHigh: "5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := bodyValue(client.ValueSchema{
				DataType: string(core.FieldTypeDecimal), Precision: &tt.precision, Scale: &tt.scale,
				Minimum: tt.minimum, Maximum: tt.maximum,
			}).schema()
			assert.Equal(t, number(tt.wantLow), s.Minimum)
			assert.Equal(t, number(tt.wantHigh), s.Maximum)
		})
	}
}

// ruledProfile's members hold rules on the writes a create and a replace
// body make: a requirement, a constraint, a default, and rules below it in
// a list's elements.
type ruledProfile struct {
	Name  string       `json:"name" required:"create,replace" maxlen:"8"`
	Mode  string       `json:"mode,omitempty" enum:"auto,manual" default:"auto" default_on:"create"`
	Lines []ruledLine  `json:"lines"`
	Note  string       `json:"note"`
	Inner *ruledInside `json:"inner"`
}

type ruledLine struct {
	SKU string `json:"sku" required:"create,replace"`
	Qty int    `json:"qty,omitempty" max:"9"`
}

type ruledInside struct {
	Level int `json:"level,omitempty" max:"3"`
}

type ruledRow struct {
	ID      string        `json:"id"      db:"id"`
	Profile *ruledProfile `json:"profile" db:"profile" quarry:"patch"`
}

// A create and a replace body state the rules the schema document gives a
// typed document's members on their write, by the member's Go type where
// the row type is known and by the document alone where it is not: each
// member a whole write requires among its object's required, its
// constraints and its default, at any depth, through a list's items.
func TestBodySchemas_StateTheMemberRulesOfTheirWrite(t *testing.T) {
	res := quarry.MustNew[ruledRow](providertest.Compile(filtersql.SQLite()), "ruled_rows", quarry.ClientKeys())
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, res))
	doc := reg.SchemaFor("ruled_rows")
	require.NotNil(t, doc)
	for _, row := range []struct {
		name string
		t    reflect.Type
	}{{"by the Go type", reflect.TypeFor[ruledRow]()}, {"by the document alone", nil}} {
		t.Run(row.name, func(t *testing.T) {
			b := newBuilder(Info{Title: "rules", Version: "1"}, reg)
			r := &resource{table: doc.Resource, name: "Ruled", doc: *doc, row: row.t}
			create, err := b.createSchema(r)
			require.NoError(t, err)
			replace, err := b.replaceSchema(r)
			require.NoError(t, err)
			b.doc.Components.Schemas["create"] = create
			b.doc.Components.Schemas["replace"] = replace

			// By the Go type a document's rules are its component's.
			profileOf := func(body string) *Schema {
				profile := b.doc.Components.Schemas[body].Properties["profile"]
				require.NotNil(t, profile)
				component, refers := componentOf(profile)
				assert.Equal(t, row.t != nil, refers)
				if refers {
					profile = b.doc.Components.Schemas[component]
				}
				return profile
			}
			profile := profileOf("RuledCreate")
			assert.Equal(t, []string{"name"}, profile.Required)
			assert.JSONEq(t, `"auto"`, string(profile.Properties["mode"].Default), "a default on create")
			assert.Equal(t, 8, *profile.Properties["name"].MaxLength)
			replaced := profileOf("RuledReplace")
			assert.Nil(t, replaced.Properties["mode"].Default, "is no replace's")

			for _, tc := range []struct {
				body          string
				create, valid bool
			}{
				{`{"id":"a","profile":{"name":"p","lines":[{"sku":"s","qty":2}],"inner":{"level":1}}}`, true, true},
				{`{"id":"a","profile":null}`, true, true},
				{`{"id":"a","profile":{}}`, true, false},
				{`{"id":"a","profile":{"name":"abcdefghi"}}`, true, false},
				{`{"id":"a","profile":{"name":"p","mode":"busy"}}`, true, false},
				{`{"id":"a","profile":{"name":"p","lines":[{"qty":2}]}}`, true, false},
				{`{"id":"a","profile":{"name":"p","lines":[{"sku":"s","qty":10}]}}`, true, false},
				{`{"id":"a","profile":{"name":"p","inner":{"level":4}}}`, true, false},
				{`{"profile":{"name":"p"}}`, false, true},
				{`{"profile":{"mode":"auto"}}`, false, false},
			} {
				component := "create"
				if !tc.create {
					component = "replace"
				}
				schema := compileComponent(t, b.doc.Components.Schemas, component)
				input, err := jsonschema.UnmarshalJSON(strings.NewReader(tc.body))
				require.NoError(t, err)
				verdict := schema.Validate(input)
				if tc.valid {
					require.NoError(t, verdict, "%s %s", component, tc.body)
					continue
				}
				assert.Error(t, verdict, "%s %s", component, tc.body)
			}
		})
	}
}

// countedRow's lines are a list of structs that holds one or two.
type countedRow struct {
	ID    string      `json:"id"    db:"id"`
	Lines []ruledLine `json:"lines" db:"lines" quarry:"patch" minitems:"1" maxitems:"2"`
}

// A create body, a replace body and a merge patch hold a column that is a
// list of structs to its element counts, as the schema document states
// them, by the column's Go type where the row type is known and by the
// document alone where it is not.
func TestBodySchemas_CountAListOfStructs(t *testing.T) {
	res := quarry.MustNew[countedRow](providertest.Compile(filtersql.SQLite()), "counted_rows", quarry.ClientKeys())
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, res))
	doc := reg.SchemaFor("counted_rows")
	require.NotNil(t, doc)
	const one, two, three = `[{"sku":"s"}]`, `[{"sku":"s"},{"sku":"t"}]`, `[{"sku":"s"},{"sku":"t"},{"sku":"u"}]`
	for _, row := range []struct {
		name string
		t    reflect.Type
	}{{"by the Go type", reflect.TypeFor[countedRow]()}, {"by the document alone", nil}} {
		t.Run(row.name, func(t *testing.T) {
			b := newBuilder(Info{Title: "counts", Version: "1"}, reg)
			r := &resource{table: doc.Resource, name: "Counted", doc: *doc, row: row.t}
			bodies := map[string]func(*resource) (*Schema, error){"create": b.createSchema, "replace": b.replaceSchema, "merge": b.mergePatchSchema}
			for name, body := range bodies {
				schema, err := body(r)
				require.NoError(t, err)
				b.doc.Components.Schemas[name] = schema
			}
			for _, tc := range []struct {
				component, body string
				valid           bool
			}{
				{"create", `{"id":"a","lines":` + one + `}`, true},
				{"create", `{"id":"a","lines":` + two + `}`, true},
				{"create", `{"id":"a","lines":[]}`, false},
				{"create", `{"id":"a","lines":` + three + `}`, false},
				{"replace", `{"lines":` + one + `}`, true},
				{"replace", `{"lines":[]}`, false},
				{"replace", `{"lines":` + three + `}`, false},
				{"merge", `{"lines":` + two + `}`, true},
				{"merge", `{"lines":[]}`, false},
				{"merge", `{"lines":` + three + `}`, false},
				{"merge", `{"lines":null}`, false},
			} {
				schema := compileComponent(t, b.doc.Components.Schemas, tc.component)
				input, err := jsonschema.UnmarshalJSON(strings.NewReader(tc.body))
				require.NoError(t, err)
				verdict := schema.Validate(input)
				if tc.valid {
					require.NoError(t, verdict, "%s %s", tc.component, tc.body)
					continue
				}
				assert.Error(t, verdict, "%s %s", tc.component, tc.body)
			}
		})
	}
}
