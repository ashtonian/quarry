//go:build integration

package rules

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// selfCoding codes itself as JSON: it holds members a and b, whose nulls it
// keeps, and its decoder refuses any other.
type selfCoding map[string]any

func (c selfCoding) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal(map[string]any(c))
	return data, err
}

func (c *selfCoding) UnmarshalJSON(data []byte) error {
	var members map[string]any
	err := json.Unmarshal(data, &members)
	if err != nil {
		return err
	}
	for name := range members {
		if name != "a" && name != "b" {
			err = fmt.Errorf("no member %q", name)
			return err
		}
	}
	*c = members
	return nil
}

// selfCodingHolder holds a selfCoding as a member, a map's entry and a
// member of an object the document may lack.
type selfCodingHolder struct {
	Name  string                `json:"name"`
	Own   *selfCoding           `json:"own,omitempty"`
	ByKey map[string]selfCoding `json:"by_key"`
	Under *selfCodingUnder      `json:"under"`
}

type selfCodingUnder struct {
	Own  selfCoding `json:"own"`
	Note string     `json:"note"`
}

// typedMembersMergeReplacesAValueThatCodesItself holds a merge patch's
// object for a value whose type codes itself, the field itself, a member,
// a map's entry or a member of an object the document may lack, to
// replacing the value whole, null members included, whatever the document
// holds there, while the document around it merges. Its own decoder judges
// the value, and refuses at parse what it does not read.
func typedMembersMergeReplacesAValueThatCodesItself(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		holding := `{"name":"n","own":{"a":1,"b":2},"by_key":{"k":{"a":1,"b":2},"other":{"a":1}},"under":{"own":{"a":1,"b":2},"note":"x"}}`
		lacking := `{"name":"n","by_key":null,"under":null}`
		cases := []mrAbsentMerge{
			{name: "a member", merge: `{"v":{"own":{"b":3}}}`, stored: holding, want: withMember(t, holding, "/own", `{"b":3}`)},
			{name: "a member sent empty", merge: `{"v":{"own":{}}}`, stored: holding, want: withMember(t, holding, "/own", `{}`)},
			{name: "a member and its sibling", merge: `{"v":{"own":{"a":{"x":null}},"name":"m"}}`, stored: holding,
				want: withMember(t, withMember(t, holding, "/own", `{"a":{"x":null}}`), "/name", `"m"`)},
			{name: "a member's null", merge: `{"v":{"own":{"a":null}}}`, stored: holding, want: withMember(t, holding, "/own", `{"a":null}`)},
			{name: "a member deleted", merge: `{"v":{"own":null}}`, stored: holding, want: withoutMember(t, holding, "own")},
			{name: "a member the document lacks", merge: `{"v":{"own":{"a":null}}}`, stored: lacking, want: withMember(t, lacking, "/own", `{"a":null}`)},
			{name: "a map's entry", merge: `{"v":{"by_key":{"k":{"b":null}}}}`, stored: holding, want: withMember(t, holding, "/by_key/k", `{"b":null}`)},
			{name: "a map's entry, the document lacking the map", merge: `{"v":{"by_key":{"k":{"b":null}}}}`, stored: lacking,
				want: withMember(t, lacking, "/by_key", `{"k":{"b":null}}`)},
			{name: "a member of an object the document holds", merge: `{"v":{"under":{"own":{"b":null}}}}`, stored: holding,
				want: withMember(t, holding, "/under/own", `{"b":null}`)},
			{name: "a member of an object the document lacks", merge: `{"v":{"under":{"own":{"b":null}}}}`, stored: lacking,
				want: withMember(t, lacking, "/under", `{"own":{"b":null},"note":""}`)},
		}
		whole := []mrAbsentMerge{
			{name: "the field", merge: `{"v":{"b":null}}`, stored: `{"a":1,"b":2}`, want: `{"b":null}`},
		}
		document := kit.Column[map[string]any]("v")
		declared := []quarry.Option{quarry.ColumnType("v", core.SQLJSONB)}
		checkAbsentMerges[selfCodingHolder](t, b, kit.RuleTable{Name: "tm_self_coding", Column: document}, cases)
		checkAbsentMerges[selfCodingHolder](t, b, kit.RuleTable{Name: "tm_self_coding_declared", Column: document, Opts: declared}, cases)
		checkAbsentMerges[selfCoding](t, b, kit.RuleTable{Name: "tm_self_coding_field", Column: document, Opts: declared}, whole)

		r, _ := kit.RuleRows[selfCodingHolder](t, b, kit.RuleTable{Name: "tm_self_coding_refused", Column: document})
		for _, tt := range []struct{ name, merge, refused string }{
			{"a member", `{"v":{"own":{"c":1}}}`, `invalid value for path '/v': member "own": no member "c"`},
			{"a map's entry", `{"v":{"by_key":{"k":{"c":1}}}}`, `invalid value for path '/v': member "by_key": member "k": no member "c"`},
			{"a member of an object below", `{"v":{"under":{"own":{"c":1}}}}`, `invalid value for path '/v': member "under": member "own": no member "c"`},
		} {
			t.Run(tt.name+" its type refuses", func(t *testing.T) {
				_, err := r.Table().ParseMergePatch([]byte(tt.merge))
				assertRefused(t, err, mrRefusal{"/v", tt.refused})
			})
		}
	})
}
