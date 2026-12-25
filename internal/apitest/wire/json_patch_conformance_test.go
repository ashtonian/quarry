//go:build unit

package wire_test

// Go⇔Go client JSON Patch conformance. testdata/json_patch_conformance.json
// holds JSON Patch documents and the parser's verdict on each, beside the
// schema document of their resource: the patch corpus's (confPatch), with
// the paths below its documents patchable. The Go client, which builds the
// operations, checks each case against the document before it sends one
// (client.Schema.CheckJSONPatch). The TypeScript SDK sends merge patches
// alone.
//
// Regenerate after a deliberate change to what the parser refuses:
//
//	go test -tags=unit -run TestEmitJSONPatchConformance ./internal/apitest/wire -update

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
)

const jsonPatchConformancePath = "../../../testdata/json_patch_conformance.json"

// jsonPatchCorpus is a resource's schema document and its cases, each input
// a JSON Patch document.
type jsonPatchCorpus struct {
	Schema *client.Schema `json:"schema"`
	Cases  []writeCase    `json:"cases"`
}

func jsonPatchInputs() []writeInput {
	unstated := func(name, body string) writeInput {
		input := writeInput{name: name, body: body, unstated: true}
		return input
	}
	inputs := []writeInput{
		{name: "no_operations", body: `[]`},
		{name: "replace_field", body: `[{"op":"replace","path":"/name","value":"a"}]`},
		{name: "remove_field", body: `[{"op":"remove","path":"/nick"}]`},
		{name: "null_clears_nullable", body: `[{"op":"replace","path":"/nick","value":null}]`},
		{name: "append_element", body: `[{"op":"array_append","path":"/codes","value":"ab"}]`},
		{name: "err_append_element_maxlen", body: `[{"op":"array_append","path":"/codes","value":"abc"}]`},
		{name: "relation_members", body: `[{"op":"add","path":"/quoted_tags","value":["9007199254740993"]},{"op":"remove","path":"/quoted_tags","value":["2"]}]`},
		{name: "err_test_not_allowed", body: `[{"op":"test","path":"/name","value":"a"},{"op":"replace","path":"/name","value":"b"}]`},
		{name: "err_copy_not_allowed", body: `[{"op":"copy","from":"/nick","path":"/name"}]`},
		{name: "err_move_source_unknown", body: `[{"op":"move","from":"/nope","path":"/profile/note"}]`},
		{name: "err_field_unknown", body: `[{"op":"replace","path":"/nope","value":1}]`},
		{name: "err_whole_document", body: `[{"op":"replace","path":"","value":{}}]`},
		{name: "err_op_not_allowed", body: `[{"op":"remove","path":"/pinned"}]`},
		{name: "err_required_null", body: `[{"op":"replace","path":"/pinned","value":null}]`},
		{name: "err_not_nullable_null", body: `[{"op":"replace","path":"/name","value":null}]`},
		{name: "err_type", body: `[{"op":"replace","path":"/count","value":"1"}]`},
		{name: "err_enum", body: `[{"op":"replace","path":"/status","value":"busy"}]`},
		{name: "err_append_element_type", body: `[{"op":"array_append","path":"/scores","value":"a"}]`},
		{name: "err_relation_not_a_list", body: `[{"op":"add","path":"/quoted_tags","value":"1"}]`},
		{name: "err_several_operations", body: `[{"op":"replace","path":"/name","value":"a"},{"op":"replace","path":"/status","value":"busy"},{"op":"remove","path":"/nope"}]`},

		{name: "document_written_whole", body: `[{"op":"replace","path":"/profile","value":{"home":{"city":"Oslo","zip":"01"}}}]`},
		{name: "err_document_written_whole_member_left_out", body: `[{"op":"add","path":"/profile","value":{"home":{"city":"Oslo"}}}]`},
		{name: "err_document_written_whole_object_left_out", body: `[{"op":"replace","path":"/profile","value":{"mode":"off"}}]`},
		{name: "document_member", body: `[{"op":"replace","path":"/profile/home/city","value":"Oslo"}]`},
		{name: "document_member_tested", body: `[{"op":"test","path":"/profile/mode","value":"auto"}]`},
		{name: "err_document_member_maxlen", body: `[{"op":"replace","path":"/profile/home/city","value":"Longyearbyen"}]`},
		{name: "err_document_member_second_operation", body: `[{"op":"replace","path":"/profile/note","value":"n"},{"op":"replace","path":"/profile/mode","value":"off"}]`},
		{name: "err_document_member_required_null", body: `[{"op":"replace","path":"/profile/home/city","value":null}]`},
		{name: "document_member_null_takes_the_default", body: `[{"op":"replace","path":"/profile/mode","value":null}]`},
		{name: "err_document_member_required_removed", body: `[{"op":"remove","path":"/profile/home/city"}]`},
		{name: "err_document_member_required_moved", body: `[{"op":"move","from":"/profile/home/city","path":"/profile/note"}]`},
		{name: "document_member_removed", body: `[{"op":"remove","path":"/profile/next"}]`},
		{name: "document_object_member", body: `[{"op":"add","path":"/profile/work","value":{"city":"Rome","zip":"02"}}]`},
		{name: "err_document_object_member_left_out", body: `[{"op":"add","path":"/profile/work","value":{"zip":"1"}}]`},
		{name: "document_pointer_member_null", body: `[{"op":"replace","path":"/profile/work","value":null}]`},
		{name: "err_document_object_member_null", body: `[{"op":"replace","path":"/profile/home","value":null}]`},
		{name: "document_list_element", body: `[{"op":"add","path":"/profile/stops/0","value":{"city":"a","zip":"01"}}]`},
		{name: "err_document_list_element", body: `[{"op":"add","path":"/profile/stops/-","value":{"zip":"01","floor":100}}]`},
		{name: "err_document_list_element_null", body: `[{"op":"replace","path":"/profile/stops/0","value":null}]`},
		{name: "err_document_list_element_member", body: `[{"op":"replace","path":"/profile/stops/1/floor","value":100}]`},
		{name: "err_document_scalar_list_element", body: `[{"op":"add","path":"/profile/tags/-","value":"c"}]`},
		{name: "err_document_list_member_items_max", body: `[{"op":"replace","path":"/profile/stops","value":[{"city":"a","zip":"01"},{"city":"b","zip":"02"},{"city":"c","zip":"03"}]}]`},
		{name: "err_document_list_member_items_min", body: `[{"op":"replace","path":"/profile/tags","value":[]}]`},
		{name: "document_list_member_removed", body: `[{"op":"remove","path":"/profile/tags"}]`},
		{name: "document_map_entry", body: `[{"op":"add","path":"/profile/by_key/a~1b","value":{"city":"a","zip":"01"}}]`},
		{name: "err_document_map_entry", body: `[{"op":"add","path":"/profile/by_key/a~1b","value":{"city":"abcdefghi","zip":"01"}}]`},
		{name: "err_document_member_past_a_recurrence", body: `[{"op":"replace","path":"/profile/next/next/mode","value":"off"}]`},
		{name: "err_document_member_past_a_recurrence_in_a_list", body: `[{"op":"replace","path":"/profile/team/0/mode","value":"off"}]`},
		{name: "err_document_member_quoted_bound_past_2_53", body: `[{"op":"replace","path":"/profile/serial","value":"9007199254740994"}]`},
		{name: "err_document_field_list_element", body: `[{"op":"add","path":"/sites/-","value":{"zip":"01"}}]`},
		{name: "err_document_field_list_element_member", body: `[{"op":"replace","path":"/sites/0/city","value":"abcdefghi"}]`},
		{name: "err_document_field_element_beside_a_null", body: `[{"op":"replace","path":"/yards","value":[null,{"city":"abcdefghi","zip":"01"}]}]`},
		{name: "err_document_field_map_entry", body: `[{"op":"add","path":"/depots/a","value":{"city":"a","zip":"1"}}]`},
		{name: "document_field_map_entry_removed", body: `[{"op":"remove","path":"/depots/a"}]`},
		{name: "document_fixed_array_member", body: `[{"op":"replace","path":"/profile/span","value":[1,2]}]`},
		{name: "document_fixed_array_element", body: `[{"op":"replace","path":"/profile/span/1","value":5}]`},
		{name: "err_document_fixed_array_member_short", body: `[{"op":"replace","path":"/profile/span","value":[1]}]`},
		{name: "err_document_fixed_array_in_a_list", body: `[{"op":"add","path":"/profile/legs/-","value":[1,2,3]}]`},
		{name: "err_document_fixed_array_in_an_object_member", body: `[{"op":"add","path":"/profile/next","value":{"home":{"city":"Oslo","zip":"01"},"span":[]}}]`},
		{name: "document_fixed_array_held_by_value", body: `[{"op":"add","path":"/profile/relay","value":{"ends":[{"email":"a"},{"email":"b"}]}}]`},
		{name: "err_document_fixed_array_held_by_value_left_out", body: `[{"op":"add","path":"/profile/relay","value":{}}]`},
		{name: "err_document_fixed_array_held_by_value_null", body: `[{"op":"replace","path":"/profile/relay/ends","value":null}]`},
		{name: "err_document_fixed_array_in_a_list_null", body: `[{"op":"add","path":"/profile/relay/hops/-","value":null}]`},
		{name: "err_document_member_sent_twice", body: `[{"op":"add","path":"/profile/next","value":{"home":{"city":"Oslo","zip":"01"},"span":[1,2],"mode":"auto","Mode":"manual"}}]`},
		{name: "fixed_array", body: `[{"op":"replace","path":"/corner","value":[1,2]}]`},
		{name: "err_fixed_array_long", body: `[{"op":"replace","path":"/corner","value":[1,2,3]}]`},

		unstated("err_document_member_unknown", `[{"op":"add","path":"/profile/colour","value":"red"}]`),
		unstated("err_document_member_type", `[{"op":"replace","path":"/profile/mode","value":3}]`),
		unstated("err_document_member_removed_type_writes_again", `[{"op":"remove","path":"/profile/mode"}]`),
		unstated("err_document_list_member_replaced_with_null", `[{"op":"replace","path":"/profile/tags","value":null}]`),
		unstated("err_document_fixed_array_element_added", `[{"op":"add","path":"/profile/span/0","value":5}]`),
		unstated("err_pointer_syntax", `[{"op":"replace","path":"name","value":"a"}]`),
	}
	return inputs
}

