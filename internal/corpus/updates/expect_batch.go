//go:build integration

package updates

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
	"github.com/ashtonian/quarry/rowtype"
)

// scalarExpectations are values the seeded row (storedPatchSeed) is expected
// to hold in each of its scalar columns: what it holds, in each form a caller
// may state it, and what it does not.
func scalarExpectations(t *testing.T) map[string][]any {
	t.Helper()
	held := storedPatchSeed()
	addr, err := rowtype.ParseInet("192.0.2.2")
	require.NoError(t, err)
	subnet, err := rowtype.ParseCIDR("10.0.0.0/9")
	require.NoError(t, err)
	mac, err := rowtype.ParseMACAddr("08:00:2b:01:02:04")
	require.NoError(t, err)
	values := map[string][]any{
		"name":       {"orig", "ORIG", "other"},
		"email":      {"a@x.io", "A@X.io", "b@x.io"},
		"mood":       {"ok", "sad"},
		"note":       {"n", "N", "", nil},
		"rank":       {int64(1), 1, int64(2)},
		"ratio":      {0.5, 0.25},
		"ratio32":    {float32(0.1), 0.1, float32(0.2)},
		"flag":       {true, false},
		"price":      {decimal.RequireFromString("1.5"), decimal.RequireFromString("1.50"), decimal.RequireFromString("1.505")},
		"amount":     {decimal.RequireFromString("2.250"), decimal.RequireFromString("2.3")},
		"cost":       {decimal.RequireFromString("1.50"), decimal.RequireFromString("1.51")},
		"at":         {held.At, held.At.In(time.FixedZone("", -5*60*60)), held.At.Add(time.Microsecond), held.At.Add(time.Nanosecond)},
		"day":        {*held.Day, rowtype.Date("2026-01-03"), nil},
		"clock":      {*held.Clock, rowtype.LocalTime("10:30:00.000001"), nil},
		"span":       {*held.Span, rowtype.Interval{Microseconds: 24 * 60 * 60 * 1_000_000}, rowtype.Interval{Days: 2}},
		"addr":       {*held.Addr, addr},
		"subnet":     {*held.Subnet, subnet},
		"mac":        {*held.Mac, mac},
		"ref":        {held.Ref, held.Ref.String(), uuid.MustParse("0190a5b4-7c1e-7d8a-9b2c-3d4e5f6a7b8d")},
		"score":      {held.Score, int64(4), sql.NullInt64{}},
		"version":    {int64(1), int64(2)},
		"updated_at": {nil, held.At},
		"seen_at":    {held.SeenAt, held.SeenAt.Time.Add(time.Second), sql.NullTime{}},
	}
	return values
}

// expectBatchJudgesAsAnUpdateDoes holds a row to each value of each scalar
// column, one a column holds equal to its own in other characters among them,
// in an update of its own and in batches: whose rows each expect it, whose
// other rows expect NULL, another column's value or nothing, and behind a
// policy of the row's own. Each admits the row exactly when the single update
// does, and refuses it alike.
func expectBatchJudgesAsAnUpdateDoes(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := newStoredPatchFixture(t, b)
		const single, first, second, third = int64(1), int64(2), int64(3), int64(4)
		patched := f.parse(t, `{"labels":{"written":"yes"}}`)
		quarrytest.Checked(t, f.r.Table().Provider())
		expectations := scalarExpectations(t)
		for name, kind := range f.columns {
			if name == "id" || !core.IsKeyType(kind.Type) {
				continue
			}
			require.Contains(t, expectations, name)
			t.Run(name, func(t *testing.T) {
				for _, value := range expectations[name] {
					expect := quarry.Expect(name, value)
					row := func(id int64, expect ...quarry.Expectation) quarry.RowUpdate {
						update := quarry.RowUpdate{Key: quarry.Key{id}, Patch: patched, Expect: expect}
						return update
					}
					policed := row(second, expect)
					policed.Policy = updateBatchVersion(1)
					f.resetRows(t, storedPatchCase{}, single, first, second, third)
					_, alone := f.r.Update(t.Context(), patched, quarry.ByID(single), quarry.Scope{}, expect)
					if alone != nil {
						require.ErrorIs(t, alone, quarryerr.CodePreconditionFailed, "%v", value)
					}
					for what, rows := range map[string][]quarry.RowUpdate{
						"each row":          {row(first, expect), row(second, expect)},
						"beside others":     {row(first), row(second, expect), row(third, quarry.Expect("rank", 1))},
						"and another value": {row(second, quarry.Expect("version", 1), expect), row(third, quarry.Expect("version", 1))},
						"twice":             {row(second, expect, expect), row(third, expect)},
						"behind a policy":   {row(first), policed},
					} {
						message := fmt.Sprintf("%v, %s", value, what)
						f.resetRows(t, storedPatchCase{}, first, second, third)
						res, err := f.r.UpdateBatch(t.Context(), rows, quarry.Scope{})
						if alone != nil {
							require.ErrorIs(t, err, quarryerr.CodePreconditionFailed, message)
							continue
						}
						require.NoError(t, err, message)
						assert.Len(t, res.Changed, len(rows), message)
					}
				}
			})
		}
		t.Run("one read", func(t *testing.T) {
			var rows []quarry.RowUpdate
			for id := int64(1); id <= 100; id++ {
				expect := quarry.Expect("rank", id)
				if id%10 == 0 {
					expect = quarry.Expect("note", nil)
				}
				rows = append(rows, quarry.RowUpdate{Key: quarry.Key{id}, Patch: patched, Expect: []quarry.Expectation{expect}})
			}
			plan, err := quarryplan.UpdateBatch(f.r.Table(), rows, quarry.Scope{})
			require.NoError(t, err)
			require.Len(t, plan.Chunks, 1)
			require.NotNil(t, plan.Chunks[0].Stale)
			longer, err := quarryplan.UpdateBatch(f.r.Table(), append(rows, quarry.RowUpdate{Key: quarry.Key{int64(101)}, Patch: patched}), quarry.Scope{})
			require.NoError(t, err)
			if b.Engine != kit.SQLite {
				assert.Equal(t, plan.Chunks[0].Current.SQL, longer.Chunks[0].Current.SQL, "one text reads any number of rows")
			}
		})
	})
}
