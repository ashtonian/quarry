//go:build integration

package fleet

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/examples/sqlc/internal/onestructdb"
	"github.com/ashtonian/quarry/quarrypgx"
)

// The one-struct alternative: sqlc's generated model, its fields declared in
// code (DefineModel), is the resource's type. It declares what Device's tags
// do, quarry creates and lists it, sqlc's query reads the same row into the
// same type, and the tenant column stays out of its JSON (json:"-").
func TestOneStruct_SqlcModelIsTheResourceType(t *testing.T) {
	pool := openPool(t, DecodeTimestamptzInUTC)
	provider, err := quarrypgx.New(t.Context(), pool)
	require.NoError(t, err)
	definition, err := DefineModel()
	require.NoError(t, err)
	tagged, err := Define()
	require.NoError(t, err)
	assert.Equal(t, tagged.Declaration().Schema(), definition.Declaration().Schema())
	devices, err := definition.Bind(provider, quarry.WithClock(clock))
	require.NoError(t, err)

	create, err := devices.ServerCreate(onestructdb.Device{ID: "d1", Name: "Boiler sensor", Kind: "sensor", Firmware: "1.0.0"})
	require.NoError(t, err)
	created, err := devices.Create(t.Context(), []*quarry.CreateRequest{create}, acme)
	require.NoError(t, err)
	require.Len(t, created.Created, 1)

	req, err := devices.Table().ParseList(url.Values{"name_ilike": {"%boiler%"}})
	require.NoError(t, err)
	page, err := devices.List(t.Context(), req, acme)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)

	read, err := onestructdb.New(pool).GetDevice(t.Context(), onestructdb.GetDeviceParams{TenantID: "acme", ID: "d1"})
	require.NoError(t, err)
	assert.Equal(t, page.Items[0].Name, read.Name)
	assert.True(t, page.Items[0].CreatedAt.Equal(read.CreatedAt))
	assert.Equal(t, "acme", read.TenantID)

	listed, err := json.Marshal(page.Items[0])
	require.NoError(t, err)
	encoded, err := json.Marshal(read)
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"d1","name":"Boiler sensor","kind":"sensor","firmware":"1.0.0","online":false,"created_at":"2026-11-30T09:00:00Z","version":1}`, string(encoded))
	assert.JSONEq(t, string(listed), string(encoded), "the row sqlc read encodes as the one quarry listed")
}
