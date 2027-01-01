//go:build integration

package rules

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/rowtype"
)

// The cases holding the members of a typed document to the rules their
// tags declare: a default and the operations it applies on (default,
// default_on), the operations a member is required on (required), and the
// constraint tags a column takes, which hold a member on every write that
// sets it.

// mrProfile's members are defaulted and required per operation: Owner is
// required on a create and defaulted on the others.
type mrProfile struct {
	Name   string `json:"name" required:"create,replace"`
	Status string `json:"status" default:"draft" default_on:"create"`
	Limit  int    `json:"limit,omitempty" default:"10"`
	Mode   string `json:"mode" default:"auto" default_on:"replace,patch"`
	Owner  string `json:"owner" required:"create" default:"system" default_on:"replace,patch"`
	Note   string `json:"note"`
}

// mrLine is required and defaulted on every operation, as a list's
// element, a map's value and a pointer's target.
type mrLine struct {
	SKU string `json:"sku" required:"create,replace,patch"`
	Qty int    `json:"qty" default:"1"`
}

// mrSettings is held by value; its member's default fills it where a
// write leaves it out.
type mrSettings struct {
	Theme string `json:"theme" default:"light"`
}

// mrOrder holds mrLine and mrSettings at each depth a document holds a
// struct.
type mrOrder struct {
	Lines    []mrLine          `json:"lines"`
	ByKey    map[string]mrLine `json:"by_key"`
	Settings mrSettings        `json:"settings"`
	Ship     *mrLine           `json:"ship"`
}

// mrTitled's members are required on patch: a patch can neither remove
// them nor set them to null.
type mrTitled struct {
	Title string  `json:"title,omitempty" required:"patch"`
	Ref   *string `json:"ref" required:"patch"`
	Note  string  `json:"note"`
}

// mrSigned is required and defaulted on patch, which a merge into a NULL
// document follows.
type mrSigned struct {
	Title string `json:"title" required:"patch"`
	Mode  string `json:"mode" default:"auto"`
	Note  string `json:"note"`
}

// mrBounded's members take each constraint tag a column takes, the element
// counts on a list of structs too.
type mrBounded struct {
	Mode  string           `json:"mode,omitempty" enum:"auto,manual"`
	Code  string           `json:"code,omitempty" minlen:"2" maxlen:"4"`
	Count int              `json:"count,omitempty" min:"1" max:"9"`
	Tags  []string         `json:"tags" minitems:"1" maxitems:"2" enum:"a,b,c"`
	Inner *mrBoundedInner  `json:"inner,omitempty"`
	Lines []mrBoundedInner `json:"lines,omitempty" minitems:"2" maxitems:"3"`
}

// mrBoundedInner bounds a member nested below mrBounded.
type mrBoundedInner struct {
	Level int `json:"level" max:"3"`
}

// mrPlain's members declare no rule: its type alone decides what a write
// may send it.
type mrPlain struct {
	Name  string                 `json:"name"`
	Limit int                    `json:"limit"`
	Lines []mrPlainLine          `json:"lines"`
	ByKey map[string]mrPlainLine `json:"by_key"`
}

type mrPlainLine struct {
	SKU string `json:"sku"`
}

// mrSized holds fixed-size arrays, which a write sends at their length: a
// member, a list's element and a map's value.
type mrSized struct {
	Name  string            `json:"name"`
	Pair  [2]int            `json:"pair"`
	Cells [][2]int          `json:"cells,omitempty"`
	ByKey map[string][2]int `json:"by_key,omitempty"`
}

// mrSlotted holds fixed-size arrays of structs by value, which a write
// that leaves one out, or sends null for it, writes as its elements: one
// whose elements' defaults fill it, one whose elements require a member,
// and a list's element.
type mrSlotted struct {
	Name   string        `json:"name"`
	Themes [2]mrSettings `json:"themes"`
	Pair   [2]mrLine     `json:"pair"`
	Cells  [][2]mrLine   `json:"cells,omitempty"`
}

// mrDated holds dates, whose zero value a document holds by no value.
type mrDated struct {
	Name string       `json:"name"`
	When rowtype.Date `json:"when"`
	Due  rowtype.Date `json:"due" default:"2027-01-01"`
}

// mrPath is a write that sets v whole and the operation whose member rules
// it follows: create, replace or patch, an upsert's update, whose body is a
// create's too, or none for a Go value, which carries every member.
type mrPath[V any] struct {
	kit.RulePath[V]
	operation string
}

// mrPaths are the writes that set v whole from a document, each with its
// operation, and the Go values: kit.EveryPath, but for the Go client's create,
// whose body names every member a Go value writes, with a JSON Patch add of
// the column and a merge into a NULL column, both patches. Each write of a
// seeded row writes over a stored document, but for the merge, which
// writes into NULL.
func mrPaths[V any]() []mrPath[V] {
	operations := map[string]string{
		"create": "create", "batch create": "create", "ServerCreateMap": "create", "upsert insert": "create",
		"ServerCreateMap of Members": "create", "ServerCreateMap of batch Members": "create",
		"replace": "replace", "ServerReplaceMap": "replace", "ServerReplaceMap of Members": "replace", "body upsert": "upsert",
		"JSON Patch replace": "patch",
		"ServerCreate":       "", "ServerReplace": "", "ServerCreate upsert": "",
	}
	var paths []mrPath[V]
	for _, path := range kit.EveryPath[V]() {
		operation, listed := operations[path.Name]
		if !listed {
			continue
		}
		paths = append(paths, mrPath[V]{RulePath: path, operation: operation})
	}
	update := func(t *testing.T, w kit.RuleWriter[V], body string) error {
		parsed, err := w.Parse(body)
		if err != nil {
			return err
		}
		_, err = w.Resource.Update(t.Context(), parsed, quarry.ByID("a"), quarry.Scope{})
		return err
	}
	add := kit.RulePath[V]{Name: "JSON Patch add", Seeded: true, Keeps: true, Write: func(t *testing.T, w kit.RuleWriter[V], v string) error {
		err := update(t, w, `[{"op":"add","path":"/v","value":`+v+`}]`)
		return err
	}}
	merge := kit.RulePath[V]{Name: "merge into NULL", Seeded: true, Keeps: true, Write: func(t *testing.T, w kit.RuleWriter[V], v string) error {
		w.Hold(t, kit.RuleStored{ID: "a"})
		err := update(t, w, `{"v":`+v+`}`)
		return err
	}}
	paths = append(paths, mrPath[V]{RulePath: add, operation: "patch"}, mrPath[V]{RulePath: merge, operation: "patch"})
	return paths
}

// mrStored is what a write of body stores of v by its operation: the
// document a read answers, by operation, "" for a Go value; or, where
// refused names the operation, the refusal the write is answered with.
// A path named in paths stores, or is refused, as it says instead, and
// the paths of an operation skip lists are not written.
type mrStored struct {
	body    string
	stored  map[string]string
	refused map[string]mrRefusal
	paths   map[string]mrStored
	skip    []string
}

// mrRefusal is an E2077: the path it names, and what its message holds.
type mrRefusal struct{ path, reason string }

// outcome is what body stores through the path name of operation, or its
// refusal, nil where it stores. An upsert's body is refused as a create's,
// and its update stores what a replace does.
func (body mrStored) outcome(name, operation string) (string, *mrRefusal) {
	own, named := body.paths[name]
	if named {
		body = own
	}
	operations := []string{operation}
	if operation == "upsert" {
		operations = []string{"create", "replace"}
	}
	for _, op := range operations {
		refusal, refused := body.refused[op]
		if refused {
			answer := &refusal
			return "", answer
		}
	}
	stored := body.stored[operations[len(operations)-1]]
	return stored, nil
}

// checkMemberRules writes each body through each path and holds what it
// stores, or its refusal, to the body's for the path's operation. A refused
// write writes nothing.
func checkMemberRules[V any](t *testing.T, b kit.SQLBackend, table kit.RuleTable, bodies []mrStored) {
	t.Run(table.Name, func(t *testing.T) {
		r, db := kit.RuleRows[V](t, b, table)
		w := kit.RuleWriter[V]{Backend: b, DB: db, Resource: r, Table: table}
		for _, body := range bodies {
			t.Run(body.body, func(t *testing.T) {
				for _, path := range mrPaths[V]() {
					if slices.Contains(body.skip, path.operation) {
						continue
					}
					t.Run(path.Name, func(t *testing.T) {
						w.Reset(t, path.Seeded)
						before := w.Count(t)
						err := path.Write(t, w, body.body)
						want, refused := body.outcome(path.Name, path.operation)
						if refused != nil {
							assertRefused(t, err, *refused)
							assert.Equal(t, before, w.Count(t), "nothing is written")
							return
						}
						require.NoError(t, err)
						assert.JSONEq(t, want, w.Held(t).Read)
						path.CheckNote(t, w)
					})
				}
			})
		}
	})
}

// requestRefusal is the request's error err holds. Every refusal the
// corpus reads comes through here, and each is held to the request's
// terms: its message names no Go type, of this package or of the kit's,
// and holds no struct tag.
func requestRefusal(t *testing.T, err error) *quarryerr.Error {
	t.Helper()
	refusal, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "a request's error: %v", err)
	quarrytest.AssertRequestTerms(t, err.Error(), "rules", "kit", "quarrytest")
	return refusal
}

// assertRefused holds err to want: an E2077 at its path whose message holds
// its reason.
func assertRefused(t *testing.T, err error, want mrRefusal) {
	t.Helper()
	assertRefusedAs(t, err, quarryerr.CodePatchValueInvalid, want)
}

// assertRefusedAs holds err to want as assertRefused does, its code code.
func assertRefusedAs(t *testing.T, err error, code quarryerr.Code, want mrRefusal) {
	t.Helper()
	refusal := requestRefusal(t, err)
	assert.Equal(t, code.String(), refusal.Code, refusal.Message)
	assert.Equal(t, want.path, refusal.Path, refusal.Message)
	assert.Contains(t, refusal.Message, want.reason)
}

