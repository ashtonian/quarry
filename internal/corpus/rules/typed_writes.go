//go:build integration

package rules

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// ruleProfile is a document with a member of each kind encoding/json
// writes: plain, omitempty, a pointer with and without omitempty, a nested
// struct, a map, a slice, raw JSON, an interface and a type that encodes
// itself.
type ruleProfile struct {
	Name   string            `json:"name"`
	Limit  int               `json:"limit,omitempty"`
	Home   *kit.RuleAddress  `json:"home"`
	Office *kit.RuleAddress  `json:"office,omitempty"`
	Nested kit.RuleAddress   `json:"nested"`
	Labels map[string]string `json:"labels"`
	Tags   []string          `json:"tags"`
	Raw    json.RawMessage   `json:"raw,omitempty"`
	Any    any               `json:"any"`
	Custom *ruleCustom       `json:"custom,omitempty"`
}

// ruleCustom encodes and decodes itself.
type ruleCustom struct{ A string }

func (c ruleCustom) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal(map[string]string{"custom": c.A})
	return data, err
}

func (c *ruleCustom) UnmarshalJSON(data []byte) error {
	var members map[string]string
	err := json.Unmarshal(data, &members)
	c.A = members["custom"]
	return err
}

// ruleSpread holds a struct as a member, behind a pointer, as a map's
// value and as a list's element.
type ruleSpread struct {
	Value   kit.RuleAddress            `json:"value"`
	Pointer *kit.RuleAddress           `json:"pointer"`
	Map     map[string]kit.RuleAddress `json:"map"`
	List    []kit.RuleAddress          `json:"list"`
}

// ruleOmit has an omitempty map, typed numbers and an untyped member.
type ruleOmit struct {
	Name string            `json:"name"`
	Meta map[string]string `json:"meta,omitempty"`
	F    float64           `json:"f"`
	I    int64             `json:"i"`
	U    any               `json:"u"`
}

// typedWritesUpsertsWriteEachMemberWhole holds an upsert over a stored row
// to a replace: a body upsert and a ServerCreate upsert write each member
// they name whole, as a replace writes it, for typed documents, maps,
// lists, self-writing types and untyped documents, and leave the members
// they do not name.
func typedWritesUpsertsWriteEachMemberWhole(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		text := kit.Column[string]("v")
		written, err := json.Marshal(ruleProfile{Name: "n"})
		require.NoError(t, err)
		profileSeed := `{"name":"s","limit":5,"home":null,"office":{"city":"o","zip":"p"},"nested":{"city":"x","zip":"y"},"labels":{"a":"b"},"tags":["s"],"any":{"q":1}}`
		profiles := []kit.RuleBody{
			{Value: `{"name":"n"}`, Want: `{"name":"n","home":null,"nested":{"city":"","zip":""},"labels":null,"tags":null,"any":null}`},
			{Value: `{"name":"n","labels":{"k":"v"},"any":{"z":1}}`, Want: `{"name":"n","home":null,"nested":{"city":"","zip":""},"labels":{"k":"v"},"tags":null,"any":{"z":1}}`},
			{Value: string(written), Want: string(written)},
		}
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_profile", Column: document, Seed: profileSeed}, profiles, kit.UpsertPaths[ruleProfile]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_profile_pointer", Column: document, Seed: profileSeed}, profiles, kit.UpsertPaths[*ruleProfile]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_places", Column: document, Seed: `{"a":{"city":"x","zip":"y"}}`},
			[]kit.RuleBody{{Value: `{"k":{"city":"c","zip":"z"}}`, Want: `{"k":{"city":"c","zip":"z"}}`}},
			kit.UpsertPaths[map[string]kit.RuleAddress]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_labels", Column: document, Seed: `{"a":"b"}`},
			[]kit.RuleBody{{Value: `{"k":"v"}`, Want: `{"k":"v"}`}},
			kit.UpsertPaths[map[string]string]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_stops", Column: document, Seed: `[{"city":"x","zip":"y"}]`},
			[]kit.RuleBody{{Value: `[{"city":"c","zip":"z"}]`, Want: `[{"city":"c","zip":"z"}]`}},
			kit.UpsertPaths[[]kit.RuleAddress]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_custom", Column: document, Seed: `{"custom":"s"}`},
			[]kit.RuleBody{{Value: `{"custom":"c"}`, Want: `{"custom":"c"}`}},
			kit.UpsertPaths[ruleCustom]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_untyped", Column: document, Seed: `{"a":1,"k":{"y":1}}`},
			[]kit.RuleBody{{Value: `{"k":{"z":null}}`, Want: `{"k":{"z":null}}`}},
			kit.UpsertPaths[map[string]any]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_point_json", Column: text, Seed: `{"x":1,"y":2}`},
			[]kit.RuleBody{{Value: `{"x":5}`, Want: `{"x":5,"y":0}`}},
			kit.UpsertPaths[kit.RulePointJSON]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_tags_json", Column: text, Seed: `{"a":"b"}`},
			[]kit.RuleBody{{Value: `{"k":"v"}`, Want: `{"k":"v"}`}},
			kit.UpsertPaths[kit.RuleTagsJSON]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_tags_text", Column: text, Seed: `a=b`},
			[]kit.RuleBody{{Value: `{"k":"v"}`, Want: `{"k":"v"}`}},
			kit.UpsertPaths[kit.RuleTagsText]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_upsert_stops_json", Column: text, Seed: `[{"city":"x","zip":"y"}]`},
			[]kit.RuleBody{{Value: `[{"city":"c","zip":"z"}]`, Want: `[{"city":"c","zip":"z"}]`}},
			kit.UpsertPaths[kit.RuleStopsJSON]())
	})
}

