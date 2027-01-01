//go:build unit

package quarryclient

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ashtonian/quarry/client"
)

type benchDevice struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Status string            `json:"status"`
	Rank   int64             `json:"rank"`
	Labels map[string]string `json:"labels"`
}

// answering is a transport that answers every request with body, so a
// benchmark measures the client's work and no socket's.
type answering struct {
	status int
	body   string
}

func (a answering) RoundTrip(r *http.Request) (*http.Response, error) {
	resp := &http.Response{
		StatusCode: a.status, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Request: r,
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   io.NopCloser(strings.NewReader(a.body)), ContentLength: int64(len(a.body)),
	}
	return resp, nil
}

// BenchmarkClient sends each kind of call and decodes its answer, over a
// transport that answers at once.
func BenchmarkClient(b *testing.B) {
	const row = `{"id":"dev-%d","name":"device","status":"active","rank":3,"labels":{"site":"north"}}`
	rows := make([]string, 50)
	for i := range rows {
		rows[i] = fmt.Sprintf(row, i)
	}
	page := `{"items":[` + strings.Join(rows, ",") + `],"page_info":{"has_next_page":true,"has_previous_page":false,"end_cursor":"gqFnzgAAAAOhcIGhZpKDoW6kbmFtZQ"}}`
	key := Key{"dev-0"}
	status := client.NewField[benchDevice, string]("status")
	type devices = Client[benchDevice, benchDevice, devicePatch]
	for _, bb := range []struct {
		name   string
		answer answering
		call   func(c *devices) error
	}{
		{"get", answering{http.StatusOK, rows[0]}, func(c *devices) error {
			_, err := c.Get(b.Context(), key, client.GetParams{})
			return err
		}},
		{"list", answering{http.StatusOK, page}, func(c *devices) error {
			_, err := c.List(b.Context(), client.ListParams[benchDevice]{Filter: status.Eq("active"), PageSize: 50})
			return err
		}},
		{"create", answering{http.StatusCreated, `{"created":[` + rows[0] + `]}`}, func(c *devices) error {
			_, err := c.Create(b.Context(), benchDevice{Name: "device", Status: "active"})
			return err
		}},
		{"patch", answering{http.StatusOK, `{"updated":[` + rows[0] + `]}`}, func(c *devices) error {
			_, err := c.Patch(b.Context(), key, devicePatch{Name: client.Set("pump")})
			return err
		}},
	} {
		b.Run(bb.name, func(b *testing.B) {
			api, err := NewAPI(Config{BaseURL: "https://api.example.com"}, &http.Client{Transport: bb.answer})
			if err != nil {
				b.Fatal(err)
			}
			c, err := NewClient[benchDevice, benchDevice, devicePatch](api, "devices")
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				err := bb.call(c)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
