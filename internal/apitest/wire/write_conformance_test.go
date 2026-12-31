//go:build unit

package wire_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/quarryerr"
)

// Go⇔TS create and replace conformance corpora. The Go parsers are
// authoritative: each body below is parsed against confWrite's resource, a
// create by ParseCreateRequest and a replace by ParseReplace, and its
// verdict recorded in testdata/create_conformance.json and
// replace_conformance.json, with the schema document whose create and
// replace members a client validates a body against. quarry/client's
// conformance tests classify every case, and the TypeScript SDK's
// src/patch/body.conformance.test.ts validates each.
//
// Regenerate after an intentional change:
//
//	go test -tags=unit -run 'TestEmitWriteConformance' -update ./

const (
	createConformancePath  = "../../../testdata/create_conformance.json"
	replaceConformancePath = "../../../testdata/replace_conformance.json"
)

// confWrite is the resource the write corpora create and replace rows of:
// a key the client gives, a required member, an enum with a default,
// bounds, a member that holds no NULL and has no default, a nullable
// member, a nullable member a patch may set but never clear, a
// create-only and a server-only member, a read-only column, a writable
// relation, a member the service fills, which no column stores, an
// append-only array, which no body writes, a nullable list of structs with
// element counts, typed documents whose members have rules of their own, a
// nullable fixed-size array, and bounded bytes.
type confWrite struct {
	ID     string      `json:"id"     db:"id"`
	Name   string      `json:"name"   db:"name"   quarry:"patch" required:"create,replace" maxlen:"8"`
	Status string      `json:"status" db:"status" quarry:"patch" enum:"open,closed"`
	Rank   int32       `json:"rank"   db:"rank"   quarry:"patch" min:"0" max:"9"`
	Note   *string     `json:"note"   db:"note"   quarry:"patch"`
	Pin    *string     `json:"pin"    db:"pin"    quarry:"patch" patch_ops:"replace"`
	Kind   *string     `json:"kind"   db:"kind"   quarry:"create"`
	Secret *string     `json:"secret" db:"secret" quarry:"server"`
	Seen   int64       `json:"seen"   db:"seen"`
	Tags   []string    `json:"tags"   db:"-"      quarry:"patch" relation:"conf_write_tags,write_id,tag_id"`
	Score  float64     `json:"score"  db:"-"`
	Log    []string    `json:"log"    db:"log"    quarry:"patch" patch_ops:"array_append"`
	Stops  *[]confLine `json:"stops" db:"stops" quarry:"patch" minitems:"1" maxitems:"2"`

	Profile *confProfile           `json:"profile" db:"profile" quarry:"patch"`
	Sites   []confAddress          `json:"sites"   db:"sites"   quarry:"patch" maxitems:"2"`
	Depots  map[string]confAddress `json:"depots"  db:"depots"  quarry:"patch"`
	Yards   []*confAddress         `json:"yards"   db:"yards"   quarry:"patch"`
	Corner  *[2]int32              `json:"corner"  db:"corner"  quarry:"patch"`
	Seal    []byte                 `json:"seal"    db:"seal"    quarry:"patch" minlen:"2" maxlen:"4"`
}

// confWriteMaxRows is the most rows a create batch of confWrite holds.
const confWriteMaxRows = 3

// writeCase is one body of a write corpus and the server's verdict on it:
// the first error's code, the index of the batch row it refuses, and the
// path each error names, in the parser's order.
type writeCase struct {
	Name       string          `json:"name"`
	Input      json.RawMessage `json:"input"`
	Valid      bool            `json:"valid"`
	ErrorCode  string          `json:"errorCode,omitempty"`
	ErrorIndex *int            `json:"errorIndex,omitempty"`
	ErrorPaths []string        `json:"errorPaths,omitempty"`
	// ClientJudges is false for a refusal the schema document does not state,
	// which a client leaves to the server.
	ClientJudges *bool `json:"clientJudges,omitempty"`
}