// typedWritesStoreWhatTheTypeWrites holds every write that sets a typed
// document whole to one rule, for each kind of document: a create, a batch,
// the Go client's create, ServerCreateMap, ServerCreate, an upsert's
// insert, a replace, ServerReplace and a JSON Patch replace of the column
// store the same text, the document as its type writes it. A create's member left out
// takes its zero value, a null is kept where the type holds one, and a
// partial struct is filled wherever it sits.
func typedWritesStoreWhatTheTypeWrites(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		text := kit.Column[string]("v")
		declared := []quarry.Option{quarry.ColumnType("v", core.SQLJSONB)}
		written, err := json.Marshal(ruleProfile{Name: "n"})
		require.NoError(t, err)
		zero := `{"name":"","home":null,"nested":{"city":"","zip":""},"labels":null,"tags":null,"any":null}`
		profileSeed := `{"name":"s","limit":5,"home":null,"office":{"city":"o","zip":"p"},"nested":{"city":"x","zip":"y"},"labels":{"a":"b"},"tags":["s"],"any":{"q":1}}`
		profiles := []kit.RuleBody{
			{Value: `{}`, Want: zero},
			{Value: `{"name":"n"}`, Want: `{"name":"n","home":null,"nested":{"city":"","zip":""},"labels":null,"tags":null,"any":null}`},
			{Value: string(written), Want: string(written)},
			{Value: `{"name":"n","nested":{"city":"e"}}`, Want: `{"name":"n","home":null,"nested":{"city":"e","zip":""},"labels":null,"tags":null,"any":null}`},
			{Value: `{"name":"n","limit":2,"home":{"city":"h","zip":"1"},"office":{"city":"o","zip":"2"},"nested":{"city":"e","zip":"3"},"labels":{"k":"v"},"tags":["t"],"raw":{"r":1},"any":{"x":1}}`, Want: ""},
			{Value: `{"name":"n","home":{"city":"h"}}`, Want: `{"name":"n","home":{"city":"h","zip":""},"nested":{"city":"","zip":""},"labels":null,"tags":null,"any":null}`},
			{Value: `{"name":"n","limit":0}`, Want: `{"name":"n","home":null,"nested":{"city":"","zip":""},"labels":null,"tags":null,"any":null}`},
			{Value: `{"name":"n","home":null,"labels":null,"tags":null,"any":null}`, Want: ""},
			{Value: `{"NAME":"n"}`, Want: `{"name":"n","home":null,"nested":{"city":"","zip":""},"labels":null,"tags":null,"any":null}`},
			{Value: `{"name":"n","any":{"a":1.5,"c":null}}`, Want: `{"name":"n","home":null,"nested":{"city":"","zip":""},"labels":null,"tags":null,"any":{"a":1.5,"c":null}}`},
			{Value: `{"name":"n","raw":{"r":null}}`, Want: `{"name":"n","home":null,"nested":{"city":"","zip":""},"labels":null,"tags":null,"raw":{"r":null},"any":null}`},
			{Value: `{"name":"n","custom":{"custom":"c"}}`, Want: ""},
			{Value: `{"name":"n","labels":{},"tags":[]}`, Want: `{"name":"n","home":null,"nested":{"city":"","zip":""},"labels":{},"tags":[],"any":null}`},
		}
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_profile", Column: document, Seed: profileSeed}, profiles, kit.WholePaths[ruleProfile]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_profile_text", Column: text, Seed: profileSeed}, profiles[:4], kit.WholePaths[ruleProfile]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_profile_pointer", Column: document, Seed: profileSeed},
			[]kit.RuleBody{{Value: `{}`, Want: zero}, {Value: `{"name":"n"}`, Want: ""}, {Value: string(written), Want: string(written)}}, kit.WholePaths[*ruleProfile]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_profile_declared", Column: document, Opts: declared, Seed: profileSeed},
			[]kit.RuleBody{{Value: `{}`, Want: zero}, {Value: `{"name":"n","nested":{"city":"e"}}`, Want: ""}, {Value: `{"name":"n","custom":{"custom":"c"}}`, Want: ""}}, kit.WholePaths[ruleProfile]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_spread", Column: document, Seed: `{"value":{"city":"a","zip":"b"},"pointer":null,"map":null,"list":null}`},
			[]kit.RuleBody{{Value: `{"value":{"city":"c"},"pointer":{"city":"c"},"map":{"k":{"city":"c"}},"list":[{"city":"c"}]}`,
				Want: `{"value":{"city":"c","zip":""},"pointer":{"city":"c","zip":""},"map":{"k":{"city":"c","zip":""}},"list":[{"city":"c","zip":""}]}`}}, kit.WholePaths[ruleSpread]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_places", Column: document, Seed: `{"a":{"city":"x","zip":"y"}}`},
			[]kit.RuleBody{{Value: `{}`, Want: `{}`}, {Value: `{"k":{"city":"c"}}`, Want: `{"k":{"city":"c","zip":""}}`}, {Value: `{"k":{"City":"c","zip":"z"}}`, Want: `{"k":{"city":"c","zip":"z"}}`}}, kit.WholePaths[map[string]kit.RuleAddress]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_stops", Column: document, Seed: `[{"city":"x","zip":"y"}]`},
			[]kit.RuleBody{{Value: `[]`, Want: `[]`}, {Value: `[{"city":"c"}]`, Want: `[{"city":"c","zip":""}]`}}, kit.WholePaths[[]kit.RuleAddress]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_custom", Column: document, Seed: `{"custom":"s"}`},
			[]kit.RuleBody{{Value: `{"custom":"c"}`, Want: `{"custom":"c"}`}, {Value: `{}`, Want: `{"custom":""}`}}, kit.WholePaths[ruleCustom]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_omit", Column: document, Seed: `{"name":"a","meta":{"a":"b"},"f":1,"i":1,"u":1}`},
			[]kit.RuleBody{{Value: `{"name":"n","f":100,"i":1,"u":100}`, Want: ""}, {Value: `{"name":"n","f":1.50,"i":1,"u":1.5}`, Want: ""}, {Value: `{"name":"n","meta":{},"f":0,"i":0,"u":null}`, Want: `{"name":"n","f":0,"i":0,"u":null}`}}, kit.WholePaths[ruleOmit]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_untyped", Column: document, Seed: `{"a":1}`},
			[]kit.RuleBody{{Value: `{}`, Want: `{}`}, {Value: `{"a":null}`, Want: `{"a":null}`}, {Value: `{"z":{"y":null}}`, Want: `{"z":{"y":null}}`}, {Value: `{"a":1.5,"b":100}`, Want: ""}}, kit.WholePaths[map[string]any]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_any", Column: document, Seed: `{"a":1}`},
			[]kit.RuleBody{{Value: `{"a":null}`, Want: `{"a":null}`}, {Value: `[1,null]`, Want: `[1,null]`}, {Value: `1.5`, Want: `1.5`}}, kit.WholePaths[any]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_raw", Column: document, Seed: `{"a":1}`},
			[]kit.RuleBody{{Value: `{"a":null}`, Want: `{"a":null}`}, {Value: `[1,null]`, Want: `[1,null]`}, {Value: `{"b":1, "a" : 2}`, Want: `{"a":2,"b":1}`}}, kit.WholePaths[json.RawMessage]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_point_json", Column: text, Seed: `{"x":1,"y":2}`},
			[]kit.RuleBody{{Value: `{"x":5}`, Want: `{"x":5,"y":0}`}, {Value: `{}`, Want: `{"x":0,"y":0}`}}, kit.WholePaths[kit.RulePointJSON]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_point_declared", Column: document, Opts: declared, Seed: `{"x":1,"y":2}`},
			[]kit.RuleBody{{Value: `{"x":5}`, Want: `{"x":5,"y":0}`}, {Value: `{}`, Want: `{"x":0,"y":0}`}}, kit.WholePaths[kit.RulePointJSON]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_point_text", Column: text, Seed: `1:2`},
			[]kit.RuleBody{{Value: `{"x":5}`, Want: `{"x":5,"y":0}`}, {Value: `{}`, Want: `{"x":0,"y":0}`}}, kit.WholePaths[kit.RulePointText]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_tags_json", Column: text, Seed: `{"a":"b"}`},
			[]kit.RuleBody{{Value: `{"k":"v"}`, Want: `{"k":"v"}`}, {Value: `{}`, Want: `{}`}}, kit.WholePaths[kit.RuleTagsJSON]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_tags_text", Column: text, Seed: `a=b`},
			[]kit.RuleBody{{Value: `{"k":"v"}`, Want: `{"k":"v"}`}, {Value: `{"a":"b","c":"d"}`, Want: `{"a":"b","c":"d"}`}}, kit.WholePaths[kit.RuleTagsText]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_stops_json", Column: text, Seed: `[{"city":"x","zip":"y"}]`},
			[]kit.RuleBody{{Value: `[{"city":"c"}]`, Want: `[{"city":"c","zip":""}]`}, {Value: `[]`, Want: `[]`}}, kit.WholePaths[kit.RuleStopsJSON]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "tw_stops_text", Column: text, Seed: `x/y`},
			[]kit.RuleBody{{Value: `[{"city":"c","zip":"z"}]`, Want: `[{"city":"c","zip":"z"}]`}}, kit.WholePaths[kit.RuleStopsText]())
	})
}

