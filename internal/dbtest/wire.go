//go:build unit || integration

package dbtest

import (
	"context"
	"io"
	"net"
	"sync/atomic"
	"time"
)

// Wire is the network between a test and its database: it counts the round
// trips of the connections opened through it (Dial), lengthens each by Delay,
// and loses the answers a test has it lose (Cut, Silence).
type Wire struct {
	// Delay is added to each round trip.
	Delay    time.Duration
	trips    atomic.Int64
	cut      atomic.Bool
	silenced atomic.Bool
}

// DialFunc opens a network connection, as pgx's configuration holds one.
type DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

// Dial is dial, its connections counted.
func (w *Wire) Dial(dial DialFunc) DialFunc {
	counted := func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		wired := &wiredConn{Conn: conn, wire: w}
		return wired, nil
	}
	return counted
}

// RoundTrips are the round trips the connections have taken since they opened.
func (w *Wire) RoundTrips() int64 {
	trips := w.trips.Load()
	return trips
}

// Trips are the round trips run takes on the connections, which nothing else
// may use meanwhile.
func (w *Wire) Trips(run func()) int {
	before := w.RoundTrips()
	run()
	trips := int(w.RoundTrips() - before)
	return trips
}

// Cut loses the next answer the database sends, and the connection with it: the
// database has done what it was sent, and the application cannot tell.
func (w *Wire) Cut() {
	w.cut.Store(true)
}

// Silence loses every answer the database sends, its connections left open,
// until restore is called.
func (w *Wire) Silence() (restore func()) {
	w.silenced.Store(true)
	restore = func() { w.silenced.Store(false) }
	return restore
}

// wiredConn counts a round trip at the first bytes it reads after it wrote
// any: however many messages were sent together, the sender waited once.
type wiredConn struct {
	net.Conn
	wire  *Wire
	wrote atomic.Bool
}

func (c *wiredConn) Write(p []byte) (int, error) {
	// Ahead of the write, whose answer can arrive before it returns.
	c.wrote.Store(true)
	n, err := c.Conn.Write(p)
	return n, err
}

func (c *wiredConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	for err == nil && c.wire.silenced.Load() {
		n, err = c.Conn.Read(p)
	}
	if n > 0 && c.wire.cut.Swap(false) {
		_ = c.Close()
		return 0, io.ErrUnexpectedEOF
	}
	if n > 0 && c.wrote.Swap(false) {
		c.wire.trips.Add(1)
		time.Sleep(c.wire.Delay)
	}
	return n, err
}
