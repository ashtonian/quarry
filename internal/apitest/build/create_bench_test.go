//go:build unit

package build_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/quarryplan"
)

// benchReading is a row of scalar columns.
type benchReading struct {
	ID       string    `json:"id"       db:"id"       quarry:"filter,sort"`
	Device   string    `json:"device"   db:"device"   quarry:"filter,patch"`
	Site     string    `json:"site"     db:"site"     quarry:"filter,patch"`
	Status   string    `json:"status"   db:"status"   quarry:"filter,patch" enum:"active,inactive"`
	Unit     string    `json:"unit"     db:"unit"     quarry:"patch"`
	Rank     int64     `json:"rank"     db:"rank"     quarry:"filter,sort,patch"`
	Samples  int32     `json:"samples"  db:"samples"  quarry:"patch"`
	Level    float64   `json:"level"    db:"level"    quarry:"patch"`
	Peak     *float64  `json:"peak"     db:"peak"     quarry:"patch"`
	Verified bool      `json:"verified" db:"verified" quarry:"patch"`
	Note     *string   `json:"note"     db:"note"     quarry:"patch"`
	TakenAt  time.Time `json:"taken_at" db:"taken_at" quarry:"filter,sort,patch"`
}

// benchArticle is a row of documents and a relation: a struct, a map, a list
// and the keys of a junction.
type benchArticle struct {
	ID     string            `json:"id"     db:"id"     quarry:"filter,sort"`
	Title  string            `json:"title"  db:"title"  quarry:"filter,patch"`
	Layout benchLayout       `json:"layout" db:"layout" quarry:"patch" storage:"jsonb"`
	Labels map[string]string `json:"labels" db:"labels" quarry:"patch" storage:"jsonb"`
	Attrs  json.RawMessage   `json:"attrs"  db:"attrs"  quarry:"patch" storage:"jsonb"`
	Tags   []string          `json:"tags"   db:"tags"   quarry:"patch"`
}

type benchLayout struct {
	Columns int    `json:"columns"`
	Theme   string `json:"theme"`
	Wide    bool   `json:"wide"`
}

type benchTopic struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string `json:"name" db:"name" quarry:"filter"`
}

// benchRows is how many rows a create batch of the benchmarks holds.
const benchRows = 200

// benchBatch is a batch of rows, each row's members written by member.
func benchBatch(row func(i int) string) []byte {
	var body bytes.Buffer
	body.WriteByte('[')
	for i := range benchRows {
		if i > 0 {
			body.WriteByte(',')
		}
		body.WriteString(row(i))
	}
	body.WriteByte(']')
	batch := body.Bytes()
	return batch
}

// A createBatch is a resource and the body of a batch create of it.
type createBatch struct {
	name  string
	table *quarry.Table
	body  []byte
}

func createBatches(b *testing.B) []createBatch {
	b.Helper()
	readings, err := quarry.New[benchReading](fixture.OnPostgres, "readings")
	if err != nil {
		b.Fatal(err)
	}
	articles := quarry.MustDefine[benchArticle]("articles")
	topics := quarry.MustDefine[benchTopic]("topics")
	model := quarry.MustModel(quarry.Related(articles, "topics", quarry.ManyToMany(topics, quarry.Through("article_topics", "article_id", "topic_id"), quarry.Writable())))
	bound, err := model.Bind(fixture.OnPostgres)
	if err != nil {
		b.Fatal(err)
	}
	article := quarry.Of(bound, articles)
	batches := []createBatch{
		{"scalars", readings.Table(), benchBatch(func(i int) string {
			row := fmt.Sprintf(`{"id":"r%d","device":"pump-%d","site":"north","status":"active","unit":"bar","rank":%d,"samples":60,"level":%d.25,"peak":9.5,"verified":true,"note":"steady","taken_at":"2026-01-02T03:04:05Z"}`, i, i, i, i)
			return row
		})},
		{"documents", article.Table(), benchBatch(func(i int) string {
			row := fmt.Sprintf(`{"id":"a%d","title":"Pumps","layout":{"columns":2,"theme":"dark","wide":true},"labels":{"team":"ops","tier":"gold"},"attrs":{"depth":%d,"parts":[1,2,3],"owner":{"name":"kim"}},"tags":["a","b"],"topics":["t1","t2"]}`, i, i)
			return row
		})},
	}
	return batches
}

// BenchmarkParseCreateBatch parses a batch create's body, of scalar columns
// and of documents and a relation.
func BenchmarkParseCreateBatch(b *testing.B) {
	for _, batch := range createBatches(b) {
		b.Run(batch.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				rows, err := batch.table.ParseCreateBatch(batch.body)
				if err != nil || len(rows) != benchRows {
					b.Fatal(len(rows), err)
				}
			}
		})
	}
}

// BenchmarkPlanCreateBatch composes and compiles a parsed batch create, with
// no database.
func BenchmarkPlanCreateBatch(b *testing.B) {
	for _, batch := range createBatches(b) {
		rows, err := batch.table.ParseCreateBatch(batch.body)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(batch.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, err := quarryplan.Create(b.Context(), batch.table, rows, quarry.Scope{})
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
