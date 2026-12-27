//go:build integration

package wire

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/rowtag"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// counter is a version of a named integer type.
type counter int64

// countedRevision is a row of revision's table whose version is a counter.
type countedRevision struct {
	ID        string     `json:"id"      db:"id"        quarry:"filter,sort"`
	Name      string     `json:"name"    db:"name"      quarry:"filter,sort,patch"`
	Version   counter    `json:"version" db:"version"`
	DeletedAt *time.Time `json:"-"       db:"deleted_at"`
}

// namedVersionTags: rowtag.Version tags a row by a version field of a named
// integer type as it does by int64, through every one-row route that sends
// a tag, and a write holds to it.
func namedVersionTags(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		loadRevisions(t, b, db)
		res, err := quarry.New[countedRevision](p, revisionsTable, revisionOptions()...)
		require.NoError(t, err)
		tagger, err := rowtag.Version(res)
		require.NoError(t, err)
		routes, err := exchange.Routes(res, everyRow, exchange.WithTagger[countedRevision](tagger))
		require.NoError(t, err)
		served := serveRoutes(t, revisionsPrefix, routes)
		const item = revisionsPrefix + "/v1"
		for _, tt := range []struct {
			name   string
			call   wireCall
			status int
			etag   string
		}{
			{"get", wireCall{"GET", item, "", ""}, 200, `"1"`},
			{"get unchanged", wireCall{"GET", item, `If-None-Match: "1"`, ""}, 304, `"1"`},
			{"create", wireCall{"POST", revisionsPrefix, "", `{"id":"v9","name":"nine"}`}, 201, `"1"`},
			{"replace", wireCall{"PUT", item, `If-Match: "1"`, `{"id":"v1","name":"replaced"}`}, 200, `"2"`},
			{"patch", wireCall{"PATCH", item, `If-Match: "2"`, `{"name":"patched"}`}, 200, `"3"`},
			{"patch of a state the row left", wireCall{"PATCH", item, `If-Match: "2"`, `{"name":"stale"}`}, 412, ""},
			{"delete", wireCall{"DELETE", item, `If-Match: "3"`, ""}, 200, ""},
			{"restore", wireCall{"POST", item + "/restore", "", ""}, 200, `"5"`},
		} {
			answer := served.send(t, tt.call)
			require.Equal(t, tt.status, answer.Code, "%s: %s", tt.name, answer.Body)
			assert.Equal(t, tt.etag, answer.Header().Get("ETag"), tt.name)
		}
		assert.Empty(t, served.reported)
	})
}

// errUntaggable is a tagger's failure to name a row.
var errUntaggable = errors.New("the row has no tag this tagger can write")

// failingTagger tags a row by its name, and fails for one named
// "untaggable". One with reads has its row read again in the write's
// transaction, as a tagger's whose tag covers more than the columns is.
type failingTagger struct {
	reads []quarry.GetOption
}

func (f failingTagger) Reads() []quarry.GetOption { return f.reads }

func (f failingTagger) Tag(row quarry.Row[revision]) (string, error) {
	if row.Item.Name == "untaggable" {
		return "", errUntaggable
	}
	return row.Item.Name, nil
}

// untaggableWrites: a one-row write whose row the tagger fails to name is
// undone and answered as the failure it is, on every route that sends a
// tag, with or without a precondition and whatever the tagger reads beside
// the row. The row is tagged in the write's transaction, so no such route
// stores a row a get cannot name, and the tagger's error goes to the
// reporter.
func untaggableWrites(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		const (
			item     = revisionsPrefix + "/v1"
			unnamed  = `{"name":"untaggable"}`
			whole    = `{"id":"v1","name":"untaggable"}`
			inserted = `{"id":"v9","name":"untaggable"}`
			merge    = revisionsPrefix + "?on_conflict=$key&resolution=merge"
			// renamed names v1 as a writer outside the routes does, since no
			// route stores the name.
			renamed = "UPDATE " + revisionsTable + " SET name = 'untaggable' WHERE id = 'v1'"
		)
		kept := []string{"one", "three", "two"}
		byRead := []quarry.GetOption{quarry.Primary()}
		for _, tt := range []struct {
			name string
			// before are writes sent first, and outside a statement run on the
			// database after them, for the state call finds.
			before  []wireCall
			outside string
			call    wireCall
			reads   []quarry.GetOption
			// names are the live rows' names call leaves.
			names []string
		}{
			{name: "create", call: wireCall{"POST", revisionsPrefix, "", inserted}, names: kept},
			{name: "merge", call: wireCall{"POST", merge, "", whole}, names: kept},
			{name: "replace", call: wireCall{"PUT", item, "", whole}, names: kept},
			{name: "patch", call: wireCall{"PATCH", item, "", unnamed}, names: kept},
			{name: "patch, minimal", call: wireCall{"PATCH", item, "Prefer: return=minimal", unnamed}, names: kept},
			{
				name: "restore", before: []wireCall{{"DELETE", item, "", ""}}, outside: renamed,
				call: wireCall{"POST", item + "/restore", "", ""}, names: []string{"three", "two"},
			},
			{name: "patch under If-Match", call: wireCall{"PATCH", item, `If-Match: "one"`, unnamed}, names: kept},
			{name: "patch tagged by a read", call: wireCall{"PATCH", item, "", unnamed}, reads: byRead, names: kept},
			{name: "create tagged by a read", call: wireCall{"POST", revisionsPrefix, "", inserted}, reads: byRead, names: kept},
		} {
			t.Run(tt.name, func(t *testing.T) {
				p, db := b.Open(t)
				loadRevisions(t, b, db)
				res, err := quarry.New[revision](p, revisionsTable, revisionOptions()...)
				require.NoError(t, err)
				routes, err := exchange.Routes(res, everyRow, exchange.WithTagger[revision](failingTagger{reads: tt.reads}))
				require.NoError(t, err)
				served := serveRoutes(t, revisionsPrefix, routes)
				for _, call := range tt.before {
					sent := served.send(t, call)
					require.Equal(t, 200, sent.Code, sent.Body.String())
				}
				if tt.outside != "" {
					_, err = db.ExecContext(t.Context(), tt.outside)
					require.NoError(t, err)
				}
				served.reported = nil
				answer := served.send(t, tt.call)
				require.Equal(t, 500, answer.Code, answer.Body.String())
				assert.Equal(t, client.CodeInternal, problemOf(t, answer).Code)
				assert.Empty(t, answer.Header().Get("ETag"))
				require.Len(t, served.reported, 1)
				require.ErrorIs(t, served.reported[0], errUntaggable)
				page := served.send(t, wireCall{"GET", revisionsPrefix + "?sort=name&fields=name", "", ""})
				var stored client.Page[revision]
				require.NoError(t, json.Unmarshal(page.Body.Bytes(), &stored), page.Body.String())
				names := make([]string, len(stored.Items))
				for i, row := range stored.Items {
					names[i] = row.Name
				}
				assert.Equal(t, tt.names, names, "the rows as stored")
			})
		}
	})
}
