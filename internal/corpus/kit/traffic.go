//go:build integration

package kit

import (
	"context"
	"net"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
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
// connections through Dial, the acquires from the pool's own count
// (CountAcquires). A case that asks for none is handed the pool the engine
// opens for every other.
type TrafficMeter struct {
	roundTrips atomic.Int64
	acquires   func() int64
}

// Metered opens PostgreSQL's and CockroachDB's pools on meter. SQLite, which
// no network separates from its caller, has no traffic to read.
func Metered(meter *TrafficMeter) SQLBackendOption {
	option := func(b *SQLBackend) {
		if b.PostgresFamily() {
			b.Variant.Meter = meter
		}
	}
	return option
}

// Dial is dial, a driver's function for opening a connection, with the round
// trips of each connection it opens counted.
func (m *TrafficMeter) Dial(dial func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	metered := func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		counted := &meteredConn{Conn: conn, roundTrips: &m.roundTrips}
		return counted, nil
	}
	return metered
}

// CountAcquires takes the pool's count of the connections acquired from it
// since it opened.
func (m *TrafficMeter) CountAcquires(acquires func() int64) { m.acquires = acquires }

// Read is the pool's traffic since it opened: a request's own is what it
// adds. It fails t when the engine opened its pool without the meter.
func (m *TrafficMeter) Read(t testing.TB) Traffic {
	t.Helper()
	require.NotNil(t, m.acquires, "the engine opened its pool without the meter (Variant.Meter)")
	traffic := Traffic{RoundTrips: m.roundTrips.Load(), Acquires: m.acquires()}
	return traffic
}

// meteredConn is a connection that counts its round trips.
type meteredConn struct {
	net.Conn
	roundTrips *atomic.Int64
	// asked is whether the connection has written since it last read. A
	// driver may read on another goroutine while a long write is under way.
	asked atomic.Bool
}

func (c *meteredConn) Write(p []byte) (int, error) {
	// Ahead of the write, whose answer can arrive before it returns.
	c.asked.Store(true)
	n, err := c.Conn.Write(p)
	return n, err
}

func (c *meteredConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n == 0 {
		return n, err
	}
	answered := c.asked.Swap(false)
	if answered {
		c.roundTrips.Add(1)
	}
	return n, err
}