type writeCorpus struct {
	Schema *client.Schema `json:"schema"`
	Cases  []writeCase    `json:"cases"`
}

// writeInput is a case's name and body, and whether the schema document
// leaves its refusal unstated (writeCase.ClientJudges).
type writeInput struct {
	name, body string
	unstated   bool
}

// memberInputs are bodies of the members row, each with a typed document
// whose members a whole write holds to their rules on it: a create and a
// replace write one alike.
func memberInputs(row string) []writeInput {
	document := func(name, members string) writeInput {
		input := writeInput{name: name, body: `{` + row + `,` + members + `}`}
		return input
	}
	unstated := func(name, members string) writeInput {
		input := document(name, members)
		input.unstated = true
		return input
	}
	const home = `"home":{"city":"Oslo","zip":"01"}`
	inputs := []writeInput{
		document("document_with_every_member", `"profile":{"name":"a","mode":"manual","home":{"city":"Oslo","zip":"01","floor":3},"work":{"city":"Rome","zip":"02","floor":0},"stops":[{"city":"a","zip":"03","floor":1}],"by_key":{"k":{"city":"b","zip":"04","floor":2}},"tags":["a","b"],"fee":"1.50","serial":"7","note":"n","next":null}`),
		document("document_members_left_out", `"profile":{"name":"a",`+home+`}`),
		document("document_member_named_in_another_case", `"profile":{"Name":"a","HOME":{"City":"Oslo","zip":"01"}}`),
		document("document_member_null_takes_the_default", `"profile":{"name":"a","mode":null,`+home+`}`),
		document("document_null", `"profile":null`),
		document("err_document_member_required_left_out", `"profile":{`+home+`}`),
		document("err_document_member_required_null", `"profile":{"name":null,`+home+`}`),
		document("err_document_object_left_out", `"profile":{"name":"a"}`),
		document("err_document_object_null", `"profile":{"name":"a","home":null}`),
		document("err_document_member_breaks_left_out", `"profile":{"name":"a","home":{"city":"Oslo"}}`),
		document("err_document_member_enum", `"profile":{"name":"a","mode":"off",`+home+`}`),
		document("err_document_member_maxlen_nested", `"profile":{"name":"a","home":{"city":"Longyearbyen","zip":"01"}}`),
		document("err_document_member_int_max", `"profile":{"name":"a","home":{"city":"Oslo","zip":"01","floor":100}}`),
		document("err_document_member_int_min", `"profile":{"name":"a","home":{"city":"Oslo","zip":"01","floor":-1}}`),
		document("err_document_members_several", `"profile":{"mode":"off","home":{"zip":"01","floor":100}}`),
		document("err_document_pointer_member", `"profile":{"name":"a",`+home+`,"work":{"zip":"1"}}`),
		document("document_member_items_bounds", `"profile":{"name":"a",`+home+`,"stops":[{"city":"a","zip":"01"},{"city":"b","zip":"02"}]}`),
		document("err_document_member_items_max", `"profile":{"name":"a",`+home+`,"stops":[{"city":"a","zip":"01"},{"city":"b","zip":"02"},{"city":"c","zip":"03"}]}`),
		document("err_document_member_array_enum", `"profile":{"name":"a",`+home+`,"tags":["a","c"]}`),
		document("err_document_member_decimal_max", `"profile":{"name":"a",`+home+`,"fee":"1000"}`),
		document("err_document_member_decimal_scale", `"profile":{"name":"a",`+home+`,"fee":1.005}`),
		document("document_member_quoted_bound_past_2_53", `"profile":{"name":"a",`+home+`,"serial":"9007199254740993"}`),
		document("err_document_member_quoted_bound_past_2_53", `"profile":{"name":"a",`+home+`,"serial":"9007199254740994"}`),
		document("err_document_list_member_left_out", `"profile":{"name":"a",`+home+`,"stops":[{"city":"a","zip":"01"},{"zip":"02"}]}`),
		document("err_document_list_member_null", `"profile":{"name":"a",`+home+`,"stops":[null]}`),
		document("err_document_map_value", `"profile":{"name":"a",`+home+`,"by_key":{"a/b":{"city":"abcdefghi","zip":"01"}}}`),
		document("err_document_map_value_null", `"profile":{"name":"a",`+home+`,"by_key":{"k":null}}`),
		document("document_past_a_recurrence", `"profile":{"name":"a",`+home+`,"next":{"name":"b",`+home+`,"next":{"name":"c",`+home+`}}}`),
		document("err_document_member_past_a_recurrence", `"profile":{"name":"a",`+home+`,"next":{"name":"b",`+home+`,"next":{"mode":"off",`+home+`}}}`),
		document("document_past_a_recurrence_in_a_list", `"profile":{"name":"a",`+home+`,"team":[{"name":"b",`+home+`,"team":[{"name":"c",`+home+`}]}]}`),
		document("err_document_member_past_a_recurrence_in_a_list", `"profile":{"name":"a",`+home+`,"team":[{"name":"b",`+home+`,"team":[{"name":"c",`+home+`},{"mode":"off",`+home+`}]}]}`),
		document("document_members_left_out_when_empty", `"profile":{"name":"a",`+home+`,"tags":[],"contacts":[{"email":"b","kind":""}],"extra":{"code":""}}`),
		document("document_object_left_out_when_empty", `"profile":{"name":"a",`+home+`,"extra":{}}`),
		document("err_document_object_left_out_when_empty", `"profile":{"name":"a",`+home+`,"extra":{"code":"x"}}`),
		document("err_document_member_empty_with_a_default", `"profile":{"name":"a","mode":"",`+home+`}`),
		document("document_member_required_takes_null", `"profile":{"name":"a",`+home+`,"contacts":[{"email":null}]}`),
		document("err_document_member_required_nullable_left_out", `"profile":{"name":"a",`+home+`,"contacts":[{"kind":"ab"}]}`),
		unstated("err_document_list_member_element_null_scalar", `"profile":{"name":"a",`+home+`,"tags":[null]}`),
		unstated("err_document_list_element_null", `"sites":[null]`),
		document("err_document_list_count_and_element", `"sites":[{"city":"a","zip":"01"},{"city":"b","zip":"02"},{"zip":"03"}]`),
		unstated("err_document_member_type", `"profile":{"name":"a","mode":3,`+home+`}`),
		unstated("err_document_member_unknown", `"profile":{"name":"a","colour":"red",`+home+`}`),
		document("document_fixed_array", `"profile":{"name":"a",`+home+`,"span":[1,2],"legs":[[3,4]]}`),
		document("document_fixed_array_null_is_left_out", `"profile":{"name":"a",`+home+`,"span":null}`),
		document("err_document_fixed_array_short", `"profile":{"name":"a",`+home+`,"span":[1]}`),
		document("err_document_fixed_array_long", `"profile":{"name":"a",`+home+`,"span":[1,2,3]}`),
		document("err_document_fixed_array_in_a_list", `"profile":{"name":"a",`+home+`,"legs":[[1,2],[3]]}`),
		document("err_document_fixed_arrays_after_a_member_left_out", `"profile":{`+home+`,"span":[1],"legs":[[1,2,3]]}`),
		document("err_document_fixed_array_before_a_constraint", `"profile":{"name":"a","mode":"off",`+home+`,"span":[]}`),
		document("err_document_fixed_array_past_a_recurrence", `"profile":{"name":"a",`+home+`,"team":[{"name":"b",`+home+`,"span":[1]}]}`),
		document("err_document_fixed_array_named_in_another_case", `"profile":{"name":"a",`+home+`,"Span":[1]}`),
		document("document_fixed_array_of_objects", `"profile":{"name":"a",`+home+`,"ends":[{"email":"a"},{"email":null,"kind":"ab"}]}`),
		document("err_document_fixed_array_of_objects_member_left_out", `"profile":{"name":"a",`+home+`,"ends":[{"email":"a"},{"kind":"ab"}]}`),
		document("err_document_fixed_array_of_objects_long", `"profile":{"name":"a",`+home+`,"ends":[{"email":"a"},{"email":"b"},{"kind":"c"}]}`),
		document("err_document_fixed_array_of_objects_short", `"profile":{"name":"a",`+home+`,"ends":[{"kind":"c"}]}`),
		document("err_document_fixed_array_of_objects_members_left_out", `"profile":{"name":"a",`+home+`,"ends":[{},{}]}`),
		document("document_fixed_array_held_by_value", `"profile":{"name":"a",`+home+`,"relay":{"ends":[{"email":"a"},{"email":"b"}],"hops":[[{"email":"c"},{"email":null}]]}}`),
		document("err_document_fixed_array_held_by_value_left_out", `"profile":{"name":"a",`+home+`,"relay":{}}`),
		document("err_document_fixed_array_held_by_value_null", `"profile":{"name":"a",`+home+`,"relay":{"ends":null}}`),
		document("err_document_fixed_array_in_a_list_null", `"profile":{"name":"a",`+home+`,"relay":{"ends":[{"email":"a"},{"email":"b"}],"hops":[null]}}`),
		document("err_document_fixed_arrays_named_in_another_case", `"profile":{"name":"a",`+home+`,"SPAN":[1],"legs":[[1]]}`),
		document("err_document_members_left_out_named_in_another_case", `"profile":{"name":"a","Work":{},"home":{}}`),
		document("err_document_member_sent_twice", `"profile":{"name":"a","Name":"b",`+home+`}`),
		document("err_document_member_sent_twice_after_a_member_left_out", `"profile":{`+home+`,"mode":"auto","Mode":"manual"}`),
		document("err_document_member_sent_twice_before_a_constraint", `"profile":{"name":"abcdefghi",`+home+`,"mode":"auto","Mode":"manual"}`),
		document("err_document_member_sent_twice_beside_a_fixed_array", `"profile":{"name":"a",`+home+`,"span":[1],"mode":"auto","Mode":"manual"}`),
		document("fixed_array_null", `"corner":null`),
		document("fixed_array", `"corner":[1,2]`),
		document("err_fixed_array_short", `"corner":[1]`),
		document("err_fixed_array_long", `"corner":[1,2,3]`),
		document("document_list", `"sites":[{"city":"a","zip":"01"}]`),
		document("err_document_list_elements", `"sites":[{"zip":"01"},{"city":"abcdefghi","zip":"1"}]`),
		document("document_list_element_null_held", `"yards":[null,{"city":"a","zip":"01"}]`),
		document("err_document_list_element_beside_a_null", `"yards":[null,{"city":"abcdefghi","zip":"01"},{"zip":"01"}]`),
		document("document_map", `"depots":{"a":{"city":"a","zip":"01"}}`),
		document("err_document_map_members", `"depots":{"a":{"city":"a"},"b":{"zip":"01","floor":100}}`),
		document("document_member_byte_bounds", `"profile":{"name":"a",`+home+`,"stamp":"YWJjZA=="}`),
		document("err_document_member_byte_maxlen", `"profile":{"name":"a",`+home+`,"stamp":"YWJjZGVmZw=="}`),
		document("err_document_member_byte_empty", `"profile":{"name":"a",`+home+`,"stamp":""}`),
		document("byte_bounds", `"seal":"YWJjZA=="`),
		document("byte_bounds_across_a_line_break", `"seal":"YWJj\nZA=="`),
		document("byte_null", `"seal":null`),
		document("err_byte_maxlen", `"seal":"YWJjZGVmZw=="`),
		document("err_byte_maxlen_in_text_of_as_many_characters", `"seal":"YWJjZGU="`),
		document("err_byte_minlen", `"seal":"YQ=="`),
		document("err_byte_empty", `"seal":""`),
	}
	return inputs
}

