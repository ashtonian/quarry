//go:build integration

package reads

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/quarryerr"
)

// searchedNote is a row of sl_notes, searched by its body.
type searchedNote struct {
	ID   string  `json:"id"   db:"id"   quarry:"filter,sort"`
	Code *string `json:"code" db:"code" quarry:"filter,patch"`
	Body string  `json:"body" db:"body" quarry:"search,patch"`
}

// PostgreSQL refuses a text search vector past 1,048,575 bytes. Without the
// index that serves the search, a stored text past it fails every search that
// reads it; with the index, the write that would store it is refused as a value
// too long, and searches go on answering.
func searchLanguageBesideATextPastItsLimit(t *testing.T, engine kit.Engine) {
	words := make([]string, 110_000)
	for i := range words {
		words[i] = "w" + strconv.FormatInt(int64(i)*7919, 16)
	}
	long := strings.Join(words, " ")
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		table := kit.SQLTable{Name: "sl_notes", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), kit.Column[*string]("code"), kit.Column[string]("body").Required(),
		}}
		drill := []any{"a", nil, "a cordless drill"}
		b.Load(t, db, table, [][]any{drill})
		notes, err := quarry.New[searchedNote](p, "sl_notes", quarry.ClientKeys(), quarry.SearchLanguage("english"), quarry.ParserOptions(core.WithMaxInputSize(4<<20)))
		require.NoError(t, err)
		ctx := t.Context()
		drills := func(t *testing.T) ([]string, error) {
			t.Helper()
			req, parseErr := notes.Table().ParseListInput(quarry.ListInput{Search: "drill"})
			require.NoError(t, parseErr)
			page, listErr := notes.List(ctx, req, quarry.Scope{})
			if listErr != nil {
				return nil, listErr
			}
			ids := make([]string, len(page.Items))
			for i, item := range page.Items {
				ids[i] = item.ID
			}
			return ids, nil
		}
		body := func(t *testing.T, rows ...searchedNote) []*quarry.CreateRequest {
			t.Helper()
			encoded, encodeErr := json.Marshal(rows)
			require.NoError(t, encodeErr)
			parsed, parseErr := notes.Table().ParseCreateBatch(encoded)
			require.NoError(t, parseErr)
			return parsed
		}

		b.Insert(t, db, table, []any{"long", nil, long})
		found, err := drills(t)
		if b.Engine == kit.Cockroach {
			require.NoError(t, err, "CockroachDB limits no vector")
			assert.Equal(t, []string{"a"}, found)
			return
		}
		failed, ok := errors.AsType[*quarryerr.StatementError](err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, "page", failed.Statement)
		_, violated := errors.AsType[*quarryerr.ConstraintError](err)
		assert.False(t, violated, "a read violates nothing")

		// A deleted row another transaction may still see would be indexed too.
		dbtest.Exec(t, db, "TRUNCATE sl_notes",
			"CREATE INDEX sl_notes_search ON sl_notes USING gin (to_tsvector('english', coalesce(body, '')))",
			"CREATE INDEX sl_notes_code ON sl_notes (code)")
		b.Insert(t, db, table, drill)
		refuses := func(t *testing.T, err error, member string, index int) {
			t.Helper()
			ce, refused := errors.AsType[*quarryerr.ConstraintError](err)
			require.True(t, refused, "%v", err)
			assert.Equal(t, quarryerr.ConstraintRange, ce.Kind)
			assert.Equal(t, []string{member}, ce.Members)
			assert.Equal(t, index, ce.Index)
			coded, answered := exchange.Coded(err)
			require.True(t, answered, "the client's to correct")
			assert.Equal(t, string(quarryerr.CodeValueOutOfRange), coded.Code)
		}
		_, err = notes.Create(ctx, body(t, searchedNote{ID: "b", Body: "a hammer"}, searchedNote{ID: "c", Body: long}), quarry.Scope{})
		refuses(t, err, "body", 1)
		patch, err := notes.Table().ParseMergePatch([]byte(`{"body":` + strconv.Quote(long) + `}`))
		require.NoError(t, err)
		_, err = notes.Update(ctx, patch, quarry.ByID("a"), quarry.Scope{})
		refuses(t, err, "body", -1)
		code := strings.Join(words[:3000], "")
		_, err = notes.Create(ctx, body(t, searchedNote{ID: "d", Code: &code, Body: "a saw"}), quarry.Scope{})
		refuses(t, err, "code", 0)

		found, err = drills(t)
		require.NoError(t, err)
		assert.Equal(t, []string{"a"}, found, "every search still answers")
	})
}
