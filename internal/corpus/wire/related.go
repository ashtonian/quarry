//go:build integration

package wire

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/rowtag"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// pad is a row that relates labels through a pair table and has notes.
type pad struct {
	ID      string `json:"id"      db:"id"      quarry:"filter,sort"`
	Name    string `json:"name"    db:"name"    quarry:"filter,sort,patch"`
	Version int64  `json:"version" db:"version"`
}

type padLabel struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Text string `json:"text" db:"text" quarry:"filter,sort"`
}

type padNote struct {
	ID    string `json:"id"     db:"id"     quarry:"filter,sort"`
	PadID string `json:"pad_id" db:"pad_id" quarry:"filter"`
	Text  string `json:"text"   db:"text"   quarry:"filter,sort"`
}

// loadPads creates the pads' tables on db: the pad p1 labelled red, with
// one note, and the label blue it does not have.
func loadPads(t *testing.T, b kit.SQLBackend, db *sql.DB) {
	t.Helper()
	id, text := kit.Column[string]("id").Required(), kit.Column[string]("text").Required()
	padID, labelID := kit.Column[string]("pad_id").Required(), kit.Column[string]("label_id").Required()
	key := []string{"id"}
	b.Load(t, db, kit.SQLTable{Name: "pads", Key: key, Columns: []kit.SQLColumn{
		id, kit.Column[string]("name").Required(), kit.Column[int64]("version").Required(),
	}}, [][]any{{"p1", "one", 1}})
	b.Load(t, db, kit.SQLTable{Name: "pad_labels", Key: key, Columns: []kit.SQLColumn{id, text}}, [][]any{{"red", "red"}, {"blue", "blue"}})
	b.Load(t, db, padPairs(padID, labelID), [][]any{{"p1", "red"}})
	b.Load(t, db, kit.SQLTable{Name: "pad_notes", Key: key, Columns: []kit.SQLColumn{id, padID, text}}, [][]any{{"n1", "p1", "first"}})
}

// padPairs is the table that pairs pads and labels.
func padPairs(columns ...kit.SQLColumn) kit.SQLTable {
	pairs := kit.SQLTable{Name: "pad_label_pairs", Key: []string{"pad_id", "label_id"}, Columns: columns}
	return pairs
}

// padResource is the pads' resource on p, their labels related with
// options.
func padResource(t *testing.T, p *quarry.Provider, options ...quarry.RelationOption) *quarry.Resource[pad] {
	t.Helper()
	pads, err := quarry.Define[pad]("pads", quarry.VersionColumn("version"))
	require.NoError(t, err)
	labels, err := quarry.Define[padLabel]("pad_labels")
	require.NoError(t, err)
	notes, err := quarry.Define[padNote]("pad_notes")
	require.NoError(t, err)
	options = append(options, quarry.Includable(), quarry.Expandable())
	model, err := quarry.NewModel(
		quarry.Related(pads, "labels", quarry.ManyToMany(labels, quarry.Through("pad_label_pairs", "pad_id", "label_id"), options...)),
		quarry.Related(pads, "notes", quarry.HasMany(notes, "pad_id", quarry.Expandable(), quarry.OnDelete(quarry.Orphan))),
	)
	require.NoError(t, err)
	bound, err := model.Bind(p)
	require.NoError(t, err)
	res := quarry.Of(bound, pads)
	return res
}

// padAnswer is what a get of a pad answers of its relations.
type padAnswer struct {
	Relations map[string][]string            `json:"_relations"`
	Expanded  map[string]map[string]padLabel `json:"_expanded"`
}