func createInputs() []writeInput {
	inputs := []writeInput{
		{name: "required_members", body: `{"id":"w1","name":"a","rank":1}`},
		{name: "every_member_written", body: `{"id":"w1","name":"a","status":"closed","rank":9,"note":"n","kind":"k","tags":["t1","t2"]}`},
		{name: "null_clears_nullable", body: `{"id":"w1","name":"a","rank":1,"note":null}`},
		{name: "null_of_a_member_that_takes_no_clear", body: `{"id":"w1","name":"a","pin":null}`},
		{name: "left_out_takes_the_default", body: `{"id":"w1","name":"a"}`},
		{name: "empty_relation", body: `{"id":"w1","name":"a","tags":[]}`},
		{name: "err_required_left_out", body: `{"id":"w1","rank":1}`},
		{name: "err_key_left_out", body: `{"name":"a","rank":1}`},
		{name: "err_required_null", body: `{"id":"w1","name":null}`},
		{name: "err_server_member", body: `{"id":"w1","name":"a","secret":"s"}`},
		{name: "err_read_only_member", body: `{"id":"w1","name":"a","seen":1}`},
		{name: "err_unstored_member", body: `{"id":"w1","name":"a","score":1}`},
		{name: "err_unknown_member", body: `{"id":"w1","name":"a","colour":"red"}`},
		{name: "err_append_only_member", body: `{"id":"w1","name":"a","log":["e"]}`},
		{name: "err_enum", body: `{"id":"w1","name":"a","status":"busy"}`},
		{name: "err_int_max", body: `{"id":"w1","name":"a","rank":10}`},
		{name: "err_int_type", body: `{"id":"w1","name":"a","rank":"1"}`},
		{name: "err_maxlen", body: `{"id":"w1","name":"abcdefghi"}`},
		{name: "err_relation_not_a_list", body: `{"id":"w1","name":"a","tags":"t1"}`},
		{name: "err_not_an_object", body: `"w1"`},
		{name: "batch", body: `[{"id":"w1","name":"a"},{"id":"w2","name":"b","tags":["t1"]}]`},
		{name: "batch_at_the_maximum", body: `[{"id":"w1","name":"a"},{"id":"w2","name":"b"},{"id":"w3","name":"c"}]`},
		{name: "err_batch_past_the_maximum", body: `[{"id":"w1","name":"a"},{"id":"w2","name":"b"},{"id":"w3","name":"c"},{"id":"w4","name":"d"}]`},
		{name: "err_batch_row_refused", body: `[{"id":"w1","name":"a"},{"id":"w2"}]`},
		{name: "err_batch_element_not_an_object", body: `[{"id":"w1","name":"a"},"w2"]`},
		{name: "list_of_structs_items_bounds", body: `{"id":"w1","name":"a","stops":[{"sku":"a","qty":1},{"sku":"b","qty":2}]}`},
		{name: "err_list_of_structs_items_min", body: `{"id":"w1","name":"a","stops":[]}`},
		{name: "err_list_of_structs_items_max", body: `{"id":"w1","name":"a","stops":[{"sku":"a","qty":1},{"sku":"b","qty":2},{"sku":"c","qty":3}]}`},
		{name: "err_batch_document_member", body: `[{"id":"w1","name":"a"},{"id":"w2","name":"b","sites":[{"zip":"01"}]}]`},
	}
	inputs = append(inputs, memberInputs(`"id":"w1","name":"a"`)...)
	return inputs
}