// memberRulesDefaultAndRequirePerOperation holds a document's members to
// their default, default_on and required tags on every write that sets the
// document whole from a body: a member left out takes its default where
// the write's operation is listed, is refused where the operation requires
// it, and takes its zero value otherwise. A member can be required on one
// operation and defaulted on another. A Go value carries every member, so
// no default applies to it, and a required member's zero value is stored.
func memberRulesDefaultAndRequirePerOperation(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		table := kit.RuleTable{Name: "mr_profile", Column: kit.Column[map[string]any]("v"),
			Seed: `{"name":"s","status":"s","limit":5,"mode":"s","owner":"s","note":"s"}`}
		checkMemberRules[mrProfile](t, b, table, []mrStored{
			{body: `{"name":"n","owner":"o"}`, stored: map[string]string{
				"create":  `{"name":"n","status":"draft","limit":10,"mode":"","owner":"o","note":""}`,
				"replace": `{"name":"n","status":"","limit":10,"mode":"auto","owner":"o","note":""}`,
				"patch":   `{"name":"n","status":"","limit":10,"mode":"auto","owner":"o","note":""}`,
				"":        `{"name":"n","status":"","mode":"","owner":"o","note":""}`,
			}},
			{body: `{"name":"n","status":"set","limit":2,"mode":"manual","owner":"o","note":"x"}`, stored: map[string]string{
				"create":  `{"name":"n","status":"set","limit":2,"mode":"manual","owner":"o","note":"x"}`,
				"replace": `{"name":"n","status":"set","limit":2,"mode":"manual","owner":"o","note":"x"}`,
				"patch":   `{"name":"n","status":"set","limit":2,"mode":"manual","owner":"o","note":"x"}`,
				"":        `{"name":"n","status":"set","limit":2,"mode":"manual","owner":"o","note":"x"}`,
			}},
			{body: `{"name":"n"}`, refused: map[string]mrRefusal{
				"create": {"/v/owner", `member "owner" is required on create`},
			}, stored: map[string]string{
				"replace": `{"name":"n","status":"","limit":10,"mode":"auto","owner":"system","note":""}`,
				"patch":   `{"name":"n","status":"","limit":10,"mode":"auto","owner":"system","note":""}`,
				"":        `{"name":"n","status":"","mode":"","owner":"","note":""}`,
			}},
			// A null a member holds none of is no value; a merge's deletes
			// the member, which its type writes again.
			{body: `{"name":"n","status":null,"owner":null}`, refused: map[string]mrRefusal{
				"create": {"/v/owner", `member "owner" is required on create`},
			}, stored: map[string]string{
				"replace": `{"name":"n","status":"","limit":10,"mode":"auto","owner":"system","note":""}`,
				"patch":   `{"name":"n","status":"","limit":10,"mode":"auto","owner":"system","note":""}`,
				"":        `{"name":"n","status":"","mode":"","owner":"","note":""}`,
			}, paths: map[string]mrStored{
				"merge into NULL": {refused: map[string]mrRefusal{"patch": {"/v/owner", `deleting member "owner": it is written again as its zero value`}}},
			}},
			{body: `{"owner":"o"}`, refused: map[string]mrRefusal{
				"create":  {"/v/name", `member "name" is required on create`},
				"replace": {"/v/name", `member "name" is required on replace`},
			}, stored: map[string]string{
				"patch": `{"name":"","status":"","limit":10,"mode":"auto","owner":"o","note":""}`,
				"":      `{"name":"","status":"","mode":"","owner":"o","note":""}`,
			}},
		})
	})
}

// memberRulesHoldNestedListsAndMaps holds the members of a struct a
// document holds to their rules wherever it sits: a member held by value,
// which a write that leaves it out fills, a pointer's target, a list's
// element and a map's value, the last two sent as null too, which stands
// for an object that names no member. A JSON Patch add or replace of such
// a struct below the document follows the patch's rules, and a part of it
// sent is filled; one that leaves a required member out is refused, as a
// finding with its member under WithPatchFindings.
func memberRulesHoldNestedListsAndMaps(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		seed := `{"lines":[{"sku":"s","qty":5}],"by_key":{"a":{"sku":"s","qty":5}},"settings":{"theme":"s"},"ship":null}`
		filled := `{"lines":[{"sku":"a","qty":1}],"by_key":{"k":{"sku":"b","qty":1}},"settings":{"theme":"light"},"ship":{"sku":"c","qty":3}}`
		every := map[string]string{"create": filled, "replace": filled, "patch": filled, "": filled}
		goValues := `{"lines":[{"sku":"a","qty":0}],"by_key":{"k":{"sku":"b","qty":0}},"settings":{"theme":""},"ship":{"sku":"c","qty":3}}`
		refusedEverywhere := func(member string) map[string]mrRefusal {
			refusal := mrRefusal{"/v" + member, `member "sku" at ` + member + ` is required on`}
			refused := map[string]mrRefusal{"create": refusal, "replace": refusal, "patch": refusal}
			return refused
		}
		table := kit.RuleTable{Name: "mr_order", Column: document, Seed: seed}
		checkMemberRules[mrOrder](t, b, table, []mrStored{
			{body: `{"lines":[{"sku":"a"}],"by_key":{"k":{"sku":"b"}},"ship":{"sku":"c","qty":3}}`, stored: map[string]string{
				"create": filled, "replace": filled, "patch": filled, "": goValues,
			}},
			{body: filled, stored: every},
			{body: `{"lines":[{"qty":2}]}`, refused: refusedEverywhere("/lines/0/sku"),
				stored: map[string]string{"": `{"lines":[{"sku":"","qty":2}],"by_key":null,"settings":{"theme":""},"ship":null}`}},
			// A merge's null deletes the entry.
			{body: `{"by_key":{"k":null}}`, refused: refusedEverywhere("/by_key/k/sku"),
				stored: map[string]string{"": `{"lines":null,"by_key":{"k":{"sku":"","qty":0}},"settings":{"theme":""},"ship":null}`},
				paths: map[string]mrStored{
					"merge into NULL": {stored: map[string]string{"patch": `{"lines":null,"by_key":{},"settings":{"theme":"light"},"ship":null}`}},
				}},
			{body: `{"ship":{}}`, refused: refusedEverywhere("/ship/sku"),
				stored: map[string]string{"": `{"lines":null,"by_key":null,"settings":{"theme":""},"ship":{"sku":"","qty":0}}`}},
		})

		members := kit.RuleTable{Name: "mr_order_members", Column: document, Opts: []quarry.Option{memberPaths()}, Seed: seed}
		checkMemberWrites[mrOrder](t, b, members, []memberWrite{
			{"a map's value in part", `[{"op":"add","path":"/v/by_key/k","value":{"sku":"x"}}]`,
				withMember(t, seed, "/by_key", `{"a":{"sku":"s","qty":5},"k":{"sku":"x","qty":1}}`)},
			{"a struct held by value, empty", `[{"op":"replace","path":"/v/settings","value":{}}]`,
				withMember(t, seed, "/settings", `{"theme":"light"}`)},
			{"a pointer's target in part", `[{"op":"add","path":"/v/ship","value":{"sku":"x"}}]`,
				withMember(t, seed, "/ship", `{"sku":"x","qty":1}`)},
			{"a member's null", `[{"op":"replace","path":"/v/by_key/a/qty","value":null}]`,
				withMember(t, seed, "/by_key", `{"a":{"sku":"s","qty":1}}`)},
		})
		// SQL writes no element of a list below a document; the Go applier
		// does.
		t.Run("a list's element in part", func(t *testing.T) {
			r, db := kit.RuleRows[mrOrder](t, b, members)
			w := kit.RuleWriter[mrOrder]{Backend: b, DB: db, Resource: r, Table: members}
			parsed, err := r.Table().ParsePatch([]byte(`[{"op":"add","path":"/v/lines/0","value":{"sku":"x"}}]`))
			require.NoError(t, err)
			applied, err := r.ApplyValidatedPatch(parsed, w.Decoded(t, seed))
			require.NoError(t, err)
			assert.Equal(t, []mrLine{{SKU: "x", Qty: 1}, {SKU: "s", Qty: 5}}, applied.V.Lines)
		})
		refused := kit.RuleTable{Name: "mr_order_refused", Column: document, Opts: []quarry.Option{memberPaths()}, Seed: seed}
		checkMemberRefusals[mrOrder](t, b, refused, []memberRefusal{
			{"a list's element without its required member", `[{"op":"add","path":"/v/lines/0","value":{"qty":2}}]`, "/v/lines/0/sku"},
			{"a map's value without its required member", `[{"op":"add","path":"/v/by_key/k","value":{}}]`, "/v/by_key/k/sku"},
			{"a map's value sent as null", `[{"op":"add","path":"/v/by_key/k","value":null}]`, "/v/by_key/k/sku"},
			{"a required member's null", `[{"op":"replace","path":"/v/lines/0/sku","value":null}]`, "/v/lines/0/sku"},
		})
	})
}

// memberRulesKeepPatchRequiredMembers refuses a patch that removes a member
// required on patch or sets it to null, by a JSON Patch remove, a replace
// or an add of null, or a merge's null, whether the member holds null or
// not, as a finding with its member under WithPatchFindings. A patch that
// names other members leaves them as they are.
func memberRulesKeepPatchRequiredMembers(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		seed := `{"title":"t","ref":"r","note":"n"}`
		table := kit.RuleTable{Name: "mr_titled", Column: document, Opts: []quarry.Option{memberPaths()}, Seed: seed}
		checkPatchRefusals[mrTitled](t, b, table, []memberRefusal{
			{"a remove of a member that holds null", `[{"op":"remove","path":"/v/ref"}]`, "/v/ref"},
			{"a null for a member that holds it", `[{"op":"replace","path":"/v/ref","value":null}]`, "/v/ref"},
			{"an add of null", `[{"op":"add","path":"/v/ref","value":null}]`, "/v/ref"},
			{"a merge's null for a member that holds it", `{"v":{"ref":null}}`, "/v/ref"},
			{"a remove of a member left out when empty", `[{"op":"remove","path":"/v/title"}]`, "/v/title"},
			{"a null for a member that holds none", `[{"op":"replace","path":"/v/title","value":null}]`, "/v/title"},
			{"a merge's null for a member left out when empty", `{"v":{"title":null}}`, "/v/title"},
		})
		checkMemberWrites[mrTitled](t, b, kit.RuleTable{Name: "mr_titled_kept", Column: document, Opts: []quarry.Option{memberPaths()}, Seed: seed}, []memberWrite{
			{"another member's replace", `[{"op":"replace","path":"/v/note","value":"x"}]`, withMember(t, seed, "/note", `"x"`)},
			{"a merge of another member", `{"v":{"note":"x"}}`, withMember(t, seed, "/note", `"x"`)},
			{"a required member's value", `[{"op":"replace","path":"/v/ref","value":"q"}]`, withMember(t, seed, "/ref", `"q"`)},
		})
	})
}

