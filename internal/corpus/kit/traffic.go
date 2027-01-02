//go:build integration

package kit

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/dbtest"
)

// Traffic is what requests asked of a database server and of the pool they
// reached it through.
type Traffic struct {
	// RoundTrips counts the waits for the server's answer: each read that
	// follows a write on a connection, however many statements the write
	// carried.
	RoundTrips int64
	// Acquires counts the connections taken from the pool.
	Acquires int64
}

// TrafficMeter reads the traffic of one pool. A case that counts traffic
// asks for it (Metered), and the engine opens its pool on the meter: the
// connections through its wire (Variant.Wire), the acquires from the pool's own
// count (CountAcquires). A case that asks for none is handed the pool the engine
// opens for every other.
type TrafficMeter struct {
	wire     dbtest.Wire
	acquires func() int64
}

// Metered opens PostgreSQL's and CockroachDB's pools on meter. SQLite, which
// no network separates from its caller, has no traffic to read.
func Metered(meter *TrafficMeter) SQLBackendOption {
	option := func(b *SQLBackend) {
		if b.PostgresFamily() {
			b.Variant.Meter = meter
			b.Variant.Wire = &meter.wire
		}
	}
	return option
}

// CountAcquires takes the pool's count of the connections acquired from it
// since it opened.
func (m *TrafficMeter) CountAcquires(acquires func() int64) { m.acquires = acquires }

// Read is the pool's traffic since it opened: a request's own is what it
// adds. It fails t when the engine opened its pool without the meter.
func (m *TrafficMeter) Read(t testing.TB) Traffic {
	t.Helper()
	require.NotNil(t, m.acquires, "the engine opened its pool without the meter (Variant.Meter)")
	traffic := Traffic{RoundTrips: m.wire.RoundTrips(), Acquires: m.acquires()}
	return traffic
}