func replaceInputs() []writeInput {
	inputs := []writeInput{
		{name: "the_row_as_read", body: `{"id":"w1","name":"a","status":"open","rank":1,"note":null,"pin":null,"kind":"k","secret":null,"seen":0,"tags":["t1"],"log":["e"],"stops":null}`},
		{name: "writable_members_alone", body: `{"name":"a","status":"closed","rank":1,"note":"n","pin":"p","tags":[]}`},
		{name: "left_out_writable_members_reset", body: `{"name":"a","rank":1,"pin":null}`},
		{name: "null_relation_empties_it", body: `{"name":"a","rank":1,"pin":null,"tags":null}`},
		{name: "err_required_left_out", body: `{"rank":1,"pin":null}`},
		{name: "err_value_member_left_out", body: `{"name":"a","pin":null}`},
		{name: "err_member_that_takes_no_clear_left_out", body: `{"name":"a","rank":1}`},
		{name: "err_unstored_member", body: `{"name":"a","rank":1,"pin":null,"score":1}`},
		{name: "err_unknown_member", body: `{"name":"a","rank":1,"pin":null,"colour":"red"}`},
		{name: "err_enum", body: `{"id":"w1","name":"a","status":"busy","rank":1,"note":null,"pin":null,"kind":"k","secret":null,"seen":0,"tags":["t1"],"stops":null}`},
		{name: "err_int_max", body: `{"id":"w1","name":"a","status":"open","rank":10,"note":null,"pin":null,"kind":"k","secret":null,"seen":0,"tags":["t1"],"stops":null}`},
		{name: "err_maxlen", body: `{"id":"w1","name":"abcdefghi","status":"open","rank":1,"note":null,"pin":null,"kind":"k","secret":null,"seen":0,"tags":["t1"],"stops":null}`},
		{name: "err_not_an_object", body: `["w1"]`},
		{name: "err_list_of_structs_items_min", body: `{"id":"w1","name":"a","status":"open","rank":1,"note":null,"pin":null,"kind":"k","secret":null,"seen":0,"tags":["t1"],"stops":[]}`},
		{name: "err_list_of_structs_items_max", body: `{"id":"w1","name":"a","status":"open","rank":1,"note":null,"pin":null,"kind":"k","secret":null,"seen":0,"tags":["t1"],"stops":[{"sku":"a","qty":1},{"sku":"b","qty":2},{"sku":"c","qty":3}]}`},
	}
	inputs = append(inputs, memberInputs(`"name":"a","rank":1,"pin":null`)...)
	return inputs
}