// checkPatchRefusals holds each refusal's patch, a JSON Patch or a merge
// patch, on the seeded row a, to E2077 at parse, and under
// WithPatchFindings to the same finding with the member at fault, and
// nothing is written.
func checkPatchRefusals[V any](t *testing.T, b kit.SQLBackend, table kit.RuleTable, refusals []memberRefusal) {
	t.Run(table.Name, func(t *testing.T) {
		r, db := kit.RuleRows[V](t, b, table)
		w := kit.RuleWriter[V]{Backend: b, DB: db, Resource: r, Table: table}
		for _, refusal := range refusals {
			t.Run(refusal.name, func(t *testing.T) {
				w.Reset(t, true)
				before := w.Held(t)
				err := w.PatchRow(t, refusal.operations)
				refused := requestRefusal(t, err)
				assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refused.Code, refused.Message)
				assert.Equal(t, refusal.member, refused.Path, refused.Message)
				assert.Contains(t, refused.Message, "required on patch")
				parsed, err := w.Parse(refusal.operations, quarry.WithPatchFindings())
				require.NoError(t, err)
				findings := parsed.Findings()
				require.Len(t, findings, 1)
				assert.Equal(t, refusal.member, findings[0].Member)
				assert.Equal(t, refused.Error(), findings[0].Err.Error())
				assert.Equal(t, before, w.Held(t), "nothing is written")
			})
		}
	})
}

// memberRulesMergeIntoNullFollowsPatch holds a merge patch into a typed
// document column to the patch's rules where it writes its object whole,
// into a NULL column: its defaults fill the members it leaves out, and a
// member it requires and the merge leaves out refuses the update with
// E2077, writing nothing, judged or not; the Go applier does the same.
// Into a stored document the same merge merges, filling and requiring
// nothing. An update batch, which decides no row's document, takes the
// merge that refuses nowhere and refuses the other (E2070).
func memberRulesMergeIntoNullFollowsPatch(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		seed := `{"title":"t","mode":"m","note":"n"}`
		table := kit.RuleTable{Name: "mr_signed", Column: kit.Column[map[string]any]("v"), Seed: seed}
		r, db := kit.RuleRows[*mrSigned](t, b, table)
		w := kit.RuleWriter[*mrSigned]{Backend: b, DB: db, Resource: r, Table: table}
		judge := &kit.Judgments[kit.RuleRow[*mrSigned]]{}
		updates := []struct {
			name string
			opts []quarry.UpdateOption
		}{
			{"an update", nil},
			{"an update skipping unchanged rows", []quarry.UpdateOption{quarry.SkipUnchanged()}},
			{"a judged update", []quarry.UpdateOption{quarry.Judge(judge.Judge)}},
		}

		filled, err := r.Table().ParseMergePatch([]byte(`{"v":{"title":"x"}}`))
		require.NoError(t, err)
		partial, err := r.Table().ParseMergePatch([]byte(`{"v":{"note":"x"}}`))
		require.NoError(t, err)
		for _, update := range updates {
			t.Run(update.name+" into NULL fills the patch's defaults", func(t *testing.T) {
				w.Hold(t, kit.RuleStored{ID: "a"})
				_, err := r.Update(t.Context(), filled, quarry.ByID("a"), quarry.Scope{}, update.opts...)
				require.NoError(t, err)
				assert.JSONEq(t, `{"title":"x","mode":"auto","note":""}`, w.Held(t).Read)
			})
			t.Run(update.name+" into NULL refuses a required member left out", func(t *testing.T) {
				w.Hold(t, kit.RuleStored{ID: "a"})
				_, err := r.Update(t.Context(), partial, quarry.ByID("a"), quarry.Scope{}, update.opts...)
				assertRefused(t, err, mrRefusal{"/v/title", `member "title" is required on patch`})
				assert.Equal(t, "null", w.Held(t).Read, "nothing is written")
			})
			t.Run(update.name+" into a stored document merges", func(t *testing.T) {
				w.Reset(t, true)
				_, err := r.Update(t.Context(), partial, quarry.ByID("a"), quarry.Scope{}, update.opts...)
				require.NoError(t, err)
				assert.JSONEq(t, `{"title":"t","mode":"m","note":"x"}`, w.Held(t).Read)
			})
		}
		t.Run("an update batch", func(t *testing.T) {
			w.Hold(t, kit.RuleStored{ID: "a"}, kit.RuleStored{ID: "b", Value: seed})
			rows := []quarry.RowUpdate{{Key: quarry.Key{"a"}, Patch: filled}, {Key: quarry.Key{"b"}, Patch: filled}}
			_, err := r.UpdateBatch(t.Context(), rows, quarry.Scope{})
			require.NoError(t, err)
			assert.JSONEq(t, `{"title":"x","mode":"auto","note":""}`, w.HeldBy(t, "a").Read)
			assert.JSONEq(t, `{"title":"x","mode":"m","note":"n"}`, w.HeldBy(t, "b").Read)
			// Only the stored row tells whether the merge writes its object
			// whole, which a batch compiles for no row.
			rows = []quarry.RowUpdate{{Key: quarry.Key{"b"}, Patch: partial}}
			_, err = r.UpdateBatch(t.Context(), rows, quarry.Scope{})
			refusal := requestRefusal(t, err)
			assert.Equal(t, quarryerr.CodeOpNotSQLCompilable.String(), refusal.Code, refusal.Message)
		})
		t.Run("ApplyValidatedPatch", func(t *testing.T) {
			applied, err := r.ApplyValidatedPatch(filled, kit.RuleRow[*mrSigned]{ID: "a"})
			require.NoError(t, err)
			assert.Equal(t, &mrSigned{Title: "x", Mode: "auto"}, applied.V)
			_, err = r.ApplyValidatedPatch(partial, kit.RuleRow[*mrSigned]{ID: "a"})
			assertRefused(t, err, mrRefusal{"/v/title", `member "title" is required on patch`})
			stored := &mrSigned{Title: "t", Mode: "m", Note: "n"}
			applied, err = r.ApplyValidatedPatch(partial, kit.RuleRow[*mrSigned]{ID: "a", V: stored})
			require.NoError(t, err)
			assert.Equal(t, &mrSigned{Title: "t", Mode: "m", Note: "x"}, applied.V)
		})
	})
}

// mrHolder holds mrSigned through a pointer, a level below a document.
type mrHolder struct {
	Signed *mrSigned `json:"signed"`
}

// mrAbsent holds mrSigned wherever a merge can find no object to merge
// into: a pointer's target, a map's entry, and a pointer's target two
// levels down.
type mrAbsent struct {
	Ship   *mrSigned           `json:"ship"`
	ByKey  map[string]mrSigned `json:"by_key"`
	Holder *mrHolder           `json:"holder"`
}

// mrAbsentMerge is a merge patch into row a holding stored, NULL where it
// is empty: the document it stores, or the refusal it is, and whether only
// the stored row decides that, which an update batch does not. policy is
// the patch's, and code the refusal's where it is the policy's.
type mrAbsentMerge struct {
	name, merge, stored string
	want                string
	refused             *mrRefusal
	decidedByRow        bool
	policy              []patch.PolicyOption
	code                quarryerr.Code
}

// assertRefused holds err to the case's refusal.
func (c mrAbsentMerge) assertRefused(t *testing.T, err error) {
	t.Helper()
	code := c.code
	if code == "" {
		code = quarryerr.CodePatchValueInvalid
	}
	assertRefusedAs(t, err, code, *c.refused)
}

// column is what the row's column holds, and document its JSON.
func (c mrAbsentMerge) column() (column any, document string) {
	if c.stored == "" {
		return nil, "null"
	}
	return c.stored, c.stored
}

// memberRulesMergeIntoAbsentObjectFollowsPatch holds a merge patch into an
// object below a typed document, a pointer's target, a map's entry or a
// pointer's target two levels down, to the patch's rules where the stored
// document holds no object there, so that the merge writes it whole: its
// defaults fill the members it leaves out, and a member it requires and
// the merge leaves out refuses the update with E2077 at the member's path,
// writing nothing, judged or not, declared JSON or not. Every Go applier
// does the same. Where the stored document holds the object, the same
// merge merges, filling and requiring nothing. An update batch, which
// decides no row's document, writes the merge that refuses nowhere and
// refuses the other (E2070).
func memberRulesMergeIntoAbsentObjectFollowsPatch(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		// lacking holds none of the objects, though it holds their parents
		// and another map entry; bare holds none of their parents either.
		lacking := `{"ship":null,"by_key":{"b":{"title":"b","mode":"m","note":""}},"holder":{"signed":null}}`
		bare := `{"ship":null,"by_key":null,"holder":null}`
		holding := `{"ship":{"title":"t"},"by_key":{"a":{"title":"t"}},"holder":{"signed":{"title":"t"}}}`
		filled := `{"title":"x","mode":"auto","note":""}`
		var cases []mrAbsentMerge
		for _, object := range []struct{ name, pointer, merge string }{
			{"a pointer's target", "/ship", `{"v":{"ship":%s}}`},
			{"a map's entry", "/by_key/a", `{"v":{"by_key":{"a":%s}}}`},
			{"a pointer's target two levels down", "/holder/signed", `{"v":{"holder":{"signed":%s}}}`},
		} {
			named := fmt.Sprintf(object.merge, `{"title":"x"}`)
			leftOut := fmt.Sprintf(object.merge, `{"note":"x"}`)
			required := &mrRefusal{"/v" + object.pointer + "/title", `member "title" at ` + object.pointer + `/title is required on patch`}
			cases = append(cases,
				mrAbsentMerge{name: object.name + " the document lacks, its required member named", merge: named, stored: lacking,
					want: withMember(t, lacking, object.pointer, filled)},
				mrAbsentMerge{name: object.name + " the document lacks, its required member left out", merge: leftOut, stored: lacking,
					refused: required, decidedByRow: true},
				mrAbsentMerge{name: object.name + " the document holds, its required member named", merge: named, stored: holding,
					want: withMember(t, holding, object.pointer, `{"title":"x"}`)},
				mrAbsentMerge{name: object.name + " the document holds, its required member left out", merge: leftOut, stored: holding,
					want: withMember(t, holding, object.pointer, `{"title":"t","note":"x"}`), decidedByRow: true},
			)
		}
		cases = append(cases,
			mrAbsentMerge{name: "a map's entry, the document lacking the map", merge: `{"v":{"by_key":{"a":{"title":"x"}}}}`, stored: bare,
				want: withMember(t, bare, "/by_key", `{"a":`+filled+`}`)},
			mrAbsentMerge{name: "a pointer's target two levels down, the document lacking its parent", merge: `{"v":{"holder":{"signed":{"title":"x"}}}}`, stored: bare,
				want: withMember(t, bare, "/holder", `{"signed":`+filled+`}`)},
			mrAbsentMerge{name: "a pointer's target two levels down, the document lacking its parent, its required member left out", merge: `{"v":{"holder":{"signed":{"note":"x"}}}}`, stored: bare,
				refused: &mrRefusal{"/v/holder/signed/title", `member "title" at /holder/signed/title is required on patch`}, decidedByRow: true},
		)
		document := kit.Column[map[string]any]("v")
		declared := []quarry.Option{quarry.ColumnType("v", core.SQLJSONB)}
		checkAbsentMerges[mrAbsent](t, b, kit.RuleTable{Name: "mr_absent", Column: document}, cases)
		checkAbsentMerges[mrAbsent](t, b, kit.RuleTable{Name: "mr_absent_declared", Column: document, Opts: declared}, cases)
	})
}

