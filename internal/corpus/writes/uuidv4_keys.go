//go:build integration

package writes

import (
	"bytes"
	"io"
	"testing"
	"testing/iotest"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/quarrybind"
)

// randomKeyed is a row of ur_rows, whose key K, a UUID or text, is random
// where the server makes it.
type randomKeyed[K uuid.UUID | string] struct {
	ID   K      `json:"id"   db:"id"`
	Name string `json:"name" db:"name" quarry:"filter,patch" required:"create,replace"`
}

// openRandomKeyed is ur_rows bound with the shipped generator of random keys
// over entropy, its keys from source.
func openRandomKeyed[K uuid.UUID | string](t *testing.T, b kit.SQLBackend, source quarry.ResourceOption, entropy io.Reader) *quarry.Resource[randomKeyed[K]] {
	t.Helper()
	p, db := b.Open(t)
	b.Create(t, db, kit.SQLTable{Name: "ur_rows", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[K]("id").Required(), kit.Column[string]("name").Required(),
	}})
	rows, err := quarry.MustDefine[randomKeyed[K]]("ur_rows", source).Bind(p, quarry.WithKeyGenerator(quarrybind.UUIDv4(entropy)))
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	return rows
}

// createMakesUUIDv4Keys: the shipped generator's random keys are the
// entropy's, under a UUID and a text key alike, whether every key is the
// server's or the body may name its own.
func createMakesUUIDv4Keys(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		t.Run("a UUID key", func(t *testing.T) { uuidv4KeysAreTheEntropys[uuid.UUID](t, b) })
		t.Run("a text key", func(t *testing.T) { uuidv4KeysAreTheEntropys[string](t, b) })
	})
}

func uuidv4KeysAreTheEntropys[K uuid.UUID | string](t *testing.T, b kit.SQLBackend) {
	t.Helper()
	const first, second = "00000000-0000-4001-8000-000000000002", "00000000-0000-4003-8000-000000000004"
	keys := func(t *testing.T, rows *quarry.Resource[randomKeyed[K]], body string) map[string]string {
		t.Helper()
		res, err := rows.Create(t.Context(), kit.Batch(t, rows, body), quarry.Scope{})
		require.NoError(t, err)
		named := map[string]string{}
		for _, row := range res.Created {
			named[row.Name] = eventKey(row.ID)
		}
		return named
	}
	generated := openRandomKeyed[K](t, b, quarry.GeneratedKeys(), &countedEntropy{})
	assert.Equal(t, map[string]string{"a": first, "b": second}, keys(t, generated, `[{"name":"a"},{"name":"b"}]`))

	const own = "6f1c2f0e-8f43-4d0b-9a63-2f6c1f0b7a11"
	either := openRandomKeyed[K](t, b, quarry.ClientOrGeneratedKeys(), &countedEntropy{})
	assert.Equal(t, map[string]string{"named": own, "made": first}, keys(t, either, `[{"id":"`+own+`","name":"named"},{"name":"made"}]`))
}

// createRefusesAnEntropyNoUUIDv4Fills: a write whose entropy ends or fails
// stores nothing, and Bind refuses the generator of a nil one.
func createRefusesAnEntropyNoUUIDv4Fills(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, tt := range []struct {
			name    string
			entropy io.Reader
			want    string
		}{
			{"ends", bytes.NewReader(make([]byte, 24)), "reading a UUIDv4's entropy: unexpected EOF"},
			{"fails", iotest.ErrReader(io.ErrClosedPipe), "reading a UUIDv4's entropy: " + io.ErrClosedPipe.Error()},
		} {
			t.Run(tt.name, func(t *testing.T) {
				rows := openRandomKeyed[uuid.UUID](t, b, quarry.GeneratedKeys(), tt.entropy)
				_, err := rows.Create(t.Context(), kit.Batch(t, rows, `[{"name":"a"},{"name":"b"}]`), quarry.Scope{})
				require.ErrorContains(t, err, tt.want)
				list, err := rows.Table().ParseList(nil)
				require.NoError(t, err)
				page, err := rows.List(t.Context(), list, quarry.Scope{})
				require.NoError(t, err)
				assert.Empty(t, page.Items)
			})
		}
		p, _ := b.Open(t)
		_, err := quarry.MustDefine[randomKeyed[uuid.UUID]]("ur_rows", quarry.GeneratedKeys()).Bind(p, quarry.WithKeyGenerator(quarrybind.UUIDv4(nil)))
		require.ErrorContains(t, err, "WithKeyGenerator has no KeyGenerator")
	})
}
