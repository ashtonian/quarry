//go:build integration

package reads

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtermem"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// labelledSchema holds labelled's documents, a key set no schema declares.
func labelledSchema() *filter.ResourceSchema {
	schema := &filter.ResourceSchema{Name: "labelled", Fields: map[string]*filter.FieldSchema{
		"labels": {ExternalName: "labels", Table: "labelled", Column: "labels", DataType: core.FieldTypeJSON},
	}}
	return schema
}

// A policy compares the number a document holds under a key no schema
// declares (filter.PolicyConstraint.Key). A JSON number and a string that is
// one plain decimal number count, by value and exactly past 2^53; whatever
// else the document holds there, or nothing, does not satisfy the constraint
// and satisfies its negation, and no row is an error. A NULL column
// satisfies neither. Every database and filtermem.Evaluate admit the same
// rows, whatever characters the key holds.
func keyNumberConstraint(t *testing.T, engine kit.Engine) {
	documents := []any{
		`{"rank":"7"}`, `{"rank":"5"}`, `{"rank":"-1"}`, `{"rank":"5.5"}`, `{"rank":"12abc"}`,
		`{"rank":"high"}`, `{"rank":""}`, `{"rank":7}`, `{"rank":true}`, `{"other":"7"}`,
		`{}`, nil, `{"rank":null}`, `{"rank":[7]}`, `{"rank":{"n":7}}`,
		`{"rank":"7 "}`, `{"rank":"1e3"}`, `{"rank":1e3}`, `{"rank":"NaN"}`, `{"rank":"Infinity"}`,
		`{"rank":"9007199254740993"}`, `{"rank":9007199254740993}`, `{"rank":"9007199254740992"}`, `{"rank":"007"}`, `{"rank":"+7"}`,
		`["rank"]`, `7`, `"rank"`, `{"rank":"` + strings.Repeat("9", core.MaxDecimalDigits+1) + `"}`, `{"rank":"5.50"}`,
	}
	held := func(but ...int) []int64 {
		var ids []int64
		for i, doc := range documents {
			id := i + 1
			excluded := doc == nil
			for _, b := range but {
				excluded = excluded || b == id
			}
			if !excluded {
				ids = append(ids, int64(id))
			}
		}
		return ids
	}
	above5 := []int{1, 4, 8, 18, 21, 22, 23, 30}
	ids := func(of []int) []int64 {
		out := make([]int64, len(of))
		for i, id := range of {
			out[i] = int64(id)
		}
		return out
	}
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		_, db := b.Open(t)
		rows := make([][]any, len(documents))
		for i, doc := range documents {
			rows[i] = []any{i + 1, doc}
			text, ok := doc.(string)
			if ok {
				rows[i][1] = json.RawMessage(text)
			}
		}
		b.Load(t, db, kit.SQLTable{Name: "labelled", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[int]("id"), kit.Column[json.RawMessage]("labels"),
		}}, rows)

		admits := func(t *testing.T, c *filter.PolicyConstraint, want []int64) {
			t.Helper()
			ast, err := filter.ApplyPolicyConstraints(labelledSchema(), nil, &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{c}})
			require.NoError(t, err)
			assert.Equal(t, want, b.SelectedInts(t, db, labelledSchema(), ast, "id"), b.Engine)
			var evaluated []int64
			for i, doc := range documents {
				text, _ := doc.(string)
				var column any
				if doc != nil {
					column = json.RawMessage(text)
				}
				truth, err := filtermem.Evaluate(ast.Root, filtermem.ColumnRow(func(filter.ColumnRef) (any, bool) { return column, true }))
				require.NoError(t, err)
				if truth == filtermem.True {
					evaluated = append(evaluated, int64(i+1))
				}
			}
			assert.Equal(t, want, evaluated, "Evaluate")
		}
		for _, tt := range []struct {
			op    filter.FilterOperator
			value any
			want  []int
		}{
			{filter.OpGt, 5, above5},
			{filter.OpGte, "5", []int{1, 2, 4, 8, 18, 21, 22, 23, 30}},
			{filter.OpLt, 5.5, []int{2, 3}},
			{filter.OpLte, json.Number("5.5"), []int{2, 3, 4, 30}},
			{filter.OpGt, "9007199254740992", []int{21, 22}},
			{filter.OpLt, 0, []int{3}},
		} {
			t.Run(fmt.Sprintf("%s %v", tt.op, tt.value), func(t *testing.T) {
				c := filter.PolicyConstraint{Field: "labels", Key: "rank", Operator: tt.op, Value: tt.value}
				admits(t, &c, ids(tt.want))
				c.Negate = true
				admits(t, &c, held(tt.want...))
			})
		}
		t.Run("a value no number is", func(t *testing.T) {
			c := filter.PolicyConstraint{Field: "labels", Key: "rank", Operator: filter.OpGt, Value: "high", UnknownIfInvalid: true}
			admits(t, &c, nil)
			c.Negate = true
			admits(t, &c, nil)
		})
	})

	// Each document holds 7 under one key and 1 under the others, so a key
	// read as a path, a pattern or an escape selects another row or none.
	keys := []string{`it's`, `a.b`, `$`, `$.rank`, `say "hi"`, `back\slash`, `0`, `null`, `ключ`, `?`, `$1`, ` `, "tab\t", `{a}`, `*`, `-`}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		_, db := b.Open(t)
		rows := make([][]any, len(keys))
		for i := range keys {
			members := make(map[string]any, len(keys))
			for j, key := range keys {
				members[key] = 1
				if i == j {
					members[key] = "7"
				}
			}
			doc, err := json.Marshal(members)
			require.NoError(t, err)
			rows[i] = []any{i + 1, json.RawMessage(doc)}
		}
		b.Load(t, db, kit.SQLTable{Name: "labelled", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[int]("id"), kit.Column[json.RawMessage]("labels"),
		}}, rows)
		for i, key := range keys {
			t.Run(strconv.Quote(key), func(t *testing.T) {
				ast, err := filter.ApplyPolicyConstraints(labelledSchema(), nil, &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
					{Field: "labels", Key: key, Operator: filter.OpGt, Value: 5},
				}})
				require.NoError(t, err)
				assert.Equal(t, []int64{int64(i + 1)}, b.SelectedInts(t, db, labelledSchema(), ast, "id"))
				for j, row := range rows {
					truth, err := filtermem.Evaluate(ast.Root, filtermem.ColumnRow(func(filter.ColumnRef) (any, bool) {
						stored := row[1]
						return stored, true
					}))
					require.NoError(t, err)
					assert.Equal(t, i == j, truth == filtermem.True, "Evaluate on row %d", j+1)
				}
			})
		}
	})
}