// mrSparse leaves a member out of its document where it is empty.
type mrSparse struct {
	Name   string `json:"name"`
	Secret string `json:"secret,omitempty"`
}

// memberRulesPolicyJudgesAMergeWrittenWhole holds a merge that writes its
// object whole, into a NULL column or where the stored document holds no
// object, to the patch's policy: a member its type's defaults write, which
// the merge does not name, refuses the update where a whole write of it is
// refused (E2084, E2085), writing nothing, on every path
// checkAbsentMerges runs. The same merge into a stored object leaves that
// member as it is, and a member the type leaves out is not written.
func memberRulesPolicyJudgesAMergeWrittenWhole(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		forbid := func(pattern string) []patch.PolicyOption {
			options := []patch.PolicyOption{patch.ForbidPaths(pattern)}
			return options
		}
		allow := func(pattern string, values ...any) []patch.PolicyOption {
			options := []patch.PolicyOption{patch.ConstrainValues(pattern, patch.ValueConstraint{AllowedValues: values})}
			return options
		}
		const noDocument = "the field holds no document, so the merge writes its object whole: "

		stored := `{"title":"t","mode":"m","note":"n"}`
		title := `{"v":{"title":"x"}}`
		merged := `{"title":"x","mode":"m","note":"n"}`
		forbidden := &mrRefusal{"/v/note", noDocument + "path '/v/note' is forbidden by policy"}
		constrained := &mrRefusal{"/v/mode", noDocument}
		checkAbsentMerges[*mrSigned](t, b, kit.RuleTable{Name: "mr_policy_field", Column: document}, []mrAbsentMerge{
			{name: "a forbidden member, into NULL", merge: title, policy: forbid("/v/note"),
				refused: forbidden, code: quarryerr.CodePatchPolicyForbidden, decidedByRow: true},
			{name: "a forbidden member, into a stored document", merge: title, stored: stored, policy: forbid("/v/note"),
				want: merged, decidedByRow: true},
			{name: "a default the policy does not allow, into NULL", merge: title, policy: allow("/v/mode", "manual"),
				refused: constrained, code: quarryerr.CodePatchPolicyValue, decidedByRow: true},
			{name: "a default the policy does not allow, into a stored document", merge: title, stored: stored, policy: allow("/v/mode", "manual"),
				want: merged, decidedByRow: true},
			{name: "a default the policy allows, into NULL", merge: title, policy: allow("/v/mode", "auto"),
				want: `{"title":"x","mode":"auto","note":""}`},
		})
		checkAbsentMerges[*mrSparse](t, b, kit.RuleTable{Name: "mr_policy_sparse", Column: document}, []mrAbsentMerge{
			{name: "a forbidden member the type leaves out, into NULL", merge: `{"v":{"name":"x"}}`, policy: forbid("/v/secret"),
				want: `{"name":"x"}`},
			{name: "a constrained member the type leaves out, into NULL", merge: `{"v":{"name":"x"}}`, policy: allow("/v/secret", "s"),
				want: `{"name":"x"}`},
		})

		holding := `{"ship":{"title":"t","mode":"m"},"by_key":{"a":{"title":"t","mode":"m"}},"holder":{"signed":{"title":"t","mode":"m"}}}`
		lacking := `{"ship":null,"by_key":{"b":{"title":"b","mode":"m","note":""}},"holder":{"signed":null}}`
		var below []mrAbsentMerge
		for _, object := range []struct{ name, pointer, pattern, merge string }{
			{"a pointer's target", "/ship", "/v/ship/mode", `{"v":{"ship":{"title":"x"}}}`},
			{"a map's entry", "/by_key/a", "/v/by_key/*/mode", `{"v":{"by_key":{"a":{"title":"x"}}}}`},
			{"a pointer's target two levels down", "/holder/signed", "/v/holder/*/mode", `{"v":{"holder":{"signed":{"title":"x"}}}}`},
		} {
			reason := "the document holds no object at " + object.pointer + ", so the merge writes it whole: "
			member := "/v" + object.pointer + "/mode"
			merged := withMember(t, holding, object.pointer, `{"title":"x","mode":"m"}`)
			below = append(below,
				mrAbsentMerge{name: object.name + " the document lacks, a member forbidden", merge: object.merge, stored: lacking, policy: forbid(object.pattern),
					refused: &mrRefusal{member, reason + "path '" + member + "' is forbidden by policy"}, code: quarryerr.CodePatchPolicyForbidden, decidedByRow: true},
				mrAbsentMerge{name: object.name + " the document lacks, a default not allowed", merge: object.merge, stored: lacking, policy: allow(object.pattern, "manual"),
					refused: &mrRefusal{member, reason}, code: quarryerr.CodePatchPolicyValue, decidedByRow: true},
				mrAbsentMerge{name: object.name + " the document holds, a member forbidden", merge: object.merge, stored: holding, policy: forbid(object.pattern),
					want: merged, decidedByRow: true},
				mrAbsentMerge{name: object.name + " into NULL, a member forbidden", merge: object.merge, policy: forbid(object.pattern),
					refused: &mrRefusal{member, noDocument}, code: quarryerr.CodePatchPolicyForbidden, decidedByRow: true},
			)
		}
		checkAbsentMerges[*mrAbsent](t, b, kit.RuleTable{Name: "mr_policy_below", Column: document}, below)
		declared := []quarry.Option{quarry.ColumnType("v", core.SQLJSONB)}
		checkAbsentMerges[*mrAbsent](t, b, kit.RuleTable{Name: "mr_policy_declared", Column: document, Opts: declared}, below)
	})
}

// checkAbsentMerges updates row a, holding each case's stored document,
// with its merge, by a plain update, one skipping unchanged rows and a
// judged one, and holds what each stores, or its refusal, to the case's;
// ApplyValidatedPatch and ComposedPatch.Apply of the stored row agree. An
// update batch refuses a merge only the stored row decides (E2070) and
// writes the rest.
func checkAbsentMerges[V any](t *testing.T, b kit.SQLBackend, table kit.RuleTable, cases []mrAbsentMerge) {
	t.Run(table.Name, func(t *testing.T) {
		r, db := kit.RuleRows[V](t, b, table)
		w := kit.RuleWriter[V]{Backend: b, DB: db, Resource: r, Table: table}
		judge := &kit.Judgments[kit.RuleRow[V]]{}
		updates := []struct {
			name string
			opts []quarry.UpdateOption
		}{
			{"an update", nil},
			{"an update skipping unchanged rows", []quarry.UpdateOption{quarry.SkipUnchanged()}},
			{"a judged update", []quarry.UpdateOption{quarry.Judge(judge.Judge)}},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				policy, err := patch.NewPatchPolicyConstraints(tt.policy...)
				require.NoError(t, err)
				parsed, err := w.Parse(tt.merge, quarry.WithPatchConstraints(policy))
				require.NoError(t, err, "only the stored row tells whether the merge writes its object whole")
				column, document := tt.column()
				for _, update := range updates {
					t.Run(update.name, func(t *testing.T) {
						w.Hold(t, kit.RuleStored{ID: "a", Value: column})
						before := w.Held(t)
						_, err := r.Update(t.Context(), parsed, quarry.ByID("a"), quarry.Scope{}, update.opts...)
						if tt.refused != nil {
							tt.assertRefused(t, err)
							assert.Equal(t, before, w.Held(t), "nothing is written")
							return
						}
						require.NoError(t, err)
						assert.Equal(t, kit.Spelled(t, tt.want), kit.Spelled(t, w.Held(t).Text))
					})
				}
				t.Run("ApplyValidatedPatch", func(t *testing.T) {
					applied, err := r.ApplyValidatedPatch(parsed, w.Decoded(t, document))
					if tt.refused != nil {
						tt.assertRefused(t, err)
						return
					}
					require.NoError(t, err)
					assert.Equal(t, w.Decoded(t, tt.want).V, applied.V)
				})
				t.Run("ComposedPatch.Apply", func(t *testing.T) {
					composed, err := patch.ComposePatch(parsed)
					require.NoError(t, err)
					rowWrite, err := composed.Apply(func(string) (any, bool) { return column, true })
					if tt.refused != nil {
						tt.assertRefused(t, err)
						return
					}
					require.NoError(t, err)
					require.Len(t, rowWrite.Values, 1)
					text, ok := rowWrite.Values[0].(string)
					require.True(t, ok, "%T is no document text", rowWrite.Values[0])
					assert.Equal(t, kit.Spelled(t, tt.want), kit.Spelled(t, text))
				})
				t.Run("an update batch", func(t *testing.T) {
					w.Hold(t, kit.RuleStored{ID: "a", Value: column})
					before := w.Held(t)
					_, err := r.UpdateBatch(t.Context(), []quarry.RowUpdate{{Key: quarry.Key{"a"}, Patch: parsed}}, quarry.Scope{})
					if tt.decidedByRow {
						refusal := requestRefusal(t, err)
						assert.Equal(t, quarryerr.CodeOpNotSQLCompilable.String(), refusal.Code, refusal.Message)
						assert.Equal(t, before, w.Held(t), "nothing is written")
						return
					}
					require.NoError(t, err)
					assert.Equal(t, kit.Spelled(t, tt.want), kit.Spelled(t, w.Held(t).Text))
				})
			})
		}
	})
}