// ruleChecked is a document whose column has a validator.
type ruleChecked struct {
	Mode  string `json:"mode"`
	Title string `json:"title"`
	Count int    `json:"count"`
}

// typedWritesValidateWhatTheTypeWrites holds a column's validators to the
// document a write stores: every write of a partial document, a create, a
// replace, an upsert and a JSON Patch replace among them, shows the
// validator the document as its type writes it.
func typedWritesValidateWhatTheTypeWrites(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		var seen []string
		record := func(value any) error {
			data, err := json.Marshal(value)
			if err != nil {
				return err
			}
			seen = append(seen, string(data))
			return nil
		}
		validated := quarry.CustomizeSchemas(func(s quarry.Schemas) error {
			for _, schema := range []*patch.PatchSchema{s.Patch, s.ServerPatch, s.Create} {
				err := schema.UpdatePath("/v", func(ps *patch.PathSchema) { ps.Validators = append(ps.Validators, record) })
				if err != nil {
					return err
				}
			}
			return nil
		})
		table := kit.RuleTable{Name: "tw_checked", Column: kit.Column[map[string]any]("v"), Opts: []quarry.Option{validated}, Seed: `{"mode":"off","title":"t","count":1}`}
		r, db := kit.RuleRows[ruleChecked](t, b, table)
		w := kit.RuleWriter[ruleChecked]{Backend: b, DB: db, Resource: r, Table: table}
		whole := `{"count":0,"mode":"on","title":""}`
		for _, path := range kit.EveryPath[ruleChecked]() {
			t.Run(path.Name, func(t *testing.T) {
				w.Reset(t, path.Seeded)
				seen = nil
				err := path.Write(t, w, `{"mode":"on"}`)
				require.NoError(t, err)
				require.NotEmpty(t, seen, "the validator ran")
				for _, value := range seen {
					assert.JSONEq(t, whole, value)
				}
			})
		}
	})
}

