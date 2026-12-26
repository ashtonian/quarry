//go:build integration

package quarrypgx_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarrypgx"
	"github.com/ashtonian/quarry/quarrypgx/internal/pgtest"
)

// deferNote is a row of df_notes, unique on id by its key and on slug by a
// constraint the resource declares.
type deferNote struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Slug string `json:"slug" db:"slug" quarry:"patch"`
}

const (
	deferrable = " DEFERRABLE INITIALLY IMMEDIATE"
	deferred   = " DEFERRABLE INITIALLY DEFERRED"
)

// openNotes is df_notes over one stored row, its key and its slug held by
// the constraints key and slug declare, on a provider whose check passed.
func openNotes(t *testing.T, key, slug string) (*quarry.Provider, *quarry.Resource[deferNote], *pgxpool.Pool) {
	t.Helper()
	pool := pgtest.PostgresPool(t)
	ctx := pgtest.Context(t)
	_, err := pool.Exec(ctx, `CREATE TABLE df_notes (id text NOT NULL, slug text NOT NULL, CONSTRAINT df_notes_id `+key+`, CONSTRAINT df_notes_slug `+slug+`);
		INSERT INTO df_notes VALUES ('n1', 's1')`)
	require.NoError(t, err)
	provider, err := quarrypgx.New(ctx, pool)
	require.NoError(t, err)
	notes, err := quarry.New[deferNote](provider, "df_notes", quarry.ClientKeys(), quarry.Unique("df_notes_slug", "slug"))
	require.NoError(t, err)
	require.NoError(t, provider.Check(ctx))
	return provider, notes, pool
}

func storedNotes(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(pgtest.Context(t), "SELECT id || ' ' || slug FROM df_notes ORDER BY 1")
	require.NoError(t, err)
	stored, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	return stored
}

// A key a deferrable constraint holds is a key: a create of a stored one is a
// conflict, whether the database refuses the statement or its COMMIT. No
// create resolves a conflict on one, since PostgreSQL takes no deferrable
// constraint for ON CONFLICT, and it is refused before any statement.
func TestRoutes_CreateOverADeferrableConstraint(t *testing.T) {
	for _, tt := range []struct {
		name, key, slug string
		// refused is the constraint an upsert on each target is refused
		// for; "" for a target one resolves on.
		refusedKey, refusedSlug string
	}{
		{name: "neither", key: "PRIMARY KEY (id)", slug: "UNIQUE (slug)"},
		{name: "an immediate key", key: "UNIQUE (id)" + deferrable, slug: "UNIQUE (slug)", refusedKey: "df_notes_id"},
		{name: "a deferred key", key: "UNIQUE (id)" + deferred, slug: "UNIQUE (slug)", refusedKey: "df_notes_id"},
		{name: "a deferred primary key", key: "PRIMARY KEY (id)" + deferred, slug: "UNIQUE (slug)", refusedKey: "df_notes_id"},
		{name: "a deferred unique constraint", key: "PRIMARY KEY (id)", slug: "UNIQUE (slug)" + deferred, refusedSlug: "df_notes_slug"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, notes, pool := openNotes(t, tt.key, tt.slug)
			scopeOf := func(context.Context, exchange.Request) (quarry.Scope, error) { return quarry.Scope{}, nil }
			routes, err := exchange.Routes(notes, scopeOf)
			require.NoError(t, err)
			post := func(body string, query url.Values) exchange.Response {
				req := exchange.Request{Method: http.MethodPost, Query: query, Media: "application/json", Body: strings.NewReader(body)}
				answer := kit.ServeRoute(t, routes, "", req)
				return answer
			}
			for name, body := range map[string]string{"key": `{"id":"n1","slug":"s9"}`, "slug": `{"id":"n9","slug":"s1"}`} {
				answer := post(body, nil)
				assert.Equal(t, http.StatusConflict, answer.Status, "a stored %s: %+v", name, answer.Body)
				problem, ok := answer.Body.(client.Error)
				require.True(t, ok, "a problem answer: %#v", answer.Body)
				assert.Equal(t, client.CodeConflict, problem.Code, name)
			}
			assert.Equal(t, []string{"n1 s1"}, storedNotes(t, pool))

			for _, target := range []struct{ name, refused, created, stored string }{
				{quarry.KeyConflict, tt.refusedKey, `{"id":"n2","slug":"s2"}`, `{"id":"n1","slug":"s1"}`},
				{"df_notes_slug", tt.refusedSlug, `{"id":"n3","slug":"s3"}`, `{"id":"n1","slug":"s1"}`},
			} {
				for _, resolution := range []string{exchange.ResolutionSkip, exchange.ResolutionMerge} {
					query := url.Values{exchange.ParamOnConflict: {target.name}, exchange.ParamResolution: {resolution}}
					created, stored := post(target.created, query), post(target.stored, query)
					if target.refused == "" {
						assert.Contains(t, []int{http.StatusCreated, http.StatusOK}, created.Status, "%s %s: %+v", target.name, resolution, created.Body)
						assert.Equal(t, http.StatusOK, stored.Status, "%s %s: %+v", target.name, resolution, stored.Body)
						continue
					}
					for _, answer := range []exchange.Response{created, stored} {
						assert.Equal(t, http.StatusUnprocessableEntity, answer.Status, "%s %s: %+v", target.name, resolution, answer.Body)
						problem, ok := answer.Body.(client.Error)
						require.True(t, ok, "a problem answer: %#v", answer.Body)
						assert.Equal(t, client.CodeConflictTargetUnusable, problem.Code)
						assert.Equal(t, exchange.ParamOnConflict, problem.Details[quarryerr.DetailParameter])
						assert.Equal(t, target.refused, problem.Details[quarryerr.DetailConstraint])
					}
				}
			}
			want := []string{"n1 s1"}
			if tt.refusedKey == "" {
				want = append(want, "n2 s2")
			}
			if tt.refusedSlug == "" {
				want = append(want, "n3 s3")
			}
			assert.Equal(t, want, storedNotes(t, pool))
		})
	}
}