// mrViolation is a body that breaks constraint of the member at member,
// whose limit is limit. wholly marks one a merge cannot send: its null
// deletes the member.
type mrViolation struct {
	name, body, member, constraint, limit string
	wholly                                bool
}

// memberRulesHoldConstraintsOnEveryPath holds a document's members to
// their constraint tags, as a column's, on every write that sets one: a
// create, a replace, a JSON Patch of the column and a Go value of each,
// ServerMergePatchMap's included, set it whole; a merge sets the members
// it names, and a JSON Patch below the document the member it names. A member a write leaves out, or a type
// leaves out when empty, is not checked. Each is E2077 naming the member's
// path, the constraint error a column's is, and nothing is written; under
// WithPatchFindings a patch's is a finding of the constraint.
func memberRulesHoldConstraintsOnEveryPath(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		seed := `{"mode":"auto","tags":["a"],"inner":{"level":1}}`
		table := kit.RuleTable{Name: "mr_bounded", Column: document, Opts: []quarry.Option{memberPaths()}, Seed: seed}
		r, db := kit.RuleRows[mrBounded](t, b, table)
		w := kit.RuleWriter[mrBounded]{Backend: b, DB: db, Resource: r, Table: table}

		t.Run("within the constraints", func(t *testing.T) {
			whole := `{"mode":"manual","code":"ab","count":9,"tags":["b","c"],"inner":{"level":3},"lines":[{"level":1},{"level":3}]}`
			for _, path := range mrPaths[mrBounded]() {
				t.Run(path.Name, func(t *testing.T) {
					w.Reset(t, path.Seeded)
					require.NoError(t, path.Write(t, w, whole))
					assert.JSONEq(t, whole, w.Held(t).Read)
				})
			}
		})

		violations := []mrViolation{
			{name: "enum", body: `{"mode":"x","tags":["a"]}`, member: "/v/mode", constraint: core.ConstraintEnum, limit: "auto,manual"},
			{name: "minlen", body: `{"code":"a","tags":["a"]}`, member: "/v/code", constraint: core.ConstraintMinLen, limit: "2"},
			{name: "maxlen", body: `{"code":"abcde","tags":["a"]}`, member: "/v/code", constraint: core.ConstraintMaxLen, limit: "4"},
			{name: "min", body: `{"count":-1,"tags":["a"]}`, member: "/v/count", constraint: core.ConstraintMin, limit: "1"},
			{name: "max", body: `{"count":10,"tags":["a"]}`, member: "/v/count", constraint: core.ConstraintMax, limit: "9"},
			{name: "minitems", body: `{"tags":[]}`, member: "/v/tags", constraint: core.ConstraintMinItems, limit: "1"},
			{name: "minitems of a null", body: `{"tags":null}`, member: "/v/tags", constraint: core.ConstraintMinItems, limit: "1", wholly: true},
			{name: "maxitems", body: `{"tags":["a","b","c"]}`, member: "/v/tags", constraint: core.ConstraintMaxItems, limit: "2"},
			{name: "an element's enum", body: `{"tags":["z"]}`, member: "/v/tags", constraint: core.ConstraintEnum, limit: "a,b,c"},
			{name: "a nested member's max", body: `{"tags":["a"],"inner":{"level":4}}`, member: "/v/inner/level", constraint: core.ConstraintMax, limit: "3"},
			{name: "minitems of a list of structs", body: `{"tags":["a"],"lines":[{"level":1}]}`, member: "/v/lines", constraint: core.ConstraintMinItems, limit: "2"},
			{name: "maxitems of a list of structs", body: `{"tags":["a"],"lines":[{"level":1},{"level":1},{"level":1},{"level":1}]}`, member: "/v/lines", constraint: core.ConstraintMaxItems, limit: "3"},
		}
		for _, violation := range violations {
			t.Run(violation.name, func(t *testing.T) {
				for _, path := range mrPaths[mrBounded]() {
					if violation.wholly && path.Name == "merge into NULL" {
						continue
					}
					t.Run(path.Name, func(t *testing.T) {
						w.Reset(t, path.Seeded)
						before := w.Count(t)
						err := path.Write(t, w, violation.body)
						assertViolation(t, err, violation)
						assert.Equal(t, before, w.Count(t), "nothing is written")
						switch {
						case path.Name == "merge into NULL":
							assert.Equal(t, "NULL", w.Held(t).Text, "nothing is written")
						case path.Seeded:
							assert.JSONEq(t, seed, w.Held(t).Read, "nothing is written")
						}
					})
				}
				t.Run("ServerMergePatchMap of a Go value", func(t *testing.T) {
					w.Reset(t, true)
					_, err := r.Table().ServerMergePatchMap(map[string]any{"v": w.Decoded(t, violation.body).V})
					assertViolation(t, err, violation)
				})
				writes := []struct{ name, body string }{{"JSON Patch below the document", memberPatch(t, violation)}}
				if !violation.wholly {
					writes = append(writes, struct{ name, body string }{"merge", `{"v":` + violation.body + `}`})
				}
				for _, write := range writes {
					t.Run(write.name, func(t *testing.T) {
						w.Reset(t, true)
						before := w.Held(t)
						err := w.PatchRow(t, write.body)
						assertViolation(t, err, violation)
						assert.Equal(t, before, w.Held(t), "nothing is written")
						parsed, err := w.Parse(write.body, quarry.WithPatchFindings())
						require.NoError(t, err)
						findings := parsed.Findings()
						require.Len(t, findings, 1)
						assert.Equal(t, violation.constraint, findings[0].Constraint)
						assert.Equal(t, violation.limit, findings[0].Limit)
						assert.Equal(t, violation.member, findings[0].Err.Path)
						assert.Empty(t, findings[0].Member)
					})
				}
			})
		}
	})
}

// memberRulesCountOnlyAListThatIsThere holds a list its type leaves out
// when it is empty to its element counts only while it is there: a null
// for it, in a whole write or a merge, leaves it out or deletes it, as a
// JSON Patch remove does, and is no finding. A patch that sets the member
// to an empty list, or a JSON Patch that sets it to null, is refused as
// one the type never writes, a finding with its member under
// WithPatchFindings: a merge's null or a remove says the same and is
// accepted.
func memberRulesCountOnlyAListThatIsThere(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		seed := `{"mode":"auto","tags":["a"],"lines":[{"level":1},{"level":2}]}`
		without := `{"mode":"auto","tags":["a"]}`
		table := kit.RuleTable{Name: "mr_bounded_left_out", Column: document, Opts: []quarry.Option{memberPaths()}, Seed: seed}
		r, db := kit.RuleRows[mrBounded](t, b, table)
		w := kit.RuleWriter[mrBounded]{Backend: b, DB: db, Resource: r, Table: table}

		t.Run("a whole write's null leaves it out", func(t *testing.T) {
			for _, path := range mrPaths[mrBounded]() {
				t.Run(path.Name, func(t *testing.T) {
					w.Reset(t, path.Seeded)
					require.NoError(t, path.Write(t, w, `{"mode":"auto","tags":["a"],"lines":null}`))
					assert.JSONEq(t, without, w.Held(t).Read)
				})
			}
		})
		deletes := []struct{ name, body string }{
			{"a merge's null deletes it", `{"v":{"lines":null}}`},
			{"a JSON Patch remove deletes it", `[{"op":"remove","path":"/v/lines"}]`},
		}
		for _, tt := range deletes {
			t.Run(tt.name, func(t *testing.T) {
				w.Reset(t, true)
				parsed, err := w.Parse(tt.body, quarry.WithPatchFindings())
				require.NoError(t, err)
				assert.Empty(t, parsed.Findings())
				require.NoError(t, w.PatchRow(t, tt.body))
				assert.JSONEq(t, without, w.Held(t).Read)
			})
		}
		neverWritten := []struct{ name, body, reason string }{
			{"a merge's empty list", `{"v":{"lines":[]}}`, "use null to delete it"},
			{"a JSON Patch replace with an empty list", `[{"op":"replace","path":"/v/lines","value":[]}]`, "remove it instead"},
			{"a JSON Patch replace with null", `[{"op":"replace","path":"/v/lines","value":null}]`, "remove it instead"},
			{"a JSON Patch add of null", `[{"op":"add","path":"/v/lines","value":null}]`, "remove it instead"},
		}
		for _, tt := range neverWritten {
			t.Run(tt.name, func(t *testing.T) {
				w.Reset(t, true)
				err := w.PatchRow(t, tt.body)
				assertRefused(t, err, mrRefusal{"/v/lines", tt.reason})
				parsed, err := w.Parse(tt.body, quarry.WithPatchFindings())
				require.NoError(t, err)
				findings := parsed.Findings()
				require.Len(t, findings, 1)
				assert.Equal(t, "/v/lines", findings[0].Member)
				assert.JSONEq(t, seed, w.Held(t).Read, "nothing is written")
			})
		}
	})
}

