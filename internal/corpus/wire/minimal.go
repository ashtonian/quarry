//go:build integration

package wire

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// minimalBatches: a batch under Prefer: return=minimal answers 204 only
// when it wrote every key it named. One whose keys failed answers 200 with
// those failures and no rows, so the client can tell the two apart, and
// Preference-Applied names the preference in both.
func minimalBatches(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		loadRevisions(t, b, db)
		res, err := quarry.New[revision](p, revisionsTable, revisionOptions()...)
		require.NoError(t, err)
		routes, err := exchange.Routes(res, everyRow)
		require.NoError(t, err)
		served := serveRoutes(t, revisionsPrefix, routes)
		const (
			minimal = "Prefer: return=minimal"
			strict  = "Prefer: return=minimal, handling=strict"
			patched = `{"name":"patched"}`
			nope    = `{"id":"nope","code":"E2101","message":"the scope reaches no row with key nope"}`
			nada    = `{"id":"nada","code":"E2101","message":"the scope reaches no row with key nada"}`
		)
		for _, tt := range []struct {
			name    string
			call    wireCall
			status  int
			applied string
			body    string
		}{
			{"a patch, no preference", wireCall{"PATCH", "?id[]=v1&id[]=nope", "", patched}, 200, "", `{"updated":[{"id":"v1","name":"patched","version":2}],"failed":[` + nope + `]}`},
			{"a patch", wireCall{"PATCH", "?id[]=v1&id[]=nope", minimal, patched}, 200, "return=minimal", `{"failed":[` + nope + `]}`},
			{"a patch of no key", wireCall{"PATCH", "?id[]=nope&id[]=nada", minimal, patched}, 200, "return=minimal", `{"failed":[` + nope + `,` + nada + `]}`},
			{"a patch of every key", wireCall{"PATCH", "?id[]=v1&id[]=v2", minimal, patched}, 204, "return=minimal", ""},
			{"a patch, strictly", wireCall{"PATCH", "?id[]=v1&id[]=nope", strict, patched}, 200, "return=minimal, handling=strict", `{"failed":[` + nope + `]}`},
			{"a delete of no key", wireCall{"DELETE", "?id[]=nope&id[]=nada", minimal, ""}, 200, "return=minimal", `{"failed":[` + nope + `,` + nada + `]}`},
			{"a delete", wireCall{"DELETE", "?id[]=v3&id[]=nope", minimal, ""}, 200, "return=minimal", `{"failed":[` + nope + `]}`},
			{"a delete of every key", wireCall{"DELETE", "?id[]=v2", minimal, ""}, 204, "return=minimal", ""},
			{"a patch of one missing row", wireCall{"PATCH", "/nope", minimal, patched}, 404, "", `{"code":"E2101","message":"the scope reaches no row with this key"}`},
		} {
			call := tt.call
			call.target = revisionsPrefix + call.target
			answer := served.send(t, call)
			assert.Equal(t, tt.status, answer.Code, "%s: %s", tt.name, answer.Body)
			assert.Equal(t, tt.applied, answer.Header().Get("Preference-Applied"), tt.name)
			assertBody(t, tt.body, answer, tt.name)
		}
		assert.Empty(t, served.reported)
	})
}

// assertBody holds answer's body to want, JSON text, or "" for none.
func assertBody(t *testing.T, want string, answer *httptest.ResponseRecorder, name string) {
	t.Helper()
	if want == "" {
		assert.Empty(t, answer.Body.String(), name)
		return
	}
	assert.JSONEq(t, want, answer.Body.String(), name)
}
