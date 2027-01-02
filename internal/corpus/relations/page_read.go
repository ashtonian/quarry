//go:build integration

package relations

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
)

// pageOwner and pageTag are paired by read_pairs.
type pageOwner struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Rank int64  `json:"rank" db:"rank" quarry:"filter,sort,patch"`
}

type pageTag struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

// includesReadWithTheirPage: an include names the rows of the page it is listed
// with and no other, whatever their keys spell, where the page's statement
// reads it (filtersql.PageRead): of every row, of no row, and of a page cut at
// its size, whose statement reads the row past it too.
func includesReadWithTheirPage(t *testing.T, engine kit.Engine) {
	ids := []string{`a,"b"}`, `c d`, `NULL`, `x\y`, `{1,2}`, `it's`, `é`, ` `}
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		for _, ddl := range []string{
			"CREATE TABLE read_owners (id TEXT PRIMARY KEY, rank BIGINT NOT NULL)",
			"CREATE TABLE read_tags (id TEXT PRIMARY KEY)",
			"CREATE TABLE read_pairs (owner_id TEXT NOT NULL, tag_id TEXT NOT NULL, PRIMARY KEY (owner_id, tag_id))",
		} {
			_, err := db.ExecContext(t.Context(), ddl)
			require.NoError(t, err)
		}
		tags := quarry.MustDefine[pageTag]("read_tags")
		owners := quarry.MustDefine[pageOwner]("read_owners")
		model := quarry.MustModel(quarry.Related(owners, "tags", quarry.ManyToMany(tags, quarry.Through("read_pairs", "owner_id", "tag_id"), quarry.Includable())))
		r := quarry.Of(quarrytest.BindModel(t, model, p), owners)

		want := map[string][]string{}
		for i, id := range ids {
			tag := fmt.Sprintf("t%d", i)
			for _, insert := range []string{
				fmt.Sprintf("INSERT INTO read_owners VALUES (%s, %d)", b.Dialect.QuoteLiteral(id), i),
				fmt.Sprintf("INSERT INTO read_tags VALUES (%s)", b.Dialect.QuoteLiteral(tag)),
				fmt.Sprintf("INSERT INTO read_pairs VALUES (%s, %s)", b.Dialect.QuoteLiteral(id), b.Dialect.QuoteLiteral(tag)),
			} {
				_, err := db.ExecContext(t.Context(), insert)
				require.NoError(t, err)
			}
			want[id] = []string{tag}
		}
		// pages are listed in this order, outside a transaction and then in one.
		pages := []struct {
			name  string
			query url.Values
			want  map[string][]string
		}{
			{"every owner, by its own key", url.Values{}, want},
			{"an empty page after a page of rows", url.Values{"filter": {`{"rank":-1}`}}, nil},
			{"a page cut at its size", url.Values{"page_size": {"1"}}, map[string][]string{ids[0]: want[ids[0]]}},
		}
		list := func(r *quarry.Resource[pageOwner], in string) {
			for _, page := range pages {
				page.query.Set("include", "tags")
				page.query.Set("sort", "rank")
				req, err := r.Table().ParseList(page.query)
				require.NoError(t, err)
				read, err := r.List(t.Context(), req, quarry.Scope{})
				require.NoError(t, err)
				assert.Equal(t, page.want, read.Relations["tags"], "%s, %s", page.name, in)
			}
		}
		list(r, "outside a transaction")
		tx, err := p.Begin(t.Context())
		require.NoError(t, err)
		defer func() { assert.NoError(t, tx.Rollback(t.Context())) }()
		scoped, err := r.In(tx)
		require.NoError(t, err)
		list(scoped, "in a transaction")
	})
}