// memberRulesRefuseWhatTheTypeDoesNotTake refuses a member a document's
// type does not declare, and a value its member's type does not take, at
// the member and in the API's words, never the type's name: on every
// write that sets the document whole from a body, a JSON Patch operation
// below it and a merge into it. Neither is a finding, so a parse under
// WithPatchFindings refuses with the same error, and nothing is written.
func memberRulesRefuseWhatTheTypeDoesNotTake(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		seed := `{"name":"s","limit":1,"lines":[{"sku":"s"}],"by_key":{"k":{"sku":"s"}}}`
		unknown := func(path, name string) mrRefusal {
			refusal := mrRefusal{path, `unknown member "` + name + `"`}
			return refusal
		}
		mistyped := mrRefusal{"/v/limit", "expected an integer, got a string"}

		table := kit.RuleTable{Name: "mr_plain", Column: document, Seed: seed}
		r, db := kit.RuleRows[mrPlain](t, b, table)
		w := kit.RuleWriter[mrPlain]{Backend: b, DB: db, Resource: r, Table: table}
		whole := []struct {
			body string
			want mrRefusal
		}{
			{`{"name":"n","colour":"red"}`, unknown("/v/colour", "colour")},
			{`{"name":"n","lines":[{"sku":"a"},{"skuu":"b"}]}`, unknown("/v/lines/1/skuu", "skuu")},
			{`{"name":"n","by_key":{"k":{"skuu":"b"}}}`, unknown("/v/by_key/k/skuu", "skuu")},
			{`{"name":"n","limit":"ten"}`, mistyped},
		}
		for _, tt := range whole {
			t.Run(tt.body, func(t *testing.T) {
				for _, path := range mrPaths[mrPlain]() {
					// A Go value holds only what its type declares.
					if path.operation == "" {
						continue
					}
					t.Run(path.Name, func(t *testing.T) {
						w.Reset(t, path.Seeded)
						before := w.Count(t)
						err := path.Write(t, w, tt.body)
						assertNotTaken(t, err, tt.want)
						assert.Equal(t, before, w.Count(t), "nothing is written")
					})
				}
			})
		}

		members := kit.RuleTable{Name: "mr_plain_members", Column: document, Opts: []quarry.Option{memberPaths()}, Seed: seed}
		r, db = kit.RuleRows[mrPlain](t, b, members)
		w = kit.RuleWriter[mrPlain]{Backend: b, DB: db, Resource: r, Table: members}
		below := []struct {
			name, body string
			want       mrRefusal
		}{
			{"an add of an undeclared member", `[{"op":"add","path":"/v/colour","value":"red"}]`, unknown("/v/colour", "colour")},
			{"a replace below an undeclared member", `[{"op":"replace","path":"/v/lines/0/skuu/x","value":1}]`, unknown("/v/lines/0/skuu", "skuu")},
			{"a remove of an undeclared member", `[{"op":"remove","path":"/v/colour"}]`, unknown("/v/colour", "colour")},
			{"a replace of a list's element", `[{"op":"replace","path":"/v/lines/0","value":{"skuu":"b"}}]`, unknown("/v/lines/0/skuu", "skuu")},
			{"an add of a map's entry", `[{"op":"add","path":"/v/by_key/j","value":{"skuu":"b"}}]`, unknown("/v/by_key/j/skuu", "skuu")},
			{"a replace with another type's value", `[{"op":"replace","path":"/v/limit","value":"ten"}]`, mistyped},
			{"a merge of an undeclared member", `{"v":{"colour":"red"}}`, unknown("/v/colour", "colour")},
			{"a merge of a list", `{"v":{"lines":[{"skuu":"b"}]}}`, unknown("/v/lines/0/skuu", "skuu")},
			{"a merge of a map's entry", `{"v":{"by_key":{"k":{"skuu":"b"}}}}`, unknown("/v/by_key/k/skuu", "skuu")},
			{"a merge of another type's value", `{"v":{"limit":"ten"}}`, mistyped},
		}
		for _, tt := range below {
			t.Run(tt.name, func(t *testing.T) {
				w.Reset(t, true)
				before := w.Held(t)
				err := w.PatchRow(t, tt.body)
				assertNotTaken(t, err, tt.want)
				_, judged := w.Parse(tt.body, quarry.WithPatchFindings())
				require.Error(t, judged)
				assert.Equal(t, err.Error(), judged.Error(), "it is no finding")
				assert.Equal(t, before, w.Held(t), "nothing is written")
			})
		}
	})
}

// memberRulesHoldAnArrayToItsLength refuses a fixed-size array of another
// length than its type's, which a decode would cut or fill with zeros, at
// the array and in the API's words: on every write that sets the document
// whole from a body, a JSON Patch operation below it and a merge into it.
// It is no finding, so a parse under WithPatchFindings refuses with the
// same error, and nothing is written. An array of its length is stored as
// sent.
func memberRulesHoldAnArrayToItsLength(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		seed := `{"name":"s","pair":[1,2],"cells":[[3,4]],"by_key":{"k":[5,6]}}`
		resized := func(path string, got int) mrRefusal {
			refusal := mrRefusal{path, fmt.Sprintf("expected exactly 2 elements, got %d", got)}
			return refusal
		}
		assertResized := func(t *testing.T, err error, want mrRefusal) {
			t.Helper()
			assertNotTaken(t, err, want)
			assert.NotContains(t, err.Error(), "[2]int")
		}

		table := kit.RuleTable{Name: "mr_sized", Column: document, Seed: seed}
		r, db := kit.RuleRows[mrSized](t, b, table)
		w := kit.RuleWriter[mrSized]{Backend: b, DB: db, Resource: r, Table: table}
		whole := []struct {
			body string
			want mrRefusal
		}{
			{`{"name":"n","pair":[1,2,3]}`, resized("/v/pair", 3)},
			{`{"name":"n","pair":[1]}`, resized("/v/pair", 1)},
			{`{"name":"n","pair":[1,2],"cells":[[1,2],[3]]}`, resized("/v/cells/1", 1)},
			{`{"name":"n","pair":[1,2],"by_key":{"k":[1,2,3]}}`, resized("/v/by_key/k", 3)},
		}
		for _, tt := range whole {
			t.Run(tt.body, func(t *testing.T) {
				for _, path := range mrPaths[mrSized]() {
					// A Go value holds an array at its length.
					if path.operation == "" {
						continue
					}
					t.Run(path.Name, func(t *testing.T) {
						w.Reset(t, path.Seeded)
						before := w.Count(t)
						err := path.Write(t, w, tt.body)
						assertResized(t, err, tt.want)
						assert.Equal(t, before, w.Count(t), "nothing is written")
					})
				}
			})
		}
		t.Run("an array of its length is stored as sent", func(t *testing.T) {
			sent := `{"name":"n","pair":[7,8],"cells":[[1,2]],"by_key":{"k":[3,4]}}`
			for _, path := range mrPaths[mrSized]() {
				t.Run(path.Name, func(t *testing.T) {
					w.Reset(t, path.Seeded)
					require.NoError(t, path.Write(t, w, sent))
					assert.JSONEq(t, sent, w.Held(t).Read)
				})
			}
		})

		members := kit.RuleTable{Name: "mr_sized_members", Column: document, Opts: []quarry.Option{memberPaths()}, Seed: seed}
		r, db = kit.RuleRows[mrSized](t, b, members)
		w = kit.RuleWriter[mrSized]{Backend: b, DB: db, Resource: r, Table: members}
		below := []struct {
			name, body string
			want       mrRefusal
		}{
			{"a replace of the array", `[{"op":"replace","path":"/v/pair","value":[1,2,3]}]`, resized("/v/pair", 3)},
			{"an add of a list's element", `[{"op":"add","path":"/v/cells/-","value":[1]}]`, resized("/v/cells/-", 1)},
			{"an add of a map's entry", `[{"op":"add","path":"/v/by_key/j","value":[1,2,3]}]`, resized("/v/by_key/j", 3)},
			{"a merge of the array", `{"v":{"pair":[1]}}`, resized("/v/pair", 1)},
			{"a merge of a list", `{"v":{"cells":[[1,2,3]]}}`, resized("/v/cells/0", 3)},
			{"a merge of a map's entry", `{"v":{"by_key":{"k":[1]}}}`, resized("/v/by_key/k", 1)},
		}
		for _, tt := range below {
			t.Run(tt.name, func(t *testing.T) {
				w.Reset(t, true)
				before := w.Held(t)
				err := w.PatchRow(t, tt.body)
				assertResized(t, err, tt.want)
				_, judged := w.Parse(tt.body, quarry.WithPatchFindings())
				require.Error(t, judged)
				assert.Equal(t, err.Error(), judged.Error(), "it is no finding")
				assert.Equal(t, before, w.Held(t), "nothing is written")
			})
		}
	})
}

// assertNotTaken holds err to want: an E2077 at its path whose message
// ends with its reason, naming no Go type.
func assertNotTaken(t *testing.T, err error, want mrRefusal) {
	t.Helper()
	refusal := requestRefusal(t, err)
	assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code, refusal.Message)
	assert.Equal(t, want.path, refusal.Path, refusal.Message)
	assert.Contains(t, refusal.Message, "'"+want.path+"'")
	assert.True(t, strings.HasSuffix(refusal.Message, ": "+want.reason), refusal.Message)
	assert.NotContains(t, refusal.Message, "mrPlain")
}

// memberPatch is the JSON Patch that replaces the member violation names
// with the value its body gives it.
func memberPatch(t *testing.T, violation mrViolation) string {
	t.Helper()
	tokens, err := core.ParsePointer(violation.member)
	require.NoError(t, err)
	value := kit.Spelled(t, violation.body)
	for _, token := range tokens[1:] {
		object, ok := value.(map[string]any)
		require.True(t, ok)
		value = object[token]
	}
	text, err := json.Marshal(value)
	require.NoError(t, err)
	operations := `[{"op":"replace","path":"` + violation.member + `","value":` + string(text) + `}]`
	return operations
}

// assertViolation holds err to the E2077 of violation: its member's path,
// and a constraint error of its constraint and limit.
func assertViolation(t *testing.T, err error, violation mrViolation) {
	t.Helper()
	refusal := requestRefusal(t, err)
	assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code, refusal.Message)
	assert.Equal(t, violation.member, refusal.Path, refusal.Message)
	broken, ok := errors.AsType[*patch.ConstraintError](err)
	require.True(t, ok, "a constraint error: %v", err)
	assert.Equal(t, violation.constraint, broken.Constraint)
	assert.Equal(t, violation.limit, broken.Limit)
}

