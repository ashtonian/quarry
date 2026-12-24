//go:build integration

package walks

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/ordertest"
	"github.com/ashtonian/quarry/rowtype"
)

// keyedRow is a row keyed by Key, a value of one key type, and named by N.
type keyedRow[K any] struct {
	Key K     `json:"key" db:"key"`
	N   int64 `json:"n"   db:"n"`
}

// keyTypeWalks lists a resource keyed by each key type no sort orders, an
// inet, a cidr and a MAC address, holding ordertest's values for the type,
// and walks its pages in key order forwards and backwards at every page
// size. The case lists the values in PostgreSQL's native order of them, so
// every engine pages in that order. CockroachDB, which orders an INET
// otherwise, refuses a network key (kit.NetworkKeys); every engine refuses an
// interval key (kit.IntervalKeys).
func keyTypeWalks(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, c := range ordertest.Cases() {
			if c.Sortable {
				continue
			}
			t.Run(c.Name, func(t *testing.T) { runOrderCaseKeyWalk(t, b, c) })
		}
	})
}

// runOrderCaseKeyWalk walks a resource keyed by c's values (kit.RunKeyWalk),
// read from their canonical texts as the key's Go type, or holds the
// engine to its refusal of the key.
func runOrderCaseKeyWalk(t *testing.T, b kit.SQLBackend, c ordertest.Case) {
	p, db := b.Open(t)
	table := "kw_" + c.Name
	switch c.Type.Type {
	case core.FieldTypeInterval:
		require.False(t, b.Supports(kit.IntervalKeys))
		_, err := quarry.New[keyedRow[rowtype.Interval]](p, table, quarry.PrimaryKey("key"))
		require.ErrorIs(t, err, core.ErrIntervalKey)
	case core.FieldTypeInet:
		if !b.Supports(kit.NetworkKeys) {
			requireNetworkKeyRefused[rowtype.Inet](t, p, table)
			return
		}
		kit.RunKeyWalk(t, b, p, db, table, kit.Column[rowtype.Inet]("key"), parsedValues(t, c, rowtype.ParseInet), keyedN[rowtype.Inet])
	case core.FieldTypeCIDR:
		if !b.Supports(kit.NetworkKeys) {
			requireNetworkKeyRefused[rowtype.CIDR](t, p, table)
			return
		}
		kit.RunKeyWalk(t, b, p, db, table, kit.Column[rowtype.CIDR]("key"), parsedValues(t, c, rowtype.ParseCIDR), keyedN[rowtype.CIDR])
	case core.FieldTypeMACAddr:
		kit.RunKeyWalk(t, b, p, db, table, kit.Column[rowtype.MACAddr]("key"), parsedValues(t, c, rowtype.ParseMACAddr), keyedN[rowtype.MACAddr])
	default:
		t.Fatalf("no key walk for %s keys", c.Type.Type)
	}
}

// requireNetworkKeyRefused holds p to its refusal of a resource keyed by a
// network value of type K, when the resource is built.
func requireNetworkKeyRefused[K any](t *testing.T, p *quarry.Provider, table string) {
	t.Helper()
	_, err := quarry.New[keyedRow[K]](p, table, quarry.PrimaryKey("key"))
	require.ErrorIs(t, err, quarry.ErrUnsupported)
	require.ErrorIs(t, err, filtersql.ErrUnsupportedDialect)
}

// parsedValues are c's values read from their canonical texts by parse.
func parsedValues[K any](t *testing.T, c ordertest.Case, parse func(string) (K, error)) []K {
	t.Helper()
	values := make([]K, len(c.Values))
	for i, v := range c.Values {
		value, err := parse(v.Text)
		require.NoError(t, err, "%s %s", c.Name, v.Text)
		values[i] = value
	}
	return values
}

// keyedN is a keyed row's N.
func keyedN[K any](row keyedRow[K]) int64 { return row.N }