// includesOfALockingGetReadAfterItsLock: a get with ForUpdate that waits for
// another transaction's write of its row returns what that transaction
// committed, of the row and of its relations: they are read once the lock is
// held, not in the snapshot of the statement that waited for it.
func includesOfALockingGetReadAfterItsLock(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		for _, statement := range []string{
			"CREATE TABLE read_owners (id TEXT PRIMARY KEY, rank BIGINT NOT NULL)",
			"CREATE TABLE read_tags (id TEXT PRIMARY KEY)",
			"CREATE TABLE read_pairs (owner_id TEXT NOT NULL, tag_id TEXT NOT NULL, PRIMARY KEY (owner_id, tag_id))",
			"INSERT INTO read_owners VALUES ('o1', 1)",
			"INSERT INTO read_tags VALUES ('t1'), ('t2')",
			"INSERT INTO read_pairs VALUES ('o1', 't1')",
		} {
			_, err := db.ExecContext(t.Context(), statement)
			require.NoError(t, err)
		}
		tags := quarry.MustDefine[pageTag]("read_tags")
		owners := quarry.MustDefine[pageOwner]("read_owners")
		model := quarry.MustModel(quarry.Related(owners, "tags", quarry.ManyToMany(tags, quarry.Through("read_pairs", "owner_id", "tag_id"), quarry.Includable())))
		r := quarry.Of(quarrytest.BindModel(t, model, p), owners)
		req, err := r.Table().ParseGet(url.Values{"include": {"tags"}})
		require.NoError(t, err)
		tx, err := p.Begin(t.Context())
		require.NoError(t, err)
		defer func() { assert.NoError(t, tx.Rollback(context.WithoutCancel(t.Context()))) }()
		reader, err := r.In(tx)
		require.NoError(t, err)

		writer, err := db.BeginTx(t.Context(), nil)
		require.NoError(t, err)
		defer func() { _ = writer.Rollback() }()
		for _, statement := range []string{
			"UPDATE read_owners SET rank = 2 WHERE id = 'o1'",
			"INSERT INTO read_pairs VALUES ('o1', 't2')",
		} {
			_, err = writer.ExecContext(t.Context(), statement)
			require.NoError(t, err)
		}
		type got struct {
			row quarry.Row[pageOwner]
			err error
		}
		read := make(chan got, 1)
		go func() {
			row, err := reader.Get(t.Context(), req, quarry.Key{"o1"}, quarry.Scope{}, quarry.ForUpdate())
			read <- got{row: row, err: err}
		}()
		kit.AwaitRowLockWaiter(t, b, db, "read_owners")
		require.NoError(t, writer.Commit())
		locked := <-read
		require.NoError(t, locked.err)
		assert.Equal(t, int64(2), locked.row.Item.Rank)
		assert.Equal(t, []string{"t1", "t2"}, locked.row.Relations["tags"])
	})
}

// includesOfACollatedKey: an include names the related rows of an owner whose key
// is of a collation of its own, paired by a column of plain text, which
// CockroachDB does not compare with it.
func includesOfACollatedKey(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		collated := `"C"`
		if b.Engine == kit.Cockroach {
			collated = `"und-u-ks-level2"`
		}
		for _, statement := range []string{
			"CREATE TABLE read_owners (id TEXT COLLATE " + collated + " PRIMARY KEY, rank BIGINT NOT NULL)",
			"CREATE TABLE read_tags (id TEXT PRIMARY KEY)",
			"CREATE TABLE read_pairs (owner_id TEXT NOT NULL, tag_id TEXT NOT NULL, PRIMARY KEY (owner_id, tag_id))",
			"INSERT INTO read_owners VALUES ('o1', 1)",
			"INSERT INTO read_tags VALUES ('t1')",
			"INSERT INTO read_pairs VALUES ('o1', 't1')",
		} {
			_, err := db.ExecContext(t.Context(), statement)
			require.NoError(t, err)
		}
		owners := quarry.MustDefine[pageOwner]("read_owners")
		tags := quarry.MustDefine[pageTag]("read_tags")
		model := quarry.MustModel(quarry.Related(owners, "tags", quarry.ManyToMany(tags, quarry.Through("read_pairs", "owner_id", "tag_id"), quarry.Includable())))
		r := quarry.Of(quarrytest.BindModel(t, model, p), owners)
		req, err := r.Table().ParseList(url.Values{"include": {"tags"}})
		require.NoError(t, err)
		page, err := r.List(t.Context(), req, quarry.Scope{})
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{"o1": {"t1"}}, page.Relations["tags"])
	})
}