func buildJSONPatchCorpus(t *testing.T) []byte {
	t.Helper()
	below := []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpRemove, patch.PatchOpMove, patch.PatchOpCopy, patch.PatchOpTest}
	patches := quarry.MustDefine[confPatch]("conf_patches", quarry.CustomizeSchemas(func(s quarry.Schemas) error {
		for _, column := range []string{"profile", "sites", "depots", "yards"} {
			err := s.Patch.AddPath(core.FormatPointer(column, "**"), &patch.PathSchema{AllowedOps: below, DataType: core.FieldTypeAny, SQLColumn: column})
			if err != nil {
				return err
			}
		}
		return nil
	}))
	tags := quarry.MustDefine[confTag]("conf_tags")
	model := quarry.MustModel(quarry.Related(patches, "quoted_tags", quarry.ManyToMany(tags,
		quarry.Through("conf_patch_tags", "patch_id", "tag_id"), quarry.Writable())))
	bound := quarrytest.BindModel(t, model, fixture.OnSQLite)
	res := quarry.Of(bound, patches)
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, res))
	out := jsonPatchCorpus{Schema: reg.SchemaFor("conf_patches")}
	for _, c := range jsonPatchInputs() {
		verdict := writeVerdict(t, c, func(body []byte) error {
			_, err := res.Table().ParsePatch(body)
			return err
		})
		out.Cases = append(out.Cases, verdict)
	}
	data, err := json.MarshalIndent(out, "", "  ")
	require.NoError(t, err)
	data = append(data, '\n')
	return data
}

func TestEmitJSONPatchConformance(t *testing.T) {
	got := buildJSONPatchCorpus(t)
	if *updateRendered {
		require.NoError(t, os.WriteFile(jsonPatchConformancePath, got, 0o644))
		return
	}
	want, err := os.ReadFile(jsonPatchConformancePath)
	require.NoError(t, err, "missing corpus; regenerate with -update")
	require.JSONEq(t, string(want), string(got), "JSON Patch corpus is stale; regenerate with -update")
}