// typedWritesDefaultWhatTheTypeWrites stores a column's Default given as a
// map as its type writes it: on a create that leaves the column out, and on
// a replace that resets it.
func typedWritesDefaultWhatTheTypeWrites(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		table := kit.RuleTable{Name: "tw_defaulted", Column: kit.Column[map[string]any]("v"),
			Opts: []quarry.Option{quarry.Default("v", map[string]any{"name": "d"})},
			Seed: `{"name":"s","home":null,"nested":{"city":"x","zip":"y"},"labels":null,"tags":null,"any":null}`}
		r, db := kit.RuleRows[ruleProfile](t, b, table)
		w := kit.RuleWriter[ruleProfile]{Backend: b, DB: db, Resource: r, Table: table}
		whole := `{"name":"d","home":null,"nested":{"city":"","zip":""},"labels":null,"tags":null,"any":null}`

		w.Reset(t, false)
		req, err := r.ParseCreate([]byte(`{"id":"a"}`))
		require.NoError(t, err)
		_, err = r.Create(t.Context(), []*quarry.CreateRequest{req}, quarry.Scope{})
		require.NoError(t, err)
		created := w.Held(t)
		assert.JSONEq(t, whole, created.Read, "a create")

		w.Reset(t, true)
		replace, err := r.ParseReplace([]byte(`{}`))
		require.NoError(t, err)
		_, err = r.Replace(t.Context(), replace, quarry.Key{"a"}, quarry.Scope{})
		require.NoError(t, err)
		assert.Equal(t, created, w.Held(t), "a replace's reset stores what a create does")
	})
}

