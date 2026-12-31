//go:build integration

package writes

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"io"
	"net/url"
	"slices"
	"testing"
	"testing/iotest"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarrybind"
)

// keyedEvent is a row of uk_events, whose key K, a UUID or text, the server
// makes, and whose submission it dates.
type keyedEvent[K uuid.UUID | string] struct {
	ID          K         `json:"id"           db:"id"           quarry:"filter,sort"`
	Name        string    `json:"name"         db:"name"         quarry:"filter,patch" required:"create,replace"`
	SubmittedAt time.Time `json:"submitted_at" db:"submitted_at" quarry:"create"`
	CreatedAt   time.Time `json:"created_at"   db:"created_at"`
}

// openEvents is uk_events bound with the shipped generator over entropy and
// the shipped default, on a clock that reads *at.
func openEvents[K uuid.UUID | string](t *testing.T, b kit.SQLBackend, at *time.Time, entropy io.Reader) (*quarry.Resource[keyedEvent[K]], *sql.DB) {
	t.Helper()
	p, db := b.Open(t)
	b.Create(t, db, kit.SQLTable{Name: "uk_events", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[K]("id").Required(), kit.Column[string]("name").Required(),
		kit.Column[time.Time]("submitted_at").Required(), kit.Column[time.Time]("created_at").Required(),
	}})
	events, err := quarry.MustDefine[keyedEvent[K]]("uk_events", quarry.GeneratedKeys(), quarry.CreatedAt("created_at"), quarry.GeneratedDefault("submitted_at")).
		Bind(p, quarry.WithClock(func() time.Time { return *at }),
			quarry.WithKeyGenerator(quarrybind.UUIDv7(entropy)), quarry.WithDefaultFunc("submitted_at", quarrybind.WriteTime))
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	return events, db
}

// countedEntropy is an entropy source that counts: its n-th eight bytes are n.
type countedEntropy struct{ n uint64 }

func (e *countedEntropy) Read(p []byte) (int, error) {
	e.n++
	counted := binary.BigEndian.AppendUint64(nil, e.n)
	n := copy(p, counted)
	return n, nil
}

// createMakesUUIDv7Keys: the shipped generator's keys are UUIDv7 values, fixed
// by the clock and the entropy, that order as the instants of their writes do,
// to a fraction of a millisecond, whatever order the writes ran in, under a
// UUID and a text key alike; and the shipped default is the write's instant.
func createMakesUUIDv7Keys(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		t.Run("a UUID key", func(t *testing.T) { uuidv7KeysOrderByInstant[uuid.UUID](t, b) })
		t.Run("a text key", func(t *testing.T) { uuidv7KeysOrderByInstant[string](t, b) })
	})
}

func uuidv7KeysOrderByInstant[K uuid.UUID | string](t *testing.T, b kit.SQLBackend) {
	t.Helper()
	at := kit.CreateClock
	events, _ := openEvents[K](t, b, &at, &countedEntropy{})
	create := func(t *testing.T, offset time.Duration, body string) []keyedEvent[K] {
		t.Helper()
		at = kit.CreateClock.Add(offset)
		res, err := events.Create(t.Context(), kit.Batch(t, events, body), quarry.Scope{})
		require.NoError(t, err)
		return res.Created
	}
	third := create(t, time.Hour, `[{"name":"third"}]`)
	first := create(t, 0, `[{"name":"first"}]`)
	second := create(t, 500*time.Microsecond, `[{"name":"second"}]`)

	key := func(rows []keyedEvent[K]) string {
		id, err := uuid.Parse(eventKey(rows[0].ID))
		require.NoError(t, err)
		canonical := id.String()
		return canonical
	}
	millis := binary.BigEndian.AppendUint64(nil, uint64(kit.CreateClock.UnixMilli()))
	prefix := uuid.UUID(append(slices.Clone(millis[2:]), make([]byte, 10)...)).String()[:13]
	assert.Equal(t, prefix+"-7000-8000-000000000002", key(first), "the clock's millisecond, no fraction of it, and the second eight bytes")
	assert.Equal(t, prefix+"-7800-8000-000000000003", key(second), "half a millisecond later")
	assert.True(t, third[0].SubmittedAt.Equal(third[0].CreatedAt), "submitted at %v, created at %v", third[0].SubmittedAt, third[0].CreatedAt)

	list, err := events.Table().ParseList(url.Values{"sort": {"id"}})
	require.NoError(t, err)
	page, err := events.List(t.Context(), list, quarry.Scope{})
	require.NoError(t, err)
	names := quarrytest.ItemIDs(page.Items, func(e keyedEvent[K]) string { return e.Name })
	assert.Equal(t, []string{"first", "second", "third"}, names, "in the order of their instants")

	pair := create(t, 2*time.Hour, `[{"name":"a"},{"name":"b"}]`)
	assert.Equal(t, key(pair[:1])[:18], key(pair[1:])[:18], "one write's rows share its instant")
	assert.NotEqual(t, pair[0].ID, pair[1].ID)
}

// eventKey is id as text.
func eventKey[K uuid.UUID | string](id K) string {
	switch id := any(id).(type) {
	case uuid.UUID:
		s := id.String()
		return s
	case string:
		return id
	}
	return ""
}

// createRefusesAnInstantNoUUIDv7Holds: a write whose instant no UUIDv7 holds,
// and one whose entropy ends, fail before anything is written, and Bind
// refuses the generator of a nil entropy.
func createRefusesAnInstantNoUUIDv7Holds(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, tt := range []struct {
			name    string
			at      time.Time
			entropy io.Reader
			want    string
		}{
			{"before 1970", time.Unix(-1, 0).UTC(), &countedEntropy{}, "a UUIDv7 holds no instant at 1969-12-31T23:59:59Z"},
			{"entropy that ends", kit.CreateClock, bytes.NewReader([]byte("short")), "reading a UUIDv7's entropy: unexpected EOF"},
			{"entropy that fails", kit.CreateClock, iotest.ErrReader(io.ErrClosedPipe), "reading a UUIDv7's entropy: " + io.ErrClosedPipe.Error()},
		} {
			t.Run(tt.name, func(t *testing.T) {
				events, db := openEvents[uuid.UUID](t, b, &tt.at, tt.entropy)
				_, err := events.Create(t.Context(), kit.Batch(t, events, `[{"name":"n"}]`), quarry.Scope{})
				require.ErrorContains(t, err, tt.want)
				assert.Empty(t, b.TableRows(t, db, "uk_events", "id"))
			})
		}
		p, _ := b.Open(t)
		_, err := quarry.MustDefine[keyedEvent[uuid.UUID]]("uk_events", quarry.GeneratedKeys()).Bind(p, quarry.WithKeyGenerator(quarrybind.UUIDv7(nil)))
		require.ErrorContains(t, err, "WithKeyGenerator has no KeyGenerator")

		_, err = quarrybind.UUIDv7(&countedEntropy{}).NewKey(context.Background())
		require.ErrorIs(t, err, quarrybind.ErrNoWriteTime)
		_, err = quarrybind.WriteTime(context.Background())
		require.ErrorIs(t, err, quarrybind.ErrNoWriteTime)
	})
}
