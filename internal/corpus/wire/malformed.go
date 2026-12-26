//go:build integration

package wire

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/rowtag"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// malformedPreconditions: a write is never made on a precondition the
// grammar does not read, whichever field holds it, since its client meant
// the write to depend on something. A read answers past a malformed
// If-None-Match, which could only have spared it the body.
func malformedPreconditions(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		loadRevisions(t, b, db)
		res, err := quarry.New[revision](p, revisionsTable, revisionOptions()...)
		require.NoError(t, err)
		tagger, err := rowtag.Version(res)
		require.NoError(t, err)
		routes, err := exchange.Routes(res, everyRow, exchange.WithTagger[revision](tagger))
		require.NoError(t, err)
		served := serveRoutes(t, revisionsPrefix, routes)
		stored := func() [][]any {
			rows := b.TableRows(t, db, revisionsTable, "id", "name", "version")
			return rows
		}
		const (
			item  = revisionsPrefix + "/v1"
			batch = revisionsPrefix + "?id[]=v1"
			named = `{"name":"renamed"}`
		)
		before := stored()
		for _, field := range []string{"If-Match", "If-None-Match"} {
			for _, call := range []wireCall{
				{"PATCH", item, field + ": 3", named},
				{"PATCH", item, field + `: "2", 3`, named},
				{"PUT", item, field + ": 3", `{"id":"v1","name":"replaced"}`},
				{"DELETE", item, field + ": 3", ""},
				{"POST", item + "/restore", field + ": 3", ""},
				{"PATCH", batch, field + ": 3", named},
				{"DELETE", batch, field + ": 3", ""},
				{"POST", revisionsPrefix, field + ": 3", `{"id":"v9","name":"nine"}`},
			} {
				name := call.method + " " + call.target + " " + call.header
				answer := served.send(t, call)
				require.Equal(t, 422, answer.Code, "%s: %s", name, answer.Body)
				problem := problemOf(t, answer)
				assert.Equal(t, client.CodeInvalidListParam, problem.Code, name)
				assert.Equal(t, field, problem.Details["header"], name)
			}
		}
		assert.Equal(t, before, stored(), "nothing is written")

		answer := served.send(t, wireCall{"GET", item, "If-None-Match: 3", ""})
		assert.Equal(t, 200, answer.Code, answer.Body)
		answer = served.send(t, wireCall{"GET", item, `If-None-Match: "1", 3`, ""})
		assert.Equal(t, 304, answer.Code, "the tags before the text that is none count")
		assert.Empty(t, served.reported)
	})
}
