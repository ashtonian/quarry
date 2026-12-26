//go:build integration

package wire

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// bodyRefusals: on every route that reads a body, one over its limit is 413
// and one that does not parse 400, and nothing is written. A body that
// parses as another shape than its request's, and a filter in a URL over
// its limit or that is not JSON, are 422.
func bodyRefusals(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		loadRevisions(t, b, db)
		res, err := quarry.New[revision](p, revisionsTable, revisionOptions()...)
		require.NoError(t, err)
		routes, err := exchange.Routes(res, everyRow)
		require.NoError(t, err)
		served := serveRoutes(t, revisionsPrefix, routes)
		stored := func() [][]any {
			rows := b.TableRows(t, db, revisionsTable, "id", "name", "version")
			return rows
		}
		const (
			item      = revisionsPrefix + "/v1"
			batch     = revisionsPrefix + "?id[]=v1"
			jsonPatch = "Content-Type: application/json-patch+json"
		)
		before := stored()
		def := core.DefaultConfig()
		// long is past the list body's limit too, the larger of the two.
		long := strings.Repeat("x", 2*def.MaxInputSize)
		for _, route := range []wireCall{
			{"QUERY", revisionsPrefix, "", ""},
			{"POST", revisionsPrefix + "/query", "", ""},
			{"POST", revisionsPrefix, "", ""},
			{"PUT", item, "", ""},
			{"PATCH", item, "", ""},
			{"PATCH", item, jsonPatch, ""},
			{"PATCH", batch, "", ""},
			{"PATCH", batch, jsonPatch, ""},
		} {
			for _, tt := range []struct {
				name, body string
				status     int
				code       client.Code
			}{
				{"over its limit", `{"name":"` + long + `"}`, 413, client.CodeBodyTooLarge},
				{"over its limit, and no JSON", long, 413, client.CodeBodyTooLarge},
				{"cut short", `{"name":"renamed"`, 400, client.CodeBodyMalformed},
				{"a member named twice", `{"name":"a","name":"b"}`, 400, client.CodeBodyMalformed},
				{"data after the document", `{"name":"a"} {}`, 400, client.CodeBodyMalformed},
				{"no JSON", `name=renamed`, 400, client.CodeBodyMalformed},
				{"another shape", `"renamed"`, 422, client.CodeInvalidJSON},
			} {
				call := route
				call.body = tt.body
				name := call.method + " " + call.target + " " + call.header + ": " + tt.name
				answer := served.send(t, call)
				require.Equal(t, tt.status, answer.Code, "%s: %s", name, answer.Body)
				assert.Equal(t, tt.code, problemOf(t, answer).Code, name)
			}
		}
		for _, tt := range []struct {
			name, filter string
			code         client.Code
		}{
			{"over its limit", `{"name":"` + strings.Repeat("x", def.MaxInputSize) + `"}`, client.CodeInputTooLarge},
			{"no JSON", `{"name":`, client.CodeInvalidJSON},
			{"a malformed $or", `{"$or":1}`, client.CodeInvalidJSON},
		} {
			answer := served.send(t, wireCall{"GET", revisionsPrefix + "?filter=" + url.QueryEscape(tt.filter), "", ""})
			require.Equal(t, 422, answer.Code, "a filter in the URL %s: %s", tt.name, answer.Body)
			assert.Equal(t, tt.code, problemOf(t, answer).Code, tt.name)
		}
		answer := served.send(t, wireCall{"POST", revisionsPrefix + "/query", "", `{"filter":{"name":"` + strings.Repeat("x", def.MaxInputSize) + `"}}`})
		require.Equal(t, 422, answer.Code, "a filter over its limit in a body under its own: %s", answer.Body)
		assert.Equal(t, client.CodeInputTooLarge, problemOf(t, answer).Code)
		assert.Equal(t, before, stored(), "nothing is written")
		assert.Empty(t, served.reported)
	})
}
