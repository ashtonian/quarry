//go:build unit

package quarryclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ashtonian/quarry/client"
)

const (
	// strictSchema takes a name of at most 4 characters and requires the
	// member city of a write's address; lenientSchema takes any of both.
	strictSchema = `{"version":2,"resource":"notes",` +
		`"create":{"fields":{"name":{"data_type":"string","max_length":4},"address":{"data_type":"json","members":{"city":{"data_type":"string","required":true}}}}},` +
		`"replace":{"fields":{"name":{"data_type":"string","max_length":4},"address":{"data_type":"json","members":{"city":{"data_type":"string","required":true}}}}},` +
		`"patch":{"paths":{"/name":{"allowed_ops":["add","replace"],"data_type":"string","max_length":4}}}}`
	lenientSchema = `{"version":2,"resource":"notes",` +
		`"create":{"fields":{"name":{"data_type":"string"},"address":{"data_type":"json"}}},` +
		`"replace":{"fields":{"name":{"data_type":"string"},"address":{"data_type":"json"}}},` +
		`"patch":{"paths":{"/name":{"allowed_ops":["add","replace"],"data_type":"string"}}}}`
)

// noteServer serves the notes collection: its schema document, which a test
// changes, and an answer for every write.
type noteServer struct {
	schema  atomic.Pointer[string] // nil is a schema route that is down
	schemas atomic.Int32
	writes  atomic.Int32
}

func (s *noteServer) serve(schema string) { s.schema.Store(&schema) }

func (s *noteServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if strings.Contains(r.URL.Path, "/schemas/") {
		s.schemas.Add(1)
		schema := s.schema.Load()
		if schema == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(*schema))
		return
	}
	s.writes.Add(1)
	if r.Method == http.MethodPost {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"created":[{}]}`))
		return
	}
	_, _ = w.Write([]byte(`{"updated":[{}]}`))
}

// newNotes is a client of served's collection that checks its writes.
func newNotes(t *testing.T, served *noteServer) *Client[json.RawMessage, map[string]any, map[string]any] {
	t.Helper()
	srv := httptest.NewServer(served)
	t.Cleanup(srv.Close)
	api := newAPI(t, srv, Config{})
	c := newClient[json.RawMessage, map[string]any, map[string]any](t, api, "notes", WithWriteChecks())
	return c
}

// Every write the schema document refuses fails before it is sent, as the
// server's refusal of it but for the status of an answer.
func TestWithWriteChecks_RefusesAWriteBeforeSendingIt(t *testing.T) {
	served := &noteServer{}
	served.serve(strictSchema)
	c := newNotes(t, served)
	long := map[string]any{"name": "abcde"}
	key := Key{"n1"}
	for _, tt := range []struct {
		name  string
		write func(ctx context.Context) error
		path  string
	}{
		{"create", func(ctx context.Context) error {
			_, err := c.Create(ctx, map[string]any{"name": "a", "address": map[string]any{}})
			return err
		}, "/address/city"},
		{"create many", func(ctx context.Context) error {
			_, err := c.CreateMany(ctx, []map[string]any{{"name": "a"}, long})
			return err
		}, "/name"},
		{"replace", func(ctx context.Context) error {
			_, err := c.Replace(ctx, key, json.RawMessage(`{"name":"a","address":{}}`))
			return err
		}, "/address/city"},
		{"patch", func(ctx context.Context) error {
			_, err := c.Patch(ctx, key, long)
			return err
		}, "/name"},
		{"patch ops", func(ctx context.Context) error {
			_, err := c.PatchOps(ctx, key, []client.Operation{client.Replace("/name", "abcde")})
			return err
		}, "/name"},
		{"patch many", func(ctx context.Context) error {
			_, err := c.PatchMany(ctx, []any{"n1"}, long)
			return err
		}, "/name"},
		{"patch many ops", func(ctx context.Context) error {
			_, err := c.PatchManyOps(ctx, []any{"n1"}, []client.Operation{client.Replace("/name", "abcde")})
			return err
		}, "/name"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.write(t.Context())
			refused := errorAs[*client.Error](t, err)
			check(t, tt.path, refused.Path)
			check(t, client.CodePatchValueInvalid, refused.Code)
			check(t, 0, refused.Status)
		})
	}
	check(t, int32(0), served.writes.Load(), "writes sent ")
}

// A write the document takes is sent, and the document is fetched once for
// writes that need it at the same time.
func TestWithWriteChecks_WritesShareTheDocument(t *testing.T) {
	served := &noteServer{}
	served.serve(strictSchema)
	c := newNotes(t, served)
	const writers = 8
	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() {
			_, err := c.Create(t.Context(), map[string]any{"name": "a"})
			if err != nil {
				t.Errorf("creating: %v", err)
			}
		})
	}
	wg.Wait()
	check(t, int32(writers), served.writes.Load(), "writes sent ")
	check(t, int32(1), served.schemas.Load(), "documents fetched ")
}

// A document held from an earlier write may be older than the server's, so
// what it refuses is the current document's to refuse, or the server's.
func TestWithWriteChecks_AHeldDocumentsRefusalIsCheckedAgain(t *testing.T) {
	for _, tt := range []struct {
		name    string
		now     func(served *noteServer)
		refused bool
	}{
		{"the server still refuses it", func(*noteServer) {}, true},
		{"the server now takes it", func(served *noteServer) { served.serve(lenientSchema) }, false},
		{"the schema route is down", func(served *noteServer) { served.schema.Store(nil) }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			served := &noteServer{}
			served.serve(strictSchema)
			c := newNotes(t, served)
			_, err := c.Create(t.Context(), map[string]any{"name": "a"})
			must(t, err)
			tt.now(served)
			_, err = c.Create(t.Context(), map[string]any{"name": "abcde"})
			check(t, tt.refused, errors.Is(err, client.CodePatchValueInvalid), err)
			check(t, tt.refused, err != nil, err)
			check(t, int32(2), served.schemas.Load(), "documents fetched ")
		})
	}
}

// Without a first document nothing is checked, and nothing is sent.
func TestWithWriteChecks_FailsWithoutADocument(t *testing.T) {
	served := &noteServer{}
	c := newNotes(t, served)
	_, err := c.Create(t.Context(), map[string]any{"name": "a"})
	refused := errorAs[*client.Error](t, err)
	check(t, http.StatusServiceUnavailable, refused.Status)
	check(t, int32(0), served.writes.Load(), "writes sent ")
}