// typedWritesTakeNullsTheTypeHoldsNoneAsNoValue holds every write that sets
// a document whole, but for the Go values, which hold no such null, to one
// reading of a null its member, map entry or element type holds none of:
// no value. A struct member sent so is stored as one the body leaves out,
// and a map entry or a list element within the document as its element's
// zero value, a struct's with each member at its own. Each body stores what
// a replace of the same document without those nulls stores.
func typedWritesTakeNullsTheTypeHoldsNoneAsNoValue(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		profileSeed := `{"name":"s","home":null,"nested":{"city":"x","zip":"y"},"labels":null,"tags":null,"any":null}`
		checkNoValue[ruleProfile](t, b, kit.RuleTable{Name: "tw_null_profile", Column: document, Seed: profileSeed}, []ruleNull{
			{`{"name":null}`, `{}`},
			{`{"name":"n","limit":null}`, `{"name":"n"}`},
			{`{"name":"n","nested":null}`, `{"name":"n"}`},
			{`{"name":"n","nested":{"city":null,"zip":"z"}}`, `{"name":"n","nested":{"zip":"z"}}`},
			{`{"name":"n","labels":{"k":null}}`, `{"name":"n","labels":{"k":""}}`},
			{`{"name":"n","tags":["t",null]}`, `{"name":"n","tags":["t",""]}`},
			{`{"name":"n","home":{"city":null}}`, `{"name":"n","home":{}}`},
		})
		checkNoValue[*ruleProfile](t, b, kit.RuleTable{Name: "tw_null_profile_declared", Column: document,
			Opts: []quarry.Option{quarry.ColumnType("v", core.SQLJSONB)}, Seed: profileSeed}, []ruleNull{
			{`{"name":null,"nested":{"city":null}}`, `{"nested":{}}`},
			{`{"name":"n","labels":{"k":null}}`, `{"name":"n","labels":{"k":""}}`},
		})
		checkNoValue[map[string]kit.RuleAddress](t, b, kit.RuleTable{Name: "tw_null_places", Column: document, Seed: `{"a":{"city":"x","zip":"y"}}`}, []ruleNull{
			{`{"a":null}`, `{"a":{}}`},
			{`{"a":{"city":null,"zip":"z"}}`, `{"a":{"zip":"z"}}`},
		})
		checkNoValue[[]kit.RuleAddress](t, b, kit.RuleTable{Name: "tw_null_stops", Column: document, Seed: `[{"city":"x","zip":"y"}]`}, []ruleNull{
			{`[{"city":null,"zip":"z"}]`, `[{"zip":"z"}]`},
		})
		checkNoValue[ruleSpread](t, b, kit.RuleTable{Name: "tw_null_spread", Column: document, Seed: `{"value":{"city":"a","zip":"b"},"pointer":null,"map":null,"list":null}`}, []ruleNull{
			{`{"value":null,"map":{"k":null},"list":[null]}`, `{"map":{"k":{}},"list":[{}]}`},
		})
	})
}

// ruleNull is a body naming nulls its type holds none of, and the same
// document without them.
type ruleNull struct {
	body string
	same string
}

