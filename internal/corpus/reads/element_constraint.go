//go:build integration

package reads

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtermem"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

type scored struct {
	ID     int64    `json:"id"     db:"id"     quarry:"filter"`
	Scores []int64  `json:"scores" db:"scores" quarry:"filter"`
	Tags   []string `json:"tags"   db:"tags"   quarry:"filter"`
}

// A policy compares each element of an array with its value, as a request's
// {"$some": {"$eq": v}}, $none and $every do. An array that is NULL or holds
// no element has none equal to the value and none that differs from it.
// Every database and filtermem.Evaluate admit the same rows.
func elementConstraint(t *testing.T, engine kit.Engine) {
	scores := [][]int64{{5, 6}, {7}, {}, nil, {5, 5}}
	tags := [][]string{{"a", "b"}, {"c"}, {}, nil, {"a", "a"}}
	schema, err := filter.GenerateFilterSchema[scored](core.NewSchemaGenerator())
	require.NoError(t, err)

	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		_, db := b.Open(t)
		rows := make([][]any, len(scores))
		for i := range scores {
			rows[i] = []any{int64(i + 1), nil, nil}
			if scores[i] != nil {
				rows[i][1] = scores[i]
				rows[i][2] = tags[i]
			}
		}
		b.Load(t, db, kit.SQLTable{Name: schema.Name, Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[int64]("id"), kit.Column[[]int64]("scores"), kit.Column[[]string]("tags"),
		}}, rows)

		admits := func(t *testing.T, c *filter.PolicyConstraint, want []int64) {
			t.Helper()
			ast, err := filter.ApplyPolicyConstraints(schema, nil, &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{c}})
			require.NoError(t, err)
			assert.Equal(t, want, b.SelectedInts(t, db, schema, ast, "id"), b.Engine)
			var evaluated []int64
			for i := range rows {
				row := filtermem.ColumnRow(func(column filter.ColumnRef) (any, bool) {
					at := map[string]int{"id": 0, "scores": 1, "tags": 2}
					held, ok := at[column.Column]
					value := rows[i][held]
					return value, ok
				})
				truth, err := filtermem.Evaluate(ast.Root, row)
				require.NoError(t, err)
				if truth == filtermem.True {
					evaluated = append(evaluated, int64(i+1))
				}
			}
			assert.Equal(t, want, evaluated, "Evaluate")
		}
		for _, tt := range []struct {
			op            filter.FilterOperator
			want, negated []int64
		}{
			{filter.OpContains, []int64{1, 5}, []int64{2, 3}},
			{filter.OpSome, []int64{1, 5}, []int64{2, 3, 4}},
			{filter.OpNone, []int64{2, 3, 4}, []int64{1, 5}},
			{filter.OpEvery, []int64{3, 4, 5}, []int64{1, 2}},
		} {
			for field, value := range map[string]any{"scores": int64(5), "tags": "a"} {
				t.Run(string(tt.op)+" "+field, func(t *testing.T) {
					c := filter.PolicyConstraint{Field: field, Operator: tt.op, Value: value}
					admits(t, &c, tt.want)
					c.Negate = true
					admits(t, &c, tt.negated)
				})
			}
		}
	})
}
