//go:build unit

package engine_test

import (
	"cmp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/ordertest"
)

// A batch part's targets are exactly its keys (batchSink.Check): the rows
// of two keys with their columns crossed are neither key.
func TestKeyColumns_CheckTargetsComparesWholeKeys(t *testing.T) {
	type stock struct {
		WarehouseID string `json:"warehouse_id" db:"warehouse_id"`
		SKU         string `json:"sku"          db:"sku"`
		Qty         int64  `json:"qty"          db:"qty"          quarry:"patch"`
	}
	r, err := quarry.New[stock](compiling(t, filtersql.SQLite()), "stock_rows", quarry.PrimaryKey("warehouse_id", "sku"))
	require.NoError(t, err)
	core := engine.Of(r.Table()).Core
	want := []quarry.Key{{"w2", "a"}, {"w1", "b"}}
	bytewise := func(_ string, texts []string) ([]int, error) {
		ranks := make([]int, len(texts))
		for i, text := range texts {
			for _, other := range texts {
				if other < text {
					ranks[i]++
				}
			}
		}
		return ranks, nil
	}

	require.NoError(t, engine.CheckTargets(core, want, []quarry.Key{{"w2", "a"}, {"w1", "b"}}, bytewise))
	require.ErrorIs(t, engine.CheckTargets(core, want, []quarry.Key{{"w2", "b"}, {"w1", "a"}}, bytewise), quarry.ErrUpdateBatchTargets)
	require.ErrorIs(t, engine.CheckTargets(core, want, []quarry.Key{{"w2", "a"}, {"w2", "a"}}, bytewise), quarry.ErrUpdateBatchTargets, "one key twice")
	require.ErrorIs(t, engine.CheckTargets(core, want, []quarry.Key{{"w2", "a"}}, bytewise), quarry.ErrUpdateBatchTargets, "a key missing")
}

// A key orders and is identified by its columns' one order: keys sort as
// each type's case orders its values (the order an update batch locks rows
// in), in every spelling, and the spellings of one value are one key.
func TestKeyColumns_CanonicalOrder(t *testing.T) {
	for _, c := range ordertest.Cases() {
		t.Run(c.Name, func(t *testing.T) {
			kc := engine.NewKeyColumns([]string{"k"}, []core.TypeInfo{c.Type})
			for i, x := range c.Values {
				for j, y := range c.Values {
					for _, a := range x.Spellings {
						for _, b := range y.Spellings {
							got, err := engine.CompareKeys(kc, quarry.Key{a}, quarry.Key{b})
							require.NoError(t, err, "%#v vs %#v", a, b)
							assert.Equal(t, cmp.Compare(i, j), got, "%#v vs %#v", a, b)

							idA, err := engine.KeyIdentity(kc, quarry.Key{a})
							require.NoError(t, err, "%#v", a)
							idB, err := engine.KeyIdentity(kc, quarry.Key{b})
							require.NoError(t, err, "%#v", b)
							assert.Equal(t, i == j, idA == idB, "%#v and %#v", a, b)
						}
					}
				}
			}
		})
	}
}
