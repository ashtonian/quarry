//go:build integration

package values

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryplan"
)

// arrayItem is a row of an array of each element type a column stores.
type arrayItem struct {
	ID     int64       `json:"id"     db:"id"     quarry:"filter,sort"`
	Words  []string    `json:"words"  db:"words"  quarry:"filter,create"`
	Flags  []bool      `json:"flags"  db:"flags"  quarry:"filter,create"`
	Ratios []float32   `json:"ratios" db:"ratios" quarry:"filter,create"`
	Owners []uuid.UUID `json:"owners" db:"owners" quarry:"filter,create"`
	Times  []time.Time `json:"times"  db:"times"  quarry:"filter,create"`
}

// elementsOfEachArrayType: an element equal to a value, or to one of a set of
// any size, is found in an array of each type, and an item without the array
// has no such element.
func elementsOfEachArrayType(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		const first, second = "018f0000-0000-7000-8000-000000000001", "018f0000-0000-7000-8000-000000000002"
		b.Load(t, db, kit.SQLTable{Name: "array_items", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[int64]("id").Required(), kit.Column[[]string]("words"), kit.Column[[]bool]("flags"), kit.Column[[]float32]("ratios"),
			kit.Column[[]uuid.UUID]("owners"), kit.Column[[]time.Time]("times"),
		}}, nil)
		items := quarry.MustNew[arrayItem](p, "array_items", quarry.ClientKeys())
		rows := make([]*quarry.CreateRequest, 0, 4)
		for _, body := range []string{
			`{"id":1,"words":["a \"b\",{c}","NULL"],"flags":[true],"ratios":[0.1,2],"owners":["` + first + `","` + second + `"],"times":["2026-03-01T12:00:00Z"]}`,
			`{"id":2,"words":["z"],"flags":[false],"ratios":[2],"owners":["` + second + `"],"times":["2026-03-01T13:00:00Z"]}`,
			`{"id":3,"words":[],"flags":[],"ratios":[],"owners":[],"times":[]}`,
			`{"id":4}`,
		} {
			row, err := items.Table().ParseCreate([]byte(body))
			require.NoError(t, err)
			rows = append(rows, row)
		}
		_, err := items.Create(t.Context(), rows, quarry.Scope{})
		require.NoError(t, err)
		ids := func(t *testing.T, body string) []int64 {
			t.Helper()
			req, err := items.Table().ParseList(url.Values{filter.ParamFilter: {body}, filter.ParamSort: {"id"}})
			require.NoError(t, err, body)
			quarrytest.Checked(t, p)
			plan, err := quarryplan.List(items.Table(), req, quarry.Scope{})
			require.NoError(t, err)
			ids := []int64{}
			for _, row := range dbtest.QueryRows[[]any](t, db, plan.Page.SQL, plan.Page.Args...) {
				id, ok := row[0].(int64)
				require.True(t, ok, "%T", row[0])
				ids = append(ids, id)
			}
			return ids
		}
		for _, tc := range []struct {
			field, held, other string
			// more are values no item holds.
			more func(i int) string
		}{
			{"words", `"a \"b\",{c}"`, `"z"`, numbered(`"w%d"`, 0)},
			{"words", `"NULL"`, `"z"`, numbered(`"w%d"`, 0)},
			{"flags", "true", "false", nil},
			{"ratios", "0.1", "0.3", numbered("%d.25", 10)},
			{"owners", `"` + first + `"`, `"018f0000-0000-7000-8000-000000000009"`, numbered(`"018f0000-0000-7000-9000-%012d"`, 0)},
			{"times", `"2026-03-01T07:00:00-05:00"`, `"2026-03-01T12:00:01Z"`, numbered(`"2025-03-01T12:00:%02dZ"`, 0)},
		} {
			t.Run(tc.field, func(t *testing.T) {
				assert.Equal(t, []int64{1}, ids(t, fmt.Sprintf(`{%q:{"$some":{"$eq":%s}}}`, tc.field, tc.held)))
				assert.Equal(t, []int64{2, 3, 4}, ids(t, fmt.Sprintf(`{%q:{"$none":{"$eq":%s}}}`, tc.field, tc.held)))
				assert.Equal(t, []int64{2, 3, 4}, ids(t, fmt.Sprintf(`{"$not":{%q:{"$some":{"$eq":%s}}}}`, tc.field, tc.held)))
				assert.NotContains(t, ids(t, fmt.Sprintf(`{%q:{"$some":{"$eq":%s}}}`, tc.field, tc.other)), int64(1))
				if tc.more == nil {
					return
				}
				for _, size := range []int{1, 32, 33, 50} {
					set := []string{tc.held}
					for i := 1; i < size; i++ {
						set = append(set, tc.more(i))
					}
					members := strings.Join(set, ",")
					assert.Equal(t, []int64{1}, ids(t, fmt.Sprintf(`{%q:{"$some":{"$in":[%s]}}}`, tc.field, members)), "a set of %d", size)
					assert.Equal(t, []int64{2, 3, 4}, ids(t, fmt.Sprintf(`{%q:{"$none":{"$in":[%s]}}}`, tc.field, members)), "a set of %d", size)
				}
			})
		}
		if b.Engine == kit.SQLite {
			return
		}
		t.Run("a NULL element equals nothing", func(t *testing.T) {
			_, err := db.ExecContext(t.Context(), "UPDATE array_items SET words = ARRAY['n', NULL] WHERE id = 4")
			require.NoError(t, err)
			assert.Equal(t, []int64{4}, ids(t, `{"words":{"$some":{"$in":["n","q"]}}}`))
			assert.Equal(t, []int64{1, 2, 3}, ids(t, `{"words":{"$none":{"$eq":"n"}}}`))
		})
	})
}

// numbered is format of first and the number a member has in its set.
func numbered(format string, first int) func(i int) string {
	member := func(i int) string {
		text := fmt.Sprintf(format, first+i)
		return text
	}
	return member
}