// confWrites is confWrite's resource and the schema document it registers.
func confWrites(t *testing.T) (*quarry.Resource[confWrite], *client.Schema) {
	t.Helper()
	res := quarry.MustNew[confWrite](fixture.OnSQLite, "conf_writes", quarry.ClientKeys(), quarry.Default("status", "open"),
		quarry.WriteLimits(quarry.Limits{MaxRows: confWriteMaxRows}))
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, res))
	schema := reg.SchemaFor("conf_writes")
	return res, schema
}

// writeVerdict is c with the verdict parse gives its input.
func writeVerdict(t *testing.T, c writeInput, parse func(body []byte) error) writeCase {
	t.Helper()
	out := writeCase{Name: c.name, Input: json.RawMessage(c.body)}
	err := parse([]byte(c.body))
	out.Valid = err == nil
	if err == nil {
		return out
	}
	if c.unstated {
		judges := false
		out.ClientJudges = &judges
	}
	refusals := parseErrors(t, c.name, err)
	out.ErrorCode = refusals[0].Code
	out.ErrorIndex = refusals[0].Index
	out.ErrorPaths = pathsOf(refusals)
	return out
}

func buildWriteCorpus(t *testing.T, inputs []writeInput, parse func(res *quarry.Resource[confWrite], body []byte) error) []byte {
	t.Helper()
	res, schema := confWrites(t)
	corpus := writeCorpus{Schema: schema}
	for _, c := range inputs {
		parsed := func(body []byte) error {
			err := parse(res, body)
			return err
		}
		corpus.Cases = append(corpus.Cases, writeVerdict(t, c, parsed))
	}
	data, err := json.MarshalIndent(corpus, "", "  ")
	require.NoError(t, err)
	data = append(data, '\n')
	return data
}