// memberRulesOpenAFixedSizeArrayLeftOut writes a fixed-size array of
// structs held by value that a write leaves out, or sends as null, as its
// elements, each an object that names no member: its elements' defaults
// fill it, and it is refused for each member they require, at the member,
// as a finding with its member under WithPatchFindings. A list's element
// sent as null is so too. A Go value carries every element.
func memberRulesOpenAFixedSizeArrayLeftOut(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		seed := `{"name":"s","themes":[{"theme":"s"},{"theme":"t"}],"pair":[{"sku":"s","qty":5},{"sku":"t","qty":6}]}`
		const (
			pair        = `[{"sku":"a"},{"sku":"b"}]`
			filled      = `{"name":"n","themes":[{"theme":"light"},{"theme":"light"}],"pair":[{"sku":"a","qty":1},{"sku":"b","qty":1}]}`
			goValues    = `{"name":"n","themes":[{"theme":""},{"theme":""}],"pair":[{"sku":"a","qty":0},{"sku":"b","qty":0}]}`
			goZeroPair  = `{"name":"n","themes":[{"theme":""},{"theme":""}],"pair":[{"sku":"","qty":0},{"sku":"","qty":0}]}`
			goZeroCells = `{"name":"n","themes":[{"theme":""},{"theme":""}],"pair":[{"sku":"a","qty":0},{"sku":"b","qty":0}],"cells":[[{"sku":"","qty":0},{"sku":"","qty":0}]]}`
		)
		stored := map[string]string{"create": filled, "replace": filled, "patch": filled, "": goValues}
		refusedEverywhere := func(member string) map[string]mrRefusal {
			refusal := mrRefusal{"/v" + member, `member "sku" at ` + member + ` is required on`}
			refused := map[string]mrRefusal{"create": refusal, "replace": refusal, "patch": refusal}
			return refused
		}
		// A merge's null deletes the member, which its type writes again.
		deleted := func(member string) map[string]mrStored {
			refusal := mrRefusal{"/v/" + member, `deleting member "` + member + `": it is written again as its zero value`}
			paths := map[string]mrStored{"merge into NULL": {refused: map[string]mrRefusal{"patch": refusal}}}
			return paths
		}
		table := kit.RuleTable{Name: "mr_slotted", Column: document, Seed: seed}
		checkMemberRules[mrSlotted](t, b, table, []mrStored{
			{body: `{"name":"n","pair":` + pair + `}`, stored: stored},
			{body: `{"name":"n","themes":null,"pair":` + pair + `}`, stored: stored, paths: deleted("themes")},
			{body: `{"name":"n"}`, refused: refusedEverywhere("/pair/0/sku"), stored: map[string]string{"": goZeroPair}},
			{body: `{"name":"n","pair":null}`, refused: refusedEverywhere("/pair/0/sku"), stored: map[string]string{"": goZeroPair}, paths: deleted("pair")},
			{body: `{"name":"n","pair":` + pair + `,"cells":[null]}`, refused: refusedEverywhere("/cells/0/0/sku"), stored: map[string]string{"": goZeroCells}},
		})

		members := kit.RuleTable{Name: "mr_slotted_members", Column: document, Opts: []quarry.Option{memberPaths()}, Seed: seed}
		checkMemberWrites[mrSlotted](t, b, members, []memberWrite{
			{"the array sent as null", `[{"op":"replace","path":"/v/themes","value":null}]`,
				withMember(t, seed, "/themes", `[{"theme":"light"},{"theme":"light"}]`)},
			{"the array in part", `[{"op":"replace","path":"/v/pair","value":[{"sku":"x"},{"sku":"y","qty":2}]}]`,
				withMember(t, seed, "/pair", `[{"sku":"x","qty":1},{"sku":"y","qty":2}]`)},
		})
		t.Run("a JSON Patch null of an array whose elements require a member", func(t *testing.T) {
			r, db := kit.RuleRows[mrSlotted](t, b, members)
			w := kit.RuleWriter[mrSlotted]{Backend: b, DB: db, Resource: r, Table: members}
			w.Reset(t, true)
			before := w.Held(t)
			const operations = `[{"op":"replace","path":"/v/pair","value":null}]`
			err := w.PatchRow(t, operations)
			assertRefused(t, err, mrRefusal{"/v/pair/0/sku", `member "sku" at /pair/0/sku is required on patch`})
			parsed, err := r.Table().ParsePatch([]byte(operations), quarry.WithPatchFindings())
			require.NoError(t, err)
			var found []string
			for _, finding := range parsed.Findings() {
				found = append(found, finding.Member)
			}
			assert.Equal(t, []string{"/v/pair/0/sku", "/v/pair/1/sku"}, found)
			assert.Equal(t, before, w.Held(t), "nothing is written")
		})
	})
}

// memberRulesNeedADateValue refuses a whole write that leaves out a member
// whose zero value a document holds by no value, a rowtype.Date's, or sends
// it as null, as a member that needs a value, and as a finding with its
// member under WithPatchFindings; its default, a date's text as written,
// is its value where it has one.
func memberRulesNeedADateValue(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		seed := `{"name":"s","when":"2026-01-01","due":"2026-02-01"}`
		dated := `{"name":"n","when":"2026-12-18","due":"2027-01-01"}`
		needed := mrRefusal{"/v/when", `member "when" needs a value`}
		needs := map[string]mrRefusal{"create": needed, "replace": needed, "patch": needed}
		goValue := mrRefusal{"/v", "invalid civil date"}
		// A Go value holds a date's zero value, which neither encodes nor
		// decodes from null; a merge decodes the null it sends.
		checkMemberRules[mrDated](t, b, kit.RuleTable{Name: "mr_dated", Column: document, Seed: seed}, []mrStored{
			{body: `{"name":"n","when":"2026-12-18"}`, stored: map[string]string{"create": dated, "replace": dated, "patch": dated},
				refused: map[string]mrRefusal{"": goValue}},
			{body: `{"name":"n"}`, refused: withGoValue(needs, goValue)},
			{body: `{"name":"n","when":null}`, refused: needs, skip: []string{""},
				paths: map[string]mrStored{"merge into NULL": {refused: map[string]mrRefusal{"patch": {"/v/when", "a civil date cannot be null"}}}}},
		})
		refused := kit.RuleTable{Name: "mr_dated_refused", Column: document, Opts: []quarry.Option{memberPaths()}, Seed: seed}
		checkMemberRefusals[mrDated](t, b, refused, []memberRefusal{
			{"a whole write without it", `[{"op":"replace","path":"/v","value":{"name":"n"}}]`, "/v/when"},
			{"a null for it", `[{"op":"replace","path":"/v/when","value":null}]`, "/v/when"},
		})
	})
}

// mrStamped holds members whose zero value a document holds by no value: a
// date, an address and a code of its own, at its top and in a struct held
// by value, a pointer's target and a map's entry.
type mrStamped struct {
	Name  string                    `json:"name"`
	When  rowtype.Date              `json:"when"`
	Addr  rowtype.Inet              `json:"addr"`
	Code  mrCode                    `json:"code"`
	Inner mrStampedInner            `json:"inner"`
	Extra *mrStampedInner           `json:"extra"`
	ByKey map[string]mrStampedInner `json:"by_key"`
}

// mrStampedInner holds them below mrStamped.
type mrStampedInner struct {
	Note string       `json:"note"`
	When rowtype.Date `json:"when"`
	Addr rowtype.Inet `json:"addr"`
	Code mrCode       `json:"code"`
}

// mrCode is a code whose own JSON refuses its zero value, as a type that
// checks what it writes does.
type mrCode string

func (c mrCode) MarshalJSON() ([]byte, error) {
	if c == "" {
		err := errors.New("a code is empty")
		return nil, err
	}
	data, err := json.Marshal(string(c))
	return data, err
}