// checkNoValue writes each body through every path that sets v whole from
// a document and holds what each stores to what a replace of its same
// document stores.
func checkNoValue[V any](t *testing.T, b kit.SQLBackend, table kit.RuleTable, nulls []ruleNull) {
	t.Run(table.Name, func(t *testing.T) {
		r, db := kit.RuleRows[V](t, b, table)
		w := kit.RuleWriter[V]{Backend: b, DB: db, Resource: r, Table: table}
		for _, null := range nulls {
			t.Run(null.body, func(t *testing.T) {
				w.Reset(t, true)
				replaceErr := kit.ReplaceRow(t, w, null.same)
				require.NoError(t, replaceErr, "the replace of the same document")
				want := w.Held(t)
				for _, path := range kit.EveryPath[V]() {
					if path.GoValue {
						// A Go value holds no null its type does not.
						continue
					}
					t.Run(path.Name, func(t *testing.T) {
						w.Reset(t, path.Seeded)
						err := path.Write(t, w, null.body)
						require.NoError(t, err)
						assert.Equal(t, want, w.Held(t), "it stores what a replace of the document without the nulls does")
					})
				}
			})
		}
	})
}

// typedWritesRefuseNullForANonNullableDocument refuses a null for a
// document whose type holds none, a struct's, with one code on every path
// that writes the column: E2077 at parse, naming the column, and nothing
// written. A merge patch and a JSON Patch add of null are refused alike.
func typedWritesRefuseNullForANonNullableDocument(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		type parser = func(*quarry.Resource[kit.RuleRow[ruleProfile]], []byte, ...quarry.PatchOption) (*patch.ParsedPatch, error)
		update := func(parse parser, body string) func(t *testing.T, w kit.RuleWriter[ruleProfile], v string) error {
			write := func(t *testing.T, w kit.RuleWriter[ruleProfile], v string) error {
				parsed, err := parse(w.Resource, []byte(fmt.Sprintf(body, v)))
				if err != nil {
					return err
				}
				_, err = w.Resource.Update(t.Context(), parsed, quarry.ByID("a"), quarry.Scope{})
				return err
			}
			return write
		}
		paths := append(kit.EveryPath[ruleProfile](),
			kit.RulePath[ruleProfile]{Name: "merge patch", Seeded: true, Write: update((*quarry.Resource[kit.RuleRow[ruleProfile]]).ParseMergePatch, `{"v":%s}`)},
			kit.RulePath[ruleProfile]{Name: "JSON Patch add", Seeded: true, Write: update((*quarry.Resource[kit.RuleRow[ruleProfile]]).ParsePatch, `[{"op":"add","path":"/v","value":%s}]`)},
		)
		table := kit.RuleTable{Name: "tw_null_document", Column: kit.Column[map[string]any]("v"),
			Seed: `{"name":"s","home":null,"nested":{"city":"x","zip":"y"},"labels":null,"tags":null,"any":null}`}
		r, db := kit.RuleRows[ruleProfile](t, b, table)
		w := kit.RuleWriter[ruleProfile]{Backend: b, DB: db, Resource: r, Table: table}
		for _, path := range paths {
			if path.GoValue {
				continue
			}
			t.Run(path.Name, func(t *testing.T) {
				w.Reset(t, path.Seeded)
				rows := w.Count(t)
				err := path.Write(t, w, "null")
				refusal, ok := errors.AsType[*quarryerr.Error](err)
				require.True(t, ok, "a request's error: %v", err)
				assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code, refusal.Message)
				assert.Equal(t, "/v", refusal.Path)
				assert.Contains(t, refusal.Message, "field is not nullable")
				assert.Equal(t, rows, w.Count(t), "nothing is written")
				if path.Seeded {
					assert.JSONEq(t, table.Seed, w.Held(t).Read, "nothing is written")
				}
			})
		}
	})
}