func TestEmitWriteConformance(t *testing.T) {
	creates := func(res *quarry.Resource[confWrite], body []byte) error {
		_, err := res.Table().ParseCreateRequest("application/json", bytes.NewReader(body))
		return err
	}
	replaces := func(res *quarry.Resource[confWrite], body []byte) error {
		_, err := res.Table().ParseReplace(body)
		return err
	}
	for _, tt := range []struct {
		path   string
		inputs []writeInput
		parse  func(*quarry.Resource[confWrite], []byte) error
	}{
		{createConformancePath, createInputs(), creates},
		{replaceConformancePath, replaceInputs(), replaces},
	} {
		// Each subtest keeps the name of its corpus's path from the module
		// root, which -run patterns and CI logs use.
		name, relErr := filepath.Rel("../../..", tt.path)
		require.NoError(t, relErr)
		t.Run(name, func(t *testing.T) {
			got := buildWriteCorpus(t, tt.inputs, tt.parse)
			if *updateRendered {
				require.NoError(t, os.WriteFile(tt.path, got, 0o644))
				return
			}
			want, err := os.ReadFile(tt.path)
			require.NoError(t, err, "missing corpus; regenerate with -update")
			require.JSONEq(t, string(want), string(got), "%s is stale; regenerate with -update", tt.path)
		})
	}
}

