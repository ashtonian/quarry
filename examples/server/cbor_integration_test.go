//go:build integration

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/textproto"
	"testing"
	"time"
	"uuid"

	"github.com/ashtonian/pkg/httpx/codec/cbor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/exchangetest"
	"github.com/ashtonian/quarry/quarryhttp"
	"github.com/ashtonian/quarry/quarrysql"
)

// What a codec that writes values in its encoding's own forms does to the
// routes, shown on httpx/codec/cbor: an answer holds the document JSON
// would, and a request that holds such a form is read as JSON's.

// newCBOR is a codec of opts.
func newCBOR(t *testing.T, opts ...cbor.Option) *cbor.Codec {
	t.Helper()
	codec, err := cbor.New(opts...)
	require.NoError(t, err)
	return codec
}

// encoded is v in codec's encoding.
func encoded(t *testing.T, codec exchangetest.Codec, v any) []byte {
	t.Helper()
	data, err := codec.Encode(v)
	require.NoError(t, err)
	return data
}

// jsonOf is the JSON text of the document data holds in codec's encoding.
func jsonOf(t *testing.T, codec exchangetest.Codec, data []byte) string {
	t.Helper()
	var document json.RawMessage
	require.NoError(t, codec.Decode(data, &document), "%x", data)
	text := string(document)
	return text
}

// memberOf is how CBOR begins a member of name whose value begins with first.
func memberOf(name string, first byte) string {
	begun := name + string([]byte{first})
	return begun
}

// The first bytes of values in CBOR: a time under tag 1, in seconds, and
// under tag 0, as text; a UUID under tag 37, whose head takes two bytes;
// and a string of three bytes.
const (
	cborTime     = 0xc1
	cborTimeText = 0xc0
	cborUUID     = 0xd8
	cborBytes    = 0x43
)

// The routes speak CBOR: a list in a body whose filter holds a time as CBOR
// writes one, and the page after its cursor, are the pages JSON gives. An
// unmasked page's times are in CBOR's form. A masked page and a single row
// write themselves as JSON, so their times are text.
func TestServer_SpeaksCBOR(t *testing.T) {
	const (
		media = "application/cbor"
		lists = "/api/products/query"
	)
	codec := newCBOR(t, cbor.WithExactNumbers())
	eachBackend(t, func(t *testing.T, b backend) {
		srv := b.server(t)
		since := testClock().AddDate(-10, 0, 0)
		list := map[string]any{
			"filter":    map[string]any{"created_at": map[string]any{"$gte": since}},
			"sort":      "-price",
			"page_size": 2,
		}
		for _, name := range []string{"first page", "page after its cursor"} {
			inJSON, err := json.Marshal(list)
			require.NoError(t, err)
			var want json.RawMessage
			require.Equal(t, http.StatusOK, call(t, srv, http.MethodPost, lists, string(inJSON), &want), name)

			body := encoded(t, codec, list)
			require.Contains(t, string(body), memberOf("$gte", cborTime), name)
			status, header, data := sendEncoded(t, srv, media, http.MethodPost, lists, media, body)
			require.Equal(t, http.StatusOK, status, "%s: %s", name, data)
			assert.Equal(t, media, header.Get("Content-Type"), name)
			assert.Contains(t, header.Values("Vary"), "Accept", name)
			assert.JSONEq(t, string(want), jsonOf(t, codec, data), name)
			assert.Contains(t, string(data), memberOf("created_at", cborTime), name)
			assert.Less(t, len(data), len(want), name)

			var read page
			require.NoError(t, codec.Decode(data, &read), name)
			require.Len(t, read.Items, 2, name)
			list["cursor"] = read.PageInfo.EndCursor
		}

		for _, path := range []string{"/api/products?fields=id,created_at&page_size=2", "/api/products/p01"} {
			var want json.RawMessage
			require.Equal(t, http.StatusOK, call(t, srv, http.MethodGet, path, "", &want), path)
			status, header, data := sendEncoded(t, srv, media, http.MethodGet, path, "", nil)
			require.Equal(t, http.StatusOK, status, "%s: %s", path, data)
			assert.Equal(t, media, header.Get("Content-Type"), path)
			assert.JSONEq(t, string(want), jsonOf(t, codec, data), path)
			assert.NotContains(t, string(data), memberOf("created_at", cborTime), path)
		}

		status, _, data := sendEncoded(t, srv, media, http.MethodPatch, "/api/products/p02", "application/merge-patch+cbor", encoded(t, codec, map[string]any{"price": 12.5}))
		require.Equal(t, http.StatusOK, status, string(data))
		var updated client.PatchAnswer[Product]
		require.NoError(t, codec.Decode(data, &updated))
		require.Len(t, updated.Updated, 1)
		assert.InDelta(t, 12.5, updated.Updated[0].Price, 0)

		// CBOR holds an integer of any width. A decimal no float64 holds is
		// answered in JSON, as the codec refuses it.
		for _, tt := range []struct{ number, contentType string }{
			{"123456789012345678901234567890", media},
			{"0.10000000000000000001", "application/json"},
		} {
			var written json.RawMessage
			require.Equal(t, http.StatusOK, call(t, srv, http.MethodPatch, "/api/products/p02", `{"labels":{"serial":`+tt.number+`}}`, &written), string(written))
			answered, answer, body := sendEncoded(t, srv, media, http.MethodGet, "/api/products/p02", "", nil)
			require.Equal(t, http.StatusOK, answered, string(body))
			assert.Equal(t, tt.contentType, answer.Get("Content-Type"), tt.number)
			text := string(body)
			if tt.contentType == media {
				text = jsonOf(t, codec, body)
			}
			assert.Contains(t, text, `"serial":`+tt.number)
		}

		for name, malformed := range map[string]string{
			"no CBOR":              "\xff",
			"a member named twice": "\xa2\x65price\x01\x65price\x02",
		} {
			status, _, data = sendEncoded(t, srv, media, http.MethodPatch, "/api/products/p02", "application/merge-patch+cbor", []byte(malformed))
			assert.Equal(t, http.StatusBadRequest, status, name)
			var refused client.Error
			require.NoError(t, codec.Decode(data, &refused), name)
			assert.Equal(t, client.CodeBodyMalformed, refused.Code, name)
		}
	})
}