// writesOfACollatedKey: an update that reads its row first, and one that changes
// its relation, reach a row whose key is of a collation of its own, paired by a
// column of plain text.
func writesOfACollatedKey(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		collated := `"C"`
		if b.Engine == kit.Cockroach {
			collated = `"und-u-ks-level2"`
		}
		for _, statement := range []string{
			"CREATE TABLE read_owners (id TEXT COLLATE " + collated + " PRIMARY KEY, rank BIGINT NOT NULL)",
			"CREATE TABLE read_tags (id TEXT PRIMARY KEY)",
			"CREATE TABLE read_pairs (owner_id TEXT NOT NULL, tag_id TEXT NOT NULL, PRIMARY KEY (owner_id, tag_id))",
			"INSERT INTO read_owners VALUES ('o1', 1)",
			"INSERT INTO read_tags VALUES ('t1'), ('t2')",
			"INSERT INTO read_pairs VALUES ('o1', 't1')",
		} {
			_, err := db.ExecContext(t.Context(), statement)
			require.NoError(t, err)
		}
		owners := quarry.MustDefine[pageOwner]("read_owners")
		tags := quarry.MustDefine[pageTag]("read_tags")
		model := quarry.MustModel(quarry.Related(owners, "tags", quarry.ManyToMany(tags, quarry.Through("read_pairs", "owner_id", "tag_id"), quarry.Writable())))
		r := quarry.Of(quarrytest.BindModel(t, model, p), owners)
		for _, write := range []struct {
			body string
			opts []quarry.UpdateOption
		}{
			{`{"rank":2}`, []quarry.UpdateOption{quarry.SkipUnchanged()}},
			{`{"tags":["t2"]}`, nil},
		} {
			parsed, err := r.Table().ParseMergePatch([]byte(write.body))
			require.NoError(t, err)
			res, err := r.Update(t.Context(), parsed, quarry.ByID("o1"), quarry.Scope{}, write.opts...)
			require.NoError(t, err, write.body)
			require.Len(t, res.Changed, 1, write.body)
			assert.Equal(t, int64(2), res.Changed[0].Rank)
		}
		assert.Equal(t, []string{"t2"}, kit.ColumnOf(t, b, db, "read_pairs", "tag_id", "owner_id", "o1"))
	})
}

// pageNote belongs to a pageTag by its tag_id.
type pageNote struct {
	ID    string `json:"id"     db:"id"     quarry:"filter,sort"`
	TagID string `json:"tag_id" db:"tag_id"`
}

// laterExpansionFails: a one-snapshot list whose second level of expansions
// fails, once the page and the first have read, names that one, returns no
// page, and leaves the connection to the next list.
func laterExpansionFails(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		exec := func(statement string) {
			_, err := db.ExecContext(t.Context(), statement)
			require.NoError(t, err)
		}
		for _, statement := range []string{
			"CREATE TABLE read_owners (id TEXT PRIMARY KEY, rank BIGINT NOT NULL)",
			"CREATE TABLE read_tags (id TEXT PRIMARY KEY)",
			"CREATE TABLE read_notes (id TEXT PRIMARY KEY, tag_id TEXT NOT NULL)",
			"CREATE TABLE read_pairs (owner_id TEXT NOT NULL, tag_id TEXT NOT NULL, PRIMARY KEY (owner_id, tag_id))",
			"INSERT INTO read_owners VALUES ('o1', 1)",
			"INSERT INTO read_tags VALUES ('t1')",
			"INSERT INTO read_notes VALUES ('n1', 't1')",
			"INSERT INTO read_pairs VALUES ('o1', 't1')",
		} {
			exec(statement)
		}
		owners := quarry.MustDefine[pageOwner]("read_owners", quarry.ExpandDepth(2))
		tags := quarry.MustDefine[pageTag]("read_tags", quarry.ExpandDepth(2))
		notes := quarry.MustDefine[pageNote]("read_notes")
		model := quarry.MustModel(
			quarry.Related(owners, "tags", quarry.ManyToMany(tags, quarry.Through("read_pairs", "owner_id", "tag_id"), quarry.Expandable())),
			quarry.Related(tags, "notes", quarry.HasMany(notes, "tag_id", quarry.Expandable(), quarry.OnDelete(quarry.Orphan))),
		)
		r := quarry.Of(quarrytest.BindModel(t, model, p), owners)
		req, err := r.Table().ParseList(url.Values{"expand": {"tags.notes"}})
		require.NoError(t, err)
		list := func() (map[string][]string, error) {
			page, err := r.List(t.Context(), req, quarry.Scope{}, quarry.OneSnapshot())
			if err != nil {
				assert.Nil(t, page)
				return nil, err
			}
			related := page.Relations["tags.notes"]
			return related, nil
		}
		want := map[string][]string{"t1": {"n1"}}
		got, err := list()
		require.NoError(t, err)
		assert.Equal(t, want, got)

		exec("ALTER TABLE read_notes RENAME TO read_notes_kept")
		_, err = list()
		failed, ok := errors.AsType[*quarryerr.StatementError](err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, "expand tags.notes", failed.Statement)

		exec("ALTER TABLE read_notes_kept RENAME TO read_notes")
		got, err = list()
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})
}