// The create and replace sections of confWrite's schema document are the
// parsers' rules: each member a section refuses is E2091, each a replace
// holds is taken, and each field a replace leaves out is E2090 exactly when
// the section requires it.
func TestWriteSchema_StatesTheParsersRules(t *testing.T) {
	res, schema := confWrites(t)
	require.NotNil(t, schema.Create)
	require.NotNil(t, schema.Replace)
	asRead := map[string]any{"id": "w1", "name": "a", "status": "open", "rank": 1, "note": nil, "kind": "k",
		"secret": nil, "seen": 0, "tags": []any{"t1"}, "score": 1, "log": []any{"e"}}
	codeOf := func(err error) string {
		pe, ok := errors.AsType[*quarryerr.Error](err)
		if !ok {
			return ""
		}
		return pe.Code
	}
	bodyOf := func(members ...string) []byte {
		body := map[string]any{}
		for _, m := range members {
			body[m] = asRead[m]
		}
		data, err := json.Marshal(body)
		require.NoError(t, err)
		return data
	}

	for _, member := range schema.Create.Refused {
		_, err := res.Table().ParseCreate(bodyOf("id", "name", member))
		require.Equal(t, "E2091", codeOf(err), "a create naming %s", member)
	}
	for member := range schema.Create.Fields {
		_, err := res.Table().ParseCreate(bodyOf("id", "name", member))
		require.NoError(t, err, "a create naming %s", member)
	}

	var written []string
	for member := range schema.Replace.Fields {
		written = append(written, member)
	}
	for _, member := range schema.Replace.Held {
		_, err := res.Table().ParseReplace(bodyOf(append(slices.Clone(written), member)...))
		require.NoError(t, err, "a replace carrying %s as read", member)
	}
	for _, member := range schema.Replace.Refused {
		_, err := res.Table().ParseReplace(bodyOf(append(slices.Clone(written), member)...))
		require.Equal(t, "E2091", codeOf(err), "a replace naming %s", member)
	}
	for member, field := range schema.Replace.Fields {
		var others []string
		for _, m := range written {
			if m != member {
				others = append(others, m)
			}
		}
		_, err := res.Table().ParseReplace(bodyOf(others...))
		if field.Required {
			require.Equal(t, "E2090", codeOf(err), "a replace leaving out %s", member)
			continue
		}
		require.NoError(t, err, "a replace leaving out %s", member)
	}
}
