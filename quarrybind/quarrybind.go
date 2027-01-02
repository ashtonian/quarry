// Package quarrybind holds what most applications give Bind alike: generators
// of UUIDv7 and UUIDv4 keys (quarry.WithKeyGenerator) and a default of the
// write's instant (quarry.WithDefaultFunc).
//
//	events, err := quarry.MustDefine[Event]("events",
//		quarry.GeneratedKeys(), quarry.GeneratedDefault("submitted_at"),
//	).Bind(provider,
//		quarry.WithKeyGenerator(quarrybind.UUIDv7(rand.Reader)),
//		quarry.WithDefaultFunc("submitted_at", quarrybind.WriteTime),
//	)
//
// Nothing here has a clock or a random source of its own. UUIDv7 and WriteTime
// read the instant of the write they are called in (quarry.WriteTime), which is
// the resource clock's (quarry.WithClock), and the generators read the entropy
// they are given, so a fixed clock and entropy give fixed keys.
//
// UUIDv7's keys order as their writes do, which suits an index of PostgreSQL's
// or SQLite's. CockroachDB splits a table among its nodes by key, so keys in
// order send every new row to one of them, and UUIDv4's are spread.
package quarrybind

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
	"uuid"

	"github.com/ashtonian/quarry"
)

// ErrNoWriteTime reports a call outside a write: its context holds no
// write's instant (quarry.WriteTime).
var ErrNoWriteTime = errors.New("quarrybind: the context is no write's: it holds no instant")

// maxMillis is the last millisecond a UUIDv7 holds, in the year 10889: its
// time is 48 bits.
const maxMillis = 1<<48 - 1

// UUIDv7 is a generator of UUIDv7 keys (RFC 9562, section 5.7) for a resource
// whose key is one text or UUID column, beside the tenant column where it has
// one. Each key holds the write's instant, to 1/4096 of a millisecond, and 62
// bits read from entropy, so keys order as the instants of their writes do.
// The rows of one write share its instant, and their keys order at random. On
// CockroachDB, UUIDv4 spreads new rows that UUIDv7 puts in one range.
//
// entropy is crypto/rand.Reader in a service. Concurrent writes read it at
// once, so it must be safe for concurrent use, as that one is. Of a nil
// entropy UUIDv7 is nil, which Bind refuses. An instant before 1970, one past
// a UUIDv7's 48 bits of milliseconds, and a failure of entropy fail the write.
func UUIDv7(entropy io.Reader) quarry.KeyGenerator {
	if entropy == nil {
		return nil
	}
	keys := uuidv7Keys{entropy: entropy}
	return keys
}

type uuidv7Keys struct{ entropy io.Reader }

func (k uuidv7Keys) NewKey(ctx context.Context) (quarry.Key, error) {
	at, ok := quarry.WriteTime(ctx)
	if !ok {
		return nil, ErrNoWriteTime
	}
	millis := at.UnixMilli()
	if millis < 0 || millis > maxMillis {
		err := fmt.Errorf("quarrybind: a UUIDv7 holds no instant at %s", at.Format(time.RFC3339Nano))
		return nil, err
	}
	var id uuid.UUID
	random := id[8:]
	_, err := io.ReadFull(k.entropy, random)
	if err != nil {
		err = fmt.Errorf("quarrybind: reading a UUIDv7's entropy: %w", err)
		return nil, err
	}
	// The 12 bits after the milliseconds hold the instant's fraction of one,
	// as RFC 9562's section 6.2 allows (method 3).
	const version, variant = 0x7000, 0x80
	nanos := at.Nanosecond() % int(time.Millisecond)
	fraction := nanos * 4096 / int(time.Millisecond)
	binary.BigEndian.PutUint64(id[:8], uint64(millis)<<16|version|uint64(fraction))
	id[8] = variant | id[8]&0x3f
	key := quarry.Key{id.String()}
	return key, nil
}

// UUIDv4 is a generator of random UUIDs (RFC 9562, section 5.4) for the
// resources UUIDv7 serves. Each key is 122 bits read from entropy and says
// nothing of when its row was written, so new rows are spread over the key's
// index: what CockroachDB asks of a key.
//
// entropy is crypto/rand.Reader in a service, and must be safe for concurrent
// use, as UUIDv7's must. Of a nil entropy UUIDv4 is nil, which Bind refuses. A
// failure of entropy fails the write.
func UUIDv4(entropy io.Reader) quarry.KeyGenerator {
	if entropy == nil {
		return nil
	}
	keys := uuidv4Keys{entropy: entropy}
	return keys
}

type uuidv4Keys struct{ entropy io.Reader }

func (k uuidv4Keys) NewKey(context.Context) (quarry.Key, error) {
	var id uuid.UUID
	_, err := io.ReadFull(k.entropy, id[:])
	if err != nil {
		err = fmt.Errorf("quarrybind: reading a UUIDv4's entropy: %w", err)
		return nil, err
	}
	const version, variant = 0x40, 0x80
	id[6] = version | id[6]&0x0f
	id[8] = variant | id[8]&0x3f
	key := quarry.Key{id.String()}
	return key, nil
}

// WriteTime is a quarry.DefaultFunc whose value is the instant of the write,
// for a timestamp column a create or a replace leaves out: what the write
// stamps CreatedAt with, where a clock of the default's own would differ.
func WriteTime(ctx context.Context) (any, error) {
	at, ok := quarry.WriteTime(ctx)
	if !ok {
		return nil, ErrNoWriteTime
	}
	return at, nil
}
