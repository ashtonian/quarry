//go:build unit

package client

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

type benchDevice struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Status    string            `json:"status"`
	Rank      int64             `json:"rank"`
	Labels    map[string]string `json:"labels"`
	CreatedAt time.Time         `json:"created_at"`
}

// benchPage is a page of rows as a server answers a list.
func benchPage(rows int) []byte {
	items := make([]string, rows)
	for i := range items {
		items[i] = fmt.Sprintf(`{"id":"dev-%d","name":"device %d","status":"active","rank":%d,"labels":{"site":"north","rack":"%d"},"created_at":"2026-11-23T08:00:00Z"}`, i, i, i, i)
	}
	page := `{"items":[` + strings.Join(items, ",") + `],"page_info":{"has_next_page":true,"has_previous_page":false,"end_cursor":"gqFnzgAAAAOhcIGhZpKDoW6kbmFtZQ"}}`
	body := []byte(page)
	return body
}

// BenchmarkListQuery builds a list's filter and sort through handles and
// encodes them as the query of a GET and as a list body.
func BenchmarkListQuery(b *testing.B) {
	status := NewField[benchDevice, string]("status")
	rank := NewSortableOrdered[benchDevice, int64]("rank")
	name := NewSortableText[benchDevice]("name")
	query := func() ListQuery {
		params := ListParams[benchDevice]{
			Filter:   And(status.In("active", "draft"), rank.Gte(3), name.Contains("pump")),
			Sort:     Sort[benchDevice]{rank.Desc(), name.Asc()},
			PageSize: 50,
			Facets:   []string{"status"},
		}
		untyped := params.Untyped()
		return untyped
	}
	b.Run("values", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, err := query().Values()
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("body", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, err := query().Body()
			if err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkDecodePage decodes a page of 50 rows.
func BenchmarkDecodePage(b *testing.B) {
	body := benchPage(50)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		var page Page[benchDevice]
		err := Unmarshal(body, &page)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// benchSchemaDocument is the write half of a resource's schema document.
const benchSchemaDocument = `{"version":2,"resource":"devices",` +
	`"create":{"fields":{"name":{"data_type":"string","required":true,"max_length":80},"status":{"data_type":"string","enum":["active","draft"]},` +
	`"rank":{"data_type":"int"},"labels":{"data_type":"json"}}},` +
	`"patch":{"paths":{"/name":{"allowed_ops":["add","replace"],"data_type":"string","max_length":80},` +
	`"/status":{"allowed_ops":["add","replace"],"data_type":"string","enum":["active","draft"]},` +
	`"/rank":{"allowed_ops":["add","replace"],"data_type":"int"},"/labels":{"allowed_ops":["add","replace"],"data_type":"json"}}}}`

// BenchmarkCheck checks a write's body against its resource's schema
// document, as a client with write checks does before it sends one.
func BenchmarkCheck(b *testing.B) {
	var schema Schema
	err := Unmarshal([]byte(benchSchemaDocument), &schema)
	if err != nil {
		b.Fatal(err)
	}
	type body struct {
		Name   string            `json:"name"`
		Status string            `json:"status"`
		Rank   int64             `json:"rank"`
		Labels map[string]string `json:"labels"`
	}
	sent := body{Name: "pump", Status: "draft", Rank: 7, Labels: map[string]string{"site": "north"}}
	for _, bb := range []struct {
		name  string
		check func(any) error
	}{
		{"create", schema.CheckCreate},
		{"merge patch", schema.CheckMergePatch},
	} {
		b.Run(bb.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				err := bb.check(sent)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
