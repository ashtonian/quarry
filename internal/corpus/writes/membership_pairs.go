//go:build integration

package writes

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
)

// requireTooManyPairs requires err to be the E2098 of a write whose
// membership changes name count or more junction rows, past limit at the
// tags relation, the fixture's one, which matches ErrTooManyRows.
func requireTooManyPairs(t *testing.T, err error, count, limit int) {
	t.Helper()
	require.ErrorIs(t, err, quarry.ErrTooManyRows)
	pe, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, quarryerr.CodeTooManyRows.String(), pe.Code, pe.Message)
	assert.Equal(t, map[string]any{quarryerr.DetailField: "tags", quarryerr.DetailCount: count, quarryerr.DetailLimit: limit}, pe.Details)
	assert.Contains(t, pe.Message, "at relation tags")
}

// membershipPairsBounded: the junction rows one write's membership changes
// name, its rows times the keys its relation operations name, summed over
// the operations (Limits.MaxPairs), are bounded. A key target or a create
// batch past the bound is E2098, matching ErrTooManyRows, before any
// statement runs; a filter target that locks more rows than the bound
// admits for its keys is refused as a filter past MaxRows is, before
// anything is written. A write at the bound writes every pair.
func membershipPairsBounded(t *testing.T, engine kit.Engine) {
	// pairsHeld are the member fixture's pairs as it opens.
	pairsHeld := []string{"a:red", "b:blue", "b:red"}
	held := kit.StampedStart()
	clock := func() time.Time { return held }
	t1 := quarry.Scope{Tenant: "t1"}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, tc := range []struct {
			name   string
			patch  string
			target memberTarget
			opts   []quarry.UpdateOption
			// count and limit are the refusal's details; zero for a write at
			// the bound, which leaves want.
			count, limit int
			want         []string
		}{
			{name: "keys past the bound", patch: `[{"op":"add","path":"/tags","value":["red","blue","green"]}]`,
				target: memberIDs("a", "b", "c"), count: 9, limit: 6},
			{name: "operations summed past the bound", patch: `[{"op":"add","path":"/tags","value":["green"]},{"op":"remove","path":"/tags","value":["red","blue"]}]`,
				target: memberIDs("a", "b", "c"), count: 9, limit: 6},
			{name: "a merge's set past the bound", patch: `{"tags":["red","blue","green"]}`,
				target: memberIDs("a", "b", "c"), count: 9, limit: 6},
			{name: "the call's bound", patch: `[{"op":"add","path":"/tags","value":["blue","green"]}]`,
				target: memberIDs("a", "b"), opts: []quarry.UpdateOption{quarry.WithLimits(quarry.Limits{MaxPairs: 3})}, count: 4, limit: 3},
			{name: "one row of a filter past the bound", patch: `[{"op":"add","path":"/tags","value":["red","blue","green"]}]`,
				target: memberFilter(`{"id":{"$in":["a","b","c"]}}`), opts: []quarry.UpdateOption{quarry.WithLimits(quarry.Limits{MaxPairs: 2})}, count: 3, limit: 2},
			{name: "keys at the bound", patch: `[{"op":"add","path":"/tags","value":["red","blue","green"]}]`,
				target: memberIDs("a", "b"), want: []string{"a:blue", "a:green", "a:red", "b:blue", "b:green", "b:red"}},
			{name: "a filter at the bound", patch: `[{"op":"add","path":"/tags","value":["red","blue","green"]}]`,
				target: memberFilter(`{"id":{"$in":["a","b"]}}`), want: []string{"a:blue", "a:green", "a:red", "b:blue", "b:green", "b:red"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				recorder := &kit.StageRecorder{}
				f := openMembers(t, b.With(kit.Observing(recorder)), clock, quarry.WriteLimits(quarry.Limits{MaxPairs: 6}))
				parsed := f.parse(t, tc.patch)
				target := tc.target(t, f)
				recorder.Take(t)
				_, err := f.items.Update(t.Context(), parsed, target, t1, tc.opts...)
				if tc.count == 0 {
					require.NoError(t, err)
					assert.Equal(t, tc.want, f.pairs(t, b))
					return
				}
				requireTooManyPairs(t, err, tc.count, tc.limit)
				assert.Empty(t, recorder.Take(t), "no statement runs")
				assert.Equal(t, pairsHeld, f.pairs(t, b), "nothing is written")
			})
		}

		t.Run("a filter that matches more rows than the bound admits", func(t *testing.T) {
			recorder := &kit.StageRecorder{}
			f := openMembers(t, b.With(kit.Observing(recorder)), clock, quarry.WriteLimits(quarry.Limits{MaxPairs: 6}))
			parsed := f.parse(t, `[{"op":"add","path":"/tags","value":["red","blue","green"]}]`)
			target := memberFilter(`{"id":{"$in":["a","b","c"]}}`)(t, f)
			recorder.Take(t)
			_, err := f.items.Update(t.Context(), parsed, target, t1)
			// The bound admits two rows of three keys; the read of the targets
			// returns a third, and the update stops there.
			requireTooManyPairs(t, err, 9, 6)
			var names []observe.StageName
			for _, s := range recorder.Take(t) {
				names = append(names, s.Name)
			}
			if !b.PostgresFamily() {
				assert.NotContains(t, names, observe.StageRelations, "no pair is written")
				assert.NotContains(t, names, observe.StageTouch, "no row is written")
			}
			assert.Equal(t, pairsHeld, f.pairs(t, b), "nothing is written")
		})

		t.Run("a create batch", func(t *testing.T) {
			recorder := &kit.StageRecorder{}
			f := openCreates(t, b.With(kit.Observing(recorder)), quarry.WriteLimits(quarry.Limits{MaxPairs: 4}))
			past := kit.Batch(t, f.Items, `[{"id":"a","name":"one","tags":["red","blue"]},{"id":"b","name":"two","tags":["red","blue"]},{"id":"c","name":"three","tags":["red"]}]`)
			recorder.Take(t)
			_, err := f.Items.Create(t.Context(), past, t1)
			requireTooManyPairs(t, err, 5, 4)
			pe, ok := errors.AsType[*quarryerr.Error](err)
			require.True(t, ok)
			require.NotNil(t, pe.Index)
			assert.Equal(t, 2, *pe.Index, "the row whose members pass the bound")
			assert.Empty(t, recorder.Take(t), "no statement runs")
			assert.Equal(t, []string{"i0"}, f.IDs(t), "no row is written")

			at := kit.Batch(t, f.Items, `[{"id":"a","name":"one","tags":["red","blue"]},{"id":"b","name":"two","tags":["red","blue"]}]`)
			res, err := f.Items.Create(t.Context(), at, t1)
			require.NoError(t, err)
			assert.Equal(t, int64(4), res.RelationRows)
			assert.Equal(t, []string{"a:blue@t1", "a:red@t1", "b:blue@t1", "b:red@t1"}, f.Pairs(t, b))
		})
	})
}

// memberTarget is a target of a member fixture's rows.
type memberTarget func(t *testing.T, f memberFixture) quarry.Target

// memberIDs is the target of the member rows ids.
func memberIDs(ids ...string) memberTarget {
	target := func(*testing.T, memberFixture) quarry.Target {
		values := make([]any, len(ids))
		for i, id := range ids {
			values[i] = id
		}
		byIDs := quarry.ByIDs(values...)
		return byIDs
	}
	return target
}

// memberFilter is the target of the member rows filter matches.
func memberFilter(filter string) memberTarget {
	target := func(t *testing.T, f memberFixture) quarry.Target {
		t.Helper()
		parsed, err := f.items.Table().ParseFilter(filter)
		require.NoError(t, err, filter)
		byFilter := quarry.ByFilter(parsed)
		return byFilter
	}
	return target
}
