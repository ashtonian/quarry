//go:build integration

package wire

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/rowtag"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/quarryhttp"
)

// revision is a row whose version a tagger names it by, soft-deleted so
// that it can be restored.
type revision struct {
	ID        string     `json:"id"      db:"id"        quarry:"filter,sort"`
	Name      string     `json:"name"    db:"name"      quarry:"filter,sort,patch"`
	Version   int64      `json:"version" db:"version"`
	DeletedAt *time.Time `json:"-"       db:"deleted_at"`
}

// The table revision's rows are in, and the prefix its routes are mounted at.
const (
	revisionsTable  = "wire_revisions"
	revisionsPrefix = "/wire_revisions"
)

// loadRevisions creates revision's table on db, holding v1, v2 and v3 each at
// version 1.
func loadRevisions(t *testing.T, b kit.SQLBackend, db *sql.DB) {
	t.Helper()
	table := kit.SQLTable{Name: revisionsTable, Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id").Required(), kit.Column[string]("name").Required(), kit.Column[int64]("version").Required(), kit.Column[time.Time]("deleted_at"),
	}}
	b.Load(t, db, table, [][]any{{"v1", "one", 1, nil}, {"v2", "two", 1, nil}, {"v3", "three", 1, nil}})
}

// revisionOptions are what a resource of revision's table declares.
func revisionOptions() []quarry.Option {
	options := []quarry.Option{quarry.VersionColumn("version"), quarry.DeletedColumn("deleted_at")}
	return options
}

// everyRow is a scope function that gives every request every row.
func everyRow(context.Context, exchange.Request) (quarry.Scope, error) {
	return quarry.Scope{}, nil
}

// servedRoutes is a route table mounted through quarryhttp, with the
// failures its answers reported.
type servedRoutes struct {
	handler  http.Handler
	reported []error
}

// serveRoutes mounts routes at prefix.
func serveRoutes(t *testing.T, prefix string, routes []exchange.Route) *servedRoutes {
	t.Helper()
	served := &servedRoutes{}
	report := func(_ *http.Request, err error) { served.reported = append(served.reported, err) }
	binding, err := quarryhttp.New(quarryhttp.WithReporter(report))
	require.NoError(t, err)
	mux := http.NewServeMux()
	require.NoError(t, binding.Mount(mux, prefix, routes))
	served.handler = mux
	return served
}

// wireCall is one request of a case: its body is JSON, and its header one
// field, written "Name: value".
type wireCall struct {
	method, target, header, body string
}

func (s *servedRoutes) send(t *testing.T, call wireCall) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), call.method, call.target, strings.NewReader(call.body))
	if call.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	name, value, sent := strings.Cut(call.header, ": ")
	if sent {
		req.Header.Set(name, value)
	}
	answer := httptest.NewRecorder()
	s.handler.ServeHTTP(answer, req)
	return answer
}

// problemOf decodes answer's problem.
func problemOf(t *testing.T, answer *httptest.ResponseRecorder) client.Error {
	t.Helper()
	var problem client.Error
	require.NoError(t, json.Unmarshal(answer.Body.Bytes(), &problem), answer.Body.String())
	return problem
}