// memberRulesMergeLeavesWhatItDoesNotName holds a merge patch into a stored
// typed document to the members it names: it writes those, at any depth,
// a pointer's target and a map's entry the document holds included, and
// leaves the rest as stored, though a member it leaves out has a zero
// value no document holds, declared JSON or not. Every Go applier leaves
// what the update stores. A merge into a NULL document, or into a pointer's
// target or a map's entry the document does not hold, writes its object
// whole, so a member it leaves out needs a value there, and nothing is
// written.
func memberRulesMergeLeavesWhatItDoesNotName(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		document := kit.Column[map[string]any]("v")
		inner := `{"note":"x","when":"2027-01-01","addr":"192.0.2.9","code":"z"}`
		seed := `{"name":"s","when":"2026-01-01","addr":"192.0.2.1","code":"c","inner":{"note":"n","when":"2026-01-02","addr":"192.0.2.2","code":"d"},` +
			`"extra":null,"by_key":{"a":{"note":"n","when":"2026-01-03","addr":"192.0.2.3","code":"e"}}}`
		merges := func(seed string) []memberWrite {
			writes := []memberWrite{
				{"a member at the top", `{"v":{"name":"x"}}`, withMember(t, seed, "/name", `"x"`)},
				{"each kind at the top", `{"v":{"when":"2027-01-01","addr":"192.0.2.9","code":"z"}}`,
					withMember(t, withMember(t, withMember(t, seed, "/when", `"2027-01-01"`), "/addr", `"192.0.2.9"`), "/code", `"z"`)},
				{"a member of a struct held by value", `{"v":{"inner":{"note":"x"}}}`, withMember(t, seed, "/inner/note", `"x"`)},
				{"a member of a map's entry the document holds", `{"v":{"by_key":{"a":{"note":"x"}}}}`, withMember(t, seed, "/by_key/a/note", `"x"`)},
				{"a pointer's target, whole", `{"v":{"extra":` + inner + `}}`, withMember(t, seed, "/extra", inner)},
				{"a map's entry, whole", `{"v":{"by_key":{"b":` + inner + `}}}`, withMember(t, seed, "/by_key/b", inner)},
			}
			return writes
		}
		declared := []quarry.Option{quarry.ColumnType("v", core.SQLJSONB)}
		checkStoredMerges[mrStamped](t, b, kit.RuleTable{Name: "mr_stamped", Column: document, Seed: seed}, merges(seed))
		checkStoredMerges[mrStamped](t, b, kit.RuleTable{Name: "mr_stamped_declared", Column: document, Opts: declared, Seed: seed}, merges(seed))

		t.Run("a part of what the document does not hold", func(t *testing.T) {
			table := kit.RuleTable{Name: "mr_stamped_absent", Column: document, Seed: seed}
			r, db := kit.RuleRows[mrStamped](t, b, table)
			w := kit.RuleWriter[mrStamped]{Backend: b, DB: db, Resource: r, Table: table}
			seeded := w.Decoded(t, seed)
			for _, tt := range []struct{ name, merge, member string }{
				{"a pointer's target", `{"v":{"extra":{"note":"x"}}}`, "/extra/addr"},
				{"a map's entry", `{"v":{"by_key":{"b":{"note":"x"}}}}`, "/by_key/b/addr"},
			} {
				t.Run(tt.name, func(t *testing.T) {
					w.Reset(t, true)
					before := w.Held(t)
					err := w.PatchRow(t, tt.merge)
					refusal := mrRefusal{"/v" + tt.member, `member "addr" at ` + tt.member + ` needs a value`}
					assertRefused(t, err, refusal)
					assert.Equal(t, before, w.Held(t), "nothing is written")
					parsed, err := w.Parse(tt.merge, quarry.WithPatchFindings())
					require.NoError(t, err)
					assert.Empty(t, parsed.Findings(), "only the stored row tells whether the merge writes the object whole")
					_, err = r.ApplyValidatedPatch(parsed, seeded)
					assertRefused(t, err, refusal)
				})
			}
		})

		t.Run("into NULL", func(t *testing.T) {
			table := kit.RuleTable{Name: "mr_stamped_null", Column: document, Seed: seed}
			r, db := kit.RuleRows[*mrStamped](t, b, table)
			w := kit.RuleWriter[*mrStamped]{Backend: b, DB: db, Resource: r, Table: table}
			w.Hold(t, kit.RuleStored{ID: "a"})
			err := w.PatchRow(t, `{"v":{"name":"x"}}`)
			assertRefused(t, err, mrRefusal{"/v/addr", `member "addr" needs a value`})
			assert.Equal(t, "NULL", w.Held(t).Text, "nothing is written")
			whole := withMember(t, withMember(t, seed, "/name", `"x"`), "/extra", inner)
			require.NoError(t, w.PatchRow(t, `{"v":`+whole+`}`))
			assert.JSONEq(t, whole, w.Held(t).Read)
		})
	})
}

// checkStoredMerges merges each write's merge patch into v of the seeded
// row a and holds what the update stores to what a replace of v with the
// write's whole document stores, the row's note kept. ApplyValidatedPatch
// of the seeded row and ComposedPatch.Apply of its document leave what the
// update stores. A batch decides no row's document, so it refuses a merge
// whose object, written whole into a NULL document, would be refused
// (E2070), and writes nothing.
func checkStoredMerges[V any](t *testing.T, b kit.SQLBackend, table kit.RuleTable, writes []memberWrite) {
	t.Run(table.Name, func(t *testing.T) {
		r, db := kit.RuleRows[V](t, b, table)
		w := kit.RuleWriter[V]{Backend: b, DB: db, Resource: r, Table: table}
		seeded := w.Decoded(t, table.Seed)
		note := kit.RuleNote
		seeded.Note = &note
		for _, write := range writes {
			t.Run(write.name, func(t *testing.T) {
				w.Reset(t, true)
				require.NoError(t, kit.ReplaceRow(t, w, write.whole), "the replace")
				replaced := w.Held(t)
				w.Reset(t, true)
				parsed, err := w.Parse(write.operations)
				require.NoError(t, err)
				_, err = r.Update(t.Context(), parsed, quarry.ByID("a"), quarry.Scope{})
				require.NoError(t, err)
				patched := w.Held(t)
				assert.Equal(t, kit.Spelled(t, replaced.Text), kit.Spelled(t, patched.Text), "it stores what a replace does: %s", patched.Text)
				assert.Equal(t, replaced.Read, patched.Read)
				assert.Equal(t, kit.RuleNote, w.Note(t), "it leaves the member it does not name")

				stored, err := r.Get(t.Context(), nil, quarry.Key{"a"}, quarry.Scope{})
				require.NoError(t, err)
				applied, err := r.ApplyValidatedPatch(parsed, seeded)
				require.NoError(t, err)
				assert.Equal(t, stored.Item, applied, "ApplyValidatedPatch leaves the row the update stores")
				composed, err := patch.ComposePatch(parsed)
				require.NoError(t, err)
				rowWrite, err := composed.Apply(func(string) (any, bool) { return table.Seed, true })
				require.NoError(t, err)
				require.Len(t, rowWrite.Values, 1)
				text, ok := rowWrite.Values[0].(string)
				require.True(t, ok, "%T is no document text", rowWrite.Values[0])
				assert.Equal(t, kit.Spelled(t, patched.Text), kit.Spelled(t, text), "ComposedPatch.Apply writes what the update stores")

				w.Reset(t, true)
				before := w.Held(t)
				_, err = r.UpdateBatch(t.Context(), []quarry.RowUpdate{{Key: quarry.Key{"a"}, Patch: parsed}}, quarry.Scope{})
				refusal := requestRefusal(t, err)
				assert.Equal(t, quarryerr.CodeOpNotSQLCompilable.String(), refusal.Code, refusal.Message)
				assert.Equal(t, before, w.Held(t), "nothing is written")
			})
		}
	})
}

// withGoValue is refused with a Go value's refusal.
func withGoValue(refused map[string]mrRefusal, refusal mrRefusal) map[string]mrRefusal {
	all := maps.Clone(refused)
	all[""] = refusal
	return all
}

// memberRulesDefineRefusals refuses, as the resource is declared, a
// document whose member rules no write could follow: a default that does
// not decode into its member, that breaks its constraints, or that leaves
// out a member its own type requires; a member required and defaulted on
// one operation; an operation that is none; default_on without a default;
// a constraint the member's type cannot hold, and one quarry cannot read.
func memberRulesDefineRefusals(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		provider, db := b.Open(t)
		b.Create(t, db, kit.SQLTable{Name: "mr_refused", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), kit.Column[map[string]any]("v"), kit.Column[*string]("note"),
		}})
		type (
			notJSON struct {
				Limit int `json:"limit" default:"ten"`
			}
			notDecoded struct {
				Limit int `json:"limit" default:"\"10\""`
			}
			breaksEnum struct {
				Mode string `json:"mode" enum:"a,b" default:"c"`
			}
			breaksMax struct {
				Count int `json:"count" max:"5" default:"6"`
			}
			leavesOutRequired struct {
				Line mrLine `json:"line" default:"{\"qty\":2}"`
			}
			requiredAndDefaulted struct {
				Name string `json:"name" required:"create,replace" default:"n" default_on:"replace"`
			}
			unknownOperation struct {
				Name string `json:"name" required:"delete"`
			}
			emptyOperations struct {
				Name string `json:"name" default:"n" default_on:""`
			}
			scopedWithoutDefault struct {
				Name string `json:"name" default_on:"create"`
			}
			enumOnNumber struct {
				Count int `json:"count" enum:"1,2"`
			}
			lengthOnNumber struct {
				Count int `json:"count" minlen:"1"`
			}
			countOnMap struct {
				Lines map[string]mrLine `json:"lines" minitems:"1"`
			}
			unreadableBound struct {
				Count int `json:"count" min:"abc"`
			}
		)
		cases := []struct {
			name, want string
			new        func() error
		}{
			{"a default that is no JSON", `default:"ten"`, func() error {
				_, err := quarry.New[kit.RuleRow[notJSON]](provider, "mr_refused")
				return err
			}},
			{"a default that does not decode", `default "10": on create: expected an integer, got a string`, func() error {
				_, err := quarry.New[kit.RuleRow[notDecoded]](provider, "mr_refused")
				return err
			}},
			{"a default that breaks an enum", `value "c" is not one of: a, b`, func() error {
				_, err := quarry.New[kit.RuleRow[breaksEnum]](provider, "mr_refused")
				return err
			}},
			{"a default that breaks a bound", `6 is greater than the maximum 5`, func() error {
				_, err := quarry.New[kit.RuleRow[breaksMax]](provider, "mr_refused")
				return err
			}},
			{"a default that leaves out a required member", `member "sku" at /line/sku is required on create`, func() error {
				_, err := quarry.New[kit.RuleRow[leavesOutRequired]](provider, "mr_refused")
				return err
			}},
			{"a member required and defaulted on one operation", `both required and defaulted on replace`, func() error {
				_, err := quarry.New[kit.RuleRow[requiredAndDefaulted]](provider, "mr_refused")
				return err
			}},
			{"an unknown operation", `unknown operation "delete"`, func() error {
				_, err := quarry.New[kit.RuleRow[unknownOperation]](provider, "mr_refused")
				return err
			}},
			{"no operation", `an operation is empty`, func() error {
				_, err := quarry.New[kit.RuleRow[emptyOperations]](provider, "mr_refused")
				return err
			}},
			{"default_on without a default", `default_on:"create" lists the operations of a default, but there is no default tag`, func() error {
				_, err := quarry.New[kit.RuleRow[scopedWithoutDefault]](provider, "mr_refused")
				return err
			}},
			{"an enum on a number", `enum lists strings`, func() error {
				_, err := quarry.New[kit.RuleRow[enumOnNumber]](provider, "mr_refused")
				return err
			}},
			{"a length bound on a number", `minlen and maxlen bound strings`, func() error {
				_, err := quarry.New[kit.RuleRow[lengthOnNumber]](provider, "mr_refused")
				return err
			}},
			{"an element count on a map", `minitems and maxitems bound arrays, not json`, func() error {
				_, err := quarry.New[kit.RuleRow[countOnMap]](provider, "mr_refused")
				return err
			}},
			{"a bound quarry cannot read", `min: "abc" is not a decimal number`, func() error {
				_, err := quarry.New[kit.RuleRow[unreadableBound]](provider, "mr_refused")
				return err
			}},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				err := c.new()
				require.Error(t, err)
				assert.Contains(t, err.Error(), c.want)
			})
		}
	})
}
