//go:build unit || integration

// Package routebench benchmarks a resource's HTTP routes over a provider, from
// the request to its answer.
package routebench

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/quarryhttp"
)

// device is a row of bench_devices: a tenant's row of eight columns, a
// document and a timestamp among them, as an entity's often are.
type device struct {
	ID        string            `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string            `json:"tenant_id"  db:"tenant_id"`
	Name      string            `json:"name"       db:"name"       quarry:"filter,sort,patch"`
	Status    string            `json:"status"     db:"status"     quarry:"filter,patch,facet" enum:"active,inactive"`
	Rank      int64             `json:"rank"       db:"rank"       quarry:"filter,sort,patch"`
	Labels    map[string]string `json:"labels"     db:"labels"     quarry:"patch"`
	CreatedAt time.Time         `json:"created_at" db:"created_at" quarry:"filter,sort,create"`
	Enabled   bool              `json:"enabled"    db:"enabled"    quarry:"filter,patch"`
}

const rows = 200

// Table is bench_devices' CREATE TABLE and the INSERTs of its
// rows, its document column of type documentType and its timestamp of type
// timestampType.
func Table(documentType, timestampType string) []string {
	values := make([]string, rows)
	for i := range values {
		values[i] = fmt.Sprintf(`('dev-%03d', 't1', 'device %d', 'active', %d, '{"site":"north","rack":"%d"}', '2026-11-23T08:00:00Z', TRUE)`, i, i, i, i%8)
	}
	statements := []string{
		"CREATE TABLE bench_devices (id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL, name TEXT NOT NULL, status TEXT NOT NULL, rank BIGINT NOT NULL, labels " +
			documentType + " NOT NULL, created_at " + timestampType + " NOT NULL, enabled BOOLEAN NOT NULL)",
		"INSERT INTO bench_devices VALUES " + strings.Join(values, ", "),
	}
	return statements
}

// discarding is a ResponseWriter that keeps the status alone, and takes a
// string as net/http's does, so a benchmark measures no recorder.
type discarding struct {
	header http.Header
	status int
}

func (d *discarding) Header() http.Header { return d.header }
func (d *discarding) WriteHeader(status int) {
	d.status = status
}

func (d *discarding) Write(p []byte) (int, error) {
	n := len(p)
	return n, nil
}

func (d *discarding) WriteString(s string) (int, error) {
	n := len(s)
	return n, nil
}

// Run benchmarks the requests of bench_devices' routes
// (Table) on p, each from the HTTP request to its answer: a row, a
// page of 50, a page's facets, a row's patch, and a row's create and delete.
func Run(b *testing.B, p *quarry.Provider) {
	b.Helper()
	devices := quarry.MustNew[device](p, "bench_devices", quarry.TenantColumn("tenant_id"), quarry.ClientKeys())
	scopeOf := func(context.Context, exchange.Request) (quarry.Scope, error) {
		scope := quarry.Scope{Tenant: "t1"}
		return scope, nil
	}
	routes, err := exchange.Routes(devices, scopeOf)
	if err != nil {
		b.Fatal(err)
	}
	binding, err := quarryhttp.New()
	if err != nil {
		b.Fatal(err)
	}
	mux := http.NewServeMux()
	err = binding.Mount(mux, "/devices", routes)
	if err != nil {
		b.Fatal(err)
	}
	type step struct {
		method, target, body string
		status               int
	}
	for _, bb := range []struct {
		name  string
		steps []step
	}{
		{"get", []step{{http.MethodGet, "/devices/dev-007", "", http.StatusOK}}},
		{"list", []step{{http.MethodGet, "/devices?status=active&sort=-rank&page_size=50", "", http.StatusOK}}},
		{"facets", []step{{http.MethodGet, "/devices?facets=status&page_size=0", "", http.StatusOK}}},
		{"patch", []step{
			{http.MethodPatch, "/devices/dev-008", `{"name":"renamed","rank":7}`, http.StatusOK},
			{http.MethodPatch, "/devices/dev-008", `{"name":"device 8","rank":8}`, http.StatusOK},
		}},
		{"create and delete", []step{
			{http.MethodPost, "/devices", `{"id":"dev-new","name":"new","status":"active","rank":1,"labels":{"site":"south"},"created_at":"2026-11-23T08:00:00Z","enabled":true}`, http.StatusCreated},
			{http.MethodDelete, "/devices/dev-new", "", http.StatusOK},
		}},
	} {
		b.Run(bb.name, func(b *testing.B) {
			requests := make([]*http.Request, len(bb.steps))
			for i, s := range bb.steps {
				requests[i] = httptest.NewRequestWithContext(b.Context(), s.method, s.target, nil)
				if s.body != "" {
					requests[i].Header.Set("Content-Type", "application/json")
				}
				if s.method == http.MethodPatch {
					requests[i].Header.Set("Content-Type", "application/merge-patch+json")
				}
			}
			w := &discarding{header: http.Header{}}
			b.ReportAllocs()
			for b.Loop() {
				for i, s := range bb.steps {
					clear(w.header)
					if s.body != "" {
						requests[i].Body = io.NopCloser(bytes.NewReader([]byte(s.body)))
					}
					mux.ServeHTTP(w, requests[i])
					if w.status != s.status {
						b.Fatalf("%s %s: answered %d, want %d", s.method, s.target, w.status, s.status)
					}
				}
			}
		})
	}
}