// A constraint checked at COMMIT is the same constraint: its violation is the
// error a statement's is, whoever holds the transaction.
func TestCommit_ClassifiesAConstraintItChecks(t *testing.T) {
	provider, notes, pool := openNotes(t, "UNIQUE (id)"+deferred, "UNIQUE (slug)"+deferred)
	ctx := pgtest.Context(t)
	create := func(id, slug string) *quarry.CreateRequest {
		row, err := notes.Table().ParseCreate([]byte(`{"id":"` + id + `","slug":"` + slug + `"}`))
		require.NoError(t, err)
		return row
	}
	// index is the row the violation names: a create's of one row, and none
	// in a transaction that may hold other writes.
	requireViolated := func(err error, constraint string, index int) {
		t.Helper()
		require.ErrorIs(t, err, quarry.ErrConflict)
		require.NotErrorIs(t, err, quarry.ErrCommitUnknown)
		violated, ok := errors.AsType[*quarryerr.ConstraintError](err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, quarryerr.ConstraintUnique, violated.Kind)
		assert.Equal(t, "df_notes", violated.Table)
		assert.Equal(t, constraint, violated.Constraint)
		assert.Equal(t, index, violated.Index)
		statement, ok := errors.AsType[*quarryerr.StatementError](err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, string(observe.StageCommit), statement.Statement)
		assert.Equal(t, []string{"n1 s1"}, storedNotes(t, pool))
	}

	_, err := notes.Create(ctx, []*quarry.CreateRequest{create("n2", "s1")}, quarry.Scope{})
	requireViolated(err, "df_notes_slug", 0)

	err = provider.Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
		inTx, createErr := notes.In(tx)
		if createErr != nil {
			return createErr
		}
		_, createErr = inTx.Create(ctx, []*quarry.CreateRequest{create("n1", "s2")}, quarry.Scope{})
		return createErr
	})
	requireViolated(err, "df_notes_id", -1)

	own, err := pool.Begin(ctx)
	require.NoError(t, err)
	tx := quarrypgx.Tx(own)
	inTx, err := notes.In(tx)
	require.NoError(t, err)
	_, err = inTx.Create(ctx, []*quarry.CreateRequest{create("n1", "s2")}, quarry.Scope{})
	require.NoError(t, err)
	err = tx.Commit(ctx)
	requireViolated(err, "df_notes_id", -1)
}

// deferShelf is a row of df_shelves, which df_books reference.
type deferShelf struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

// A deferred foreign key refuses the delete it finds broken at COMMIT as an
// immediate one refuses the statement.
func TestDelete_AForeignKeyCheckedAtCommitRefuses(t *testing.T) {
	for _, tt := range []struct{ name, timing string }{{"at the statement", ""}, {"at the commit", deferred}} {
		t.Run(tt.name, func(t *testing.T) {
			pool := pgtest.PostgresPool(t)
			ctx := pgtest.Context(t)
			_, err := pool.Exec(ctx, `CREATE TABLE df_shelves (id text PRIMARY KEY);
				CREATE TABLE df_books (id text PRIMARY KEY, shelf_id text NOT NULL, CONSTRAINT df_books_shelf FOREIGN KEY (shelf_id) REFERENCES df_shelves (id)`+tt.timing+`);
				INSERT INTO df_shelves VALUES ('s1'); INSERT INTO df_books VALUES ('b1', 's1')`)
			require.NoError(t, err)
			provider, err := quarrypgx.New(ctx, pool)
			require.NoError(t, err)
			shelves, err := quarry.New[deferShelf](provider, "df_shelves", quarry.ClientKeys())
			require.NoError(t, err)

			_, err = shelves.Delete(ctx, quarry.ByID("s1"), quarry.Scope{})
			violated, ok := errors.AsType[*quarryerr.ConstraintError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, quarryerr.ConstraintReference, violated.Kind)
			assert.Equal(t, "df_shelves", violated.Table)
			assert.Equal(t, "df_books_shelf", violated.Constraint)
			coded, ok := exchange.Coded(err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, string(quarryerr.CodeReferenceViolated), coded.Code)
			var stored int
			err = pool.QueryRow(ctx, "SELECT count(*) FROM df_shelves").Scan(&stored)
			require.NoError(t, err)
			assert.Equal(t, 1, stored)
		})
	}
}