// requiredPreconditions: under RequirePreconditions no request writes an
// existing row without If-Match. An item route holds it to the row's state;
// a batch patch or delete and a create that merges, which no one row's tag
// names, hold it only as "*", and their refusal names the item route. A
// create that writes no existing row runs without it, and so does a restore,
// whose row is outside every read. Each route's RequiresPrecondition says
// which it is.
func requiredPreconditions(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		loadRevisions(t, b, db)
		res, err := quarry.New[revision](p, revisionsTable, revisionOptions()...)
		require.NoError(t, err)
		tagger, err := rowtag.Version(res)
		require.NoError(t, err)
		routes, err := exchange.Routes(res, everyRow, exchange.WithTagger[revision](tagger), exchange.RequirePreconditions())
		require.NoError(t, err)

		requires := map[string]bool{}
		for _, route := range routes {
			requires[route.Method+" "+route.Path] = route.RequiresPrecondition
		}
		assert.Equal(t, map[string]bool{
			"GET ": false, "QUERY ": false, "POST query": false, "GET {id}": false,
			"PUT {id}": true, "PATCH {id}": true, "DELETE {id}": true,
			"PATCH ": true, "DELETE ": true, "POST ": true, "POST {id}/restore": false,
		}, requires)

		const (
			item     = revisionsPrefix + "/v1"
			batch    = revisionsPrefix + "?id[]=v1"
			merge    = revisionsPrefix + "?on_conflict=$key&resolution=merge"
			skip     = revisionsPrefix + "?on_conflict=$key&resolution=skip"
			renamed  = `{"name":"renamed"}`
			existing = `{"id":"v1","name":"merged"}`
		)
		served := serveRoutes(t, revisionsPrefix, routes)
		stored := func() [][]any {
			rows := b.TableRows(t, db, revisionsTable, "id", "name", "version")
			return rows
		}
		for _, tt := range []struct {
			name   string
			call   wireCall
			status int
			code   client.Code
			// route is the item route the refusal names, and etag the
			// answer's ETag.
			route, etag string
		}{
			{"a patch", wireCall{"PATCH", item, "", renamed}, 428, client.CodePreconditionRequired, "", ""},
			{"a replace", wireCall{"PUT", item, "", existing}, 428, client.CodePreconditionRequired, "", ""},
			{"a delete", wireCall{"DELETE", item, "", ""}, 428, client.CodePreconditionRequired, "", ""},
			{"a batch patch", wireCall{"PATCH", batch, "", renamed}, 428, client.CodePreconditionRequired, "PATCH {collection}/{id}", ""},
			{"a batch patch naming the row's tag", wireCall{"PATCH", batch, `If-Match: "1"`, renamed}, 412, client.CodePreconditionFailed, "", ""},
			{"a batch delete", wireCall{"DELETE", batch, "", ""}, 428, client.CodePreconditionRequired, "DELETE {collection}/{id}", ""},
			{"a batch delete naming the row's tag", wireCall{"DELETE", batch, `If-Match: "1"`, ""}, 412, client.CodePreconditionFailed, "", ""},
			{"a merge into the row", wireCall{"POST", merge, "", existing}, 428, client.CodePreconditionRequired, "PATCH {collection}/{id}", ""},
			{"a merge naming the row's tag", wireCall{"POST", merge, `If-Match: "1"`, existing}, 412, client.CodePreconditionFailed, "", ""},
			{"a create that leaves the row", wireCall{"POST", skip, "", existing}, 200, "", "", `"1"`},
			{"a patch under If-Match", wireCall{"PATCH", item, `If-Match: "1"`, renamed}, 200, "", "", `"2"`},
			{"a delete under If-Match", wireCall{"DELETE", item, `If-Match: "2"`, ""}, 200, "", "", ""},
			{"a restore", wireCall{"POST", item + "/restore", "", ""}, 200, "", "", `"4"`},
			{"a create", wireCall{"POST", revisionsPrefix, "", `{"id":"v4","name":"four"}`}, 201, "", "", `"1"`},
			{"a batch patch of any state", wireCall{"PATCH", batch, "If-Match: *", renamed}, 200, "", "", ""},
			{"a merge into any state", wireCall{"POST", merge, "If-Match: *", existing}, 200, "", "", `"6"`},
			{"a batch delete of any state", wireCall{"DELETE", batch, "If-Match: *", ""}, 200, "", "", ""},
		} {
			before := stored()
			answer := served.send(t, tt.call)
			require.Equal(t, tt.status, answer.Code, "%s: %s", tt.name, answer.Body)
			assert.Equal(t, tt.etag, answer.Header().Get("ETag"), tt.name)
			if tt.code == "" {
				continue
			}
			problem := problemOf(t, answer)
			assert.Equal(t, tt.code, problem.Code, tt.name)
			assert.Equal(t, before, stored(), "%s: refused with nothing written", tt.name)
			if tt.route != "" {
				assert.Equal(t, tt.route, problem.Details["route"], tt.name)
				assert.Contains(t, problem.Message, tt.route, tt.name)
			}
		}
		assert.Empty(t, served.reported)
	})
}