// relatedTags: a get whose body carries related rows sends a tag that names
// them beside the row, under either tagger rowtag ships and whether a write
// may change the relation or not. A get is 304 only while the body it would
// send is the one the tag was sent with, and every tag a get sends holds a
// write to the row's own state.
func relatedTags(t *testing.T, engine kit.Engine) {
	version := func(res *quarry.Resource[pad]) (exchange.Tagger[pad], error) {
		tagger, err := rowtag.Version(res)
		return tagger, err
	}
	digest := func(res *quarry.Resource[pad]) (exchange.Tagger[pad], error) {
		tagger, err := rowtag.Digest(res)
		return tagger, err
	}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, tt := range []struct {
			name    string
			tagger  func(*quarry.Resource[pad]) (exchange.Tagger[pad], error)
			options []quarry.RelationOption
			// pairMoves is a tagger that names the pad's labels, so that a
			// pair added gives the pad itself another tag.
			pairMoves bool
		}{
			{"version", version, nil, false},
			{"version, writable", version, []quarry.RelationOption{quarry.Writable()}, false},
			{"digest", digest, nil, false},
			{"digest, writable", digest, []quarry.RelationOption{quarry.Writable()}, true},
		} {
			t.Run(tt.name, func(t *testing.T) {
				p, db := b.Open(t)
				loadPads(t, b, db)
				res := padResource(t, p, tt.options...)
				tagger, err := tt.tagger(res)
				require.NoError(t, err)
				routes, err := exchange.Routes(res, everyRow, exchange.WithTagger(tagger))
				require.NoError(t, err)
				served := serveRoutes(t, "/pads", routes)
				pads := padReads{t: t, served: served}

				plain := pads.fresh("/pads/p1", "")
				expanded := pads.fresh("/pads/p1?expand=labels", "")
				assert.Equal(t, "red", pads.last.Expanded["labels"]["red"].Text)
				included := pads.fresh("/pads/p1?include=labels", "")
				assert.Equal(t, []string{"red"}, pads.last.Relations["labels"])
				noted := pads.fresh("/pads/p1?expand=notes", "")
				assert.NotEqual(t, plain, expanded)
				assert.NotEqual(t, plain, included)
				assert.NotEqual(t, expanded, included)
				pads.unchanged("/pads/p1", plain)
				pads.unchanged("/pads/p1?expand=labels", expanded)
				pads.unchanged("/pads/p1?include=labels", included)
				pads.unchanged("/pads/p1?expand=notes", noted)

				execPads(t, db, "UPDATE pad_labels SET text = 'crimson' WHERE id = 'red'")
				expanded = pads.fresh("/pads/p1?expand=labels", expanded)
				assert.Equal(t, "crimson", pads.last.Expanded["labels"]["red"].Text)
				pads.unchanged("/pads/p1?include=labels", included)
				pads.unchanged("/pads/p1", plain)

				execPads(t, db, "UPDATE pad_notes SET text = 'second' WHERE id = 'n1'")
				pads.fresh("/pads/p1?expand=notes", noted)

				b.Insert(t, db, padPairs(kit.Column[string]("pad_id"), kit.Column[string]("label_id")), []any{"p1", "blue"})
				pads.fresh("/pads/p1?include=labels", included)
				assert.ElementsMatch(t, []string{"blue", "red"}, pads.last.Relations["labels"])
				expanded = pads.fresh("/pads/p1?expand=labels", expanded)
				if tt.pairMoves {
					plain = pads.fresh("/pads/p1", plain)
				} else {
					pads.unchanged("/pads/p1", plain)
				}

				// A get's If-Match is held to the tag that get sends.
				assert.Equal(t, 200, pads.send(wireCall{"GET", "/pads/p1?expand=labels", "If-Match: " + expanded, ""}).Code)
				assert.Equal(t, 412, pads.send(wireCall{"GET", "/pads/p1?expand=labels", "If-Match: " + plain, ""}).Code)
				// A write's is held to the pad, whichever get answered the tag,
				// and stays so when a related row alone changes.
				execPads(t, db, "UPDATE pad_labels SET text = 'scarlet' WHERE id = 'red'")
				assert.Equal(t, 412, pads.send(wireCall{"PATCH", "/pads/p1", "If-None-Match: " + expanded, `{"name":"two"}`}).Code)
				written := pads.send(wireCall{"PATCH", "/pads/p1", "If-Match: " + expanded, `{"name":"two"}`})
				assert.Equal(t, 200, written.Code, written.Body)
				assert.Equal(t, 412, pads.send(wireCall{"PATCH", "/pads/p1", "If-Match: " + expanded, `{"name":"three"}`}).Code, "the pad left the state the tag names")
				assert.Equal(t, 412, pads.send(wireCall{"PATCH", "/pads/p1", "If-Match: " + plain, `{"name":"three"}`}).Code)
				plain = pads.fresh("/pads/p1", plain)
				assert.Equal(t, written.Header().Get("ETag"), plain, "a write answers the tag a plain get sends")
				assert.Equal(t, 200, pads.send(wireCall{"DELETE", "/pads/p1", "If-Match: " + plain, ""}).Code)
				assert.Empty(t, served.reported)
			})
		}
	})
}

// execPads runs statement on db, as a writer outside the pads' resource.
func execPads(t *testing.T, db *sql.DB, statement string) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), statement)
	require.NoError(t, err)
}

// padReads sends gets of a pad and keeps the last body.
type padReads struct {
	t      *testing.T
	served *servedRoutes
	last   padAnswer
}

func (r *padReads) send(call wireCall) *httptest.ResponseRecorder {
	r.t.Helper()
	answer := r.served.send(r.t, call)
	return answer
}

// fresh gets target as a client that holds held, "" for none, and is
// answered the pad with another tag, which it returns.
func (r *padReads) fresh(target, held string) string {
	r.t.Helper()
	header := ""
	if held != "" {
		header = "If-None-Match: " + held
	}
	answer := r.send(wireCall{"GET", target, header, ""})
	assert.Equal(r.t, 200, answer.Code, "%s holding %s", target, held)
	etag := answer.Header().Get("ETag")
	assert.NotEmpty(r.t, etag, target)
	assert.NotEqual(r.t, held, etag, target)
	r.last = padAnswer{}
	if answer.Code == 200 {
		require.NoError(r.t, json.Unmarshal(answer.Body.Bytes(), &r.last))
	}
	return etag
}

// unchanged gets target as a client that holds held, and is answered that
// nothing changed.
func (r *padReads) unchanged(target, held string) {
	r.t.Helper()
	answer := r.send(wireCall{"GET", target, "If-None-Match: " + held, ""})
	assert.Equal(r.t, 304, answer.Code, "%s holding %s", target, held)
	assert.Equal(r.t, held, answer.Header().Get("ETag"), target)
}