// A codec with forms of its own is held to the exchanges recorded in JSON,
// as any codec is.
func TestCBOR_WritesTheRecordedAnswers(t *testing.T) {
	codec := newCBOR(t, cbor.WithExactNumbers())

	err := exchangetest.Check(t.Context(), productsBinding(t, quarryhttp.WithCodec(codec)), recordedProducts(t), codec)
	require.NoError(t, err)
}

// reading is a row of the values CBOR has forms for.
type reading struct {
	ID     uuid.UUID `json:"id"     db:"id"     quarry:"filter,sort"`
	At     time.Time `json:"at"     db:"at"     quarry:"filter,sort,patch"`
	Digest []byte    `json:"digest" db:"digest" quarry:"patch"`
	Serial int64     `json:"serial" db:"serial" quarry:"patch"`
}

// readingsBinding serves readings from a database in memory, through a
// binding of codec.
func readingsBinding(t *testing.T, codec quarryhttp.Codec) exchangetest.Binding {
	t.Helper()
	db, err := quarrysql.Open(t.Context(), quarrysql.Config{DSN: ":memory:"})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	_, err = db.DB().ExecContext(t.Context(), `CREATE TABLE readings (id TEXT PRIMARY KEY, at TIMESTAMP NOT NULL, digest BLOB NOT NULL, serial INTEGER NOT NULL)`)
	require.NoError(t, err)
	readings, err := quarry.New[reading](db.Provider(), "readings")
	require.NoError(t, err)
	scope := func(context.Context, exchange.Request) (quarry.Scope, error) { return quarry.Scope{}, nil }
	routes, err := exchange.Routes(readings, scope)
	require.NoError(t, err)
	binding, err := quarryhttp.New(quarryhttp.WithCodec(codec))
	require.NoError(t, err)
	mux := http.NewServeMux()
	require.NoError(t, binding.Mount(mux, "/readings", routes))
	served := exchangetest.Handler(mux)
	return served
}

// A row created from a body in CBOR's forms is stored as JSON's would be,
// and read back in both encodings as one document. CBOR's time is exact to
// the microsecond, so a page rounds a finer one that SQLite holds, which
// the codec's text forms keep.
func TestCBOR_CarriesTheValuesItHasFormsFor(t *testing.T) {
	micros := time.Date(2026, 12, 31, 1, 2, 3, 123456000, time.UTC)
	nanos := micros.Add(789)
	id := uuid.MustParse("0198a3c2-7a1e-7c00-8000-000000000001")
	tests := []struct {
		name string
		opts []cbor.Option
		// at is the time stored, and read the time a page in CBOR gives.
		at, read time.Time
		// inJSON creates the row from JSON, whose time keeps every digit.
		inJSON bool
		// forms begin the members a page in CBOR holds.
		forms []string
	}{
		{"its own forms", nil, micros, micros, false, []string{memberOf("id", cborUUID), memberOf("at", cborTime), memberOf("digest", cborBytes)}},
		{"a time finer than a microsecond", nil, nanos, micros.Add(time.Microsecond), true, []string{memberOf("at", cborTime)}},
		{"text forms", []cbor.Option{cbor.WithTextForms()}, nanos, nanos, false, []string{memberOf("at", cborTimeText), memberOf("digest", cborBytes)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			codec := newCBOR(t, tt.opts...)
			binding := readingsBinding(t, codec)
			send := func(method, accept, contentType string, body []byte) exchangetest.Received {
				header := textproto.MIMEHeader{"Accept": {accept}}
				if contentType != "" {
					header.Set("Content-Type", contentType)
				}
				got, err := binding.RoundTrip(t.Context(), exchangetest.Sent{Method: method, Path: "/readings", Header: header, Body: body})
				require.NoError(t, err)
				return got
			}
			row := reading{ID: id, At: tt.at, Digest: []byte{0, 255, 16}, Serial: 9007199254740993}
			sent := exchangetest.Codec(codec)
			if tt.inJSON {
				sent = exchangetest.JSON
			}

			made := send(http.MethodPost, codec.ContentType(), sent.ContentType(), encoded(t, sent, row))
			require.Equal(t, http.StatusCreated, made.Status, string(made.Body))

			type rows struct {
				Items []reading `json:"items"`
			}
			for _, encoding := range []exchangetest.Codec{exchangetest.JSON, codec} {
				listed := send(http.MethodGet, encoding.ContentType(), "", nil)
				require.Equal(t, http.StatusOK, listed.Status, string(listed.Body))
				assert.Equal(t, encoding.ContentType(), listed.Header.Get("Content-Type"))
				var got rows
				require.NoError(t, encoding.Decode(listed.Body, &got))
				want := row
				if encoding == exchangetest.Codec(codec) {
					want.At = tt.read
					for _, form := range tt.forms {
						assert.Contains(t, string(listed.Body), form)
					}
				}
				assert.Equal(t, []reading{want}, got.Items, encoding.ContentType())
			}
		})
	}
}