// typedWritesMergeIntoNullWritesWhole holds a merge patch into a typed
// document column that holds no document (NULL) to a replace of the
// merged object: an update, one that skips unchanged rows and an update
// batch store the document as its type writes it, the column nullable or
// not, declared JSON or not. A merge into a stored document merges into it.
func typedWritesMergeIntoNullWritesWhole(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		declared := []quarry.Option{quarry.ColumnType("v", core.SQLJSONB)}
		seed := `{"name":"s","limit":5,"home":null,"office":{"city":"o","zip":"p"},"nested":{"city":"x","zip":"y"},"labels":{"a":"b"},"tags":["s"],"any":{"q":1}}`
		body := `{"name":"n","nested":{"city":"e"},"office":null}`
		merged := `{"name":"n","limit":5,"home":null,"nested":{"city":"e","zip":"y"},"labels":{"a":"b"},"tags":["s"],"any":{"q":1}}`
		checkMergeIntoNull[*ruleProfile](t, b, kit.RuleTable{Name: "tw_merge_profile_pointer", Column: document, Seed: seed}, body, merged)
		checkMergeIntoNull[ruleProfile](t, b, kit.RuleTable{Name: "tw_merge_profile", Column: document, Seed: seed}, body, merged)
		checkMergeIntoNull[*ruleProfile](t, b, kit.RuleTable{Name: "tw_merge_profile_declared", Column: document, Opts: declared, Seed: seed}, body, merged)
		checkMergeIntoNull[*ruleProfile](t, b, kit.RuleTable{Name: "tw_merge_profile_text", Column: kit.Column[string]("v"), Seed: seed}, body, merged)
		checkMergeIntoNull[map[string]kit.RuleAddress](t, b, kit.RuleTable{Name: "tw_merge_places", Column: document, Seed: `{"a":{"city":"x","zip":"y"}}`},
			`{"k":{"city":"c","zip":"z"}}`, `{"a":{"city":"x","zip":"y"},"k":{"city":"c","zip":"z"}}`)
	})
}

// assertSameDocument asserts that got holds the document want does, which
// a read answers alike. Its text may be another spelling of it: a merge
// stores, in a column of text on PostgreSQL and CockroachDB, the text jsonb
// writes.
func assertSameDocument(t *testing.T, want, got kit.RuleHeld, msg string) {
	t.Helper()
	assert.JSONEq(t, want.Text, got.Text, msg)
	assert.Equal(t, want.Read, got.Read, msg)
}

// checkMergeIntoNull merges body into v of row a, holding NULL, then holding
// the table's seed, through each update, and holds what it stores to the
// replace of body where v was NULL and to merged where the seed was. A batch
// merges into both rows at once.
func checkMergeIntoNull[V any](t *testing.T, b kit.SQLBackend, table kit.RuleTable, body, merged string) {
	t.Run(table.Name, func(t *testing.T) {
		r, db := kit.RuleRows[V](t, b, table)
		w := kit.RuleWriter[V]{Backend: b, DB: db, Resource: r, Table: table}
		w.Reset(t, true)
		replaceErr := kit.ReplaceRow(t, w, body)
		require.NoError(t, replaceErr, "the replace")
		whole := w.Held(t)
		parsed, err := r.ParseMergePatch([]byte(`{"v":` + body + `}`))
		require.NoError(t, err)
		for _, update := range []struct {
			name string
			opts []quarry.UpdateOption
		}{{"an update", nil}, {"an update skipping unchanged rows", []quarry.UpdateOption{quarry.SkipUnchanged()}}} {
			t.Run(update.name+" into NULL", func(t *testing.T) {
				w.Hold(t, kit.RuleStored{ID: "a"})
				res, err := r.Update(t.Context(), parsed, quarry.ByID("a"), quarry.Scope{}, update.opts...)
				require.NoError(t, err)
				assert.Len(t, res.Changed, 1)
				assertSameDocument(t, whole, w.Held(t), "it stores what a replace of the merged object does")
			})
			t.Run(update.name+" into a stored document", func(t *testing.T) {
				w.Reset(t, true)
				_, err := r.Update(t.Context(), parsed, quarry.ByID("a"), quarry.Scope{}, update.opts...)
				require.NoError(t, err)
				assert.JSONEq(t, merged, w.Held(t).Read)
			})
		}
		t.Run("an update batch", func(t *testing.T) {
			w.Hold(t, kit.RuleStored{ID: "a"}, kit.RuleStored{ID: "b", Value: table.Seed})
			rows := []quarry.RowUpdate{{Key: quarry.Key{"a"}, Patch: parsed}, {Key: quarry.Key{"b"}, Patch: parsed}}
			_, err := r.UpdateBatch(t.Context(), rows, quarry.Scope{})
			require.NoError(t, err)
			assertSameDocument(t, whole, w.Held(t), "the row holding NULL stores what a replace of the merged object does")
			assert.JSONEq(t, merged, w.HeldBy(t, "b").Read, "the row holding a document merges into it")
		})
	})
}
