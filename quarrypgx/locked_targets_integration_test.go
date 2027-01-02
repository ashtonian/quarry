//go:build integration

package quarrypgx_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarrypgx"
	"github.com/ashtonian/quarry/quarryplan"
)

// A write whose first statement locks its targets reaches those rows alone
// afterwards. Under READ COMMITTED each statement reads its own snapshot,
// so a statement that read the target again would reach a row that came
// to match it in between, here one another transaction restored: it would
// lock that row after rows of higher keys, and deadlock with a write that
// locks the same rows in key order, or write a row its judge never read.
// Each case holds the write between its first statement and the next, by a lock
// the next waits for (restoredWhile) or, where the write's judge runs between
// them, by pauseAt, while another transaction restores the row; nothing depends
// on timing.

// pauseAt holds the first stage named stage, at its start or, when atEnd,
// at its end, until resume.
type pauseAt struct {
	stage   observe.StageName
	atEnd   bool
	armed   atomic.Bool
	reached chan struct{}
	release chan struct{}
	resumed sync.Once
}

// newPauseAt is a pause at stage that resumes once the test ends, whatever
// failed first, so no write is left held.
func newPauseAt(t *testing.T, stage observe.StageName, atEnd bool) *pauseAt {
	p := &pauseAt{stage: stage, atEnd: atEnd, reached: make(chan struct{}), release: make(chan struct{})}
	p.armed.Store(true)
	t.Cleanup(p.resume)
	return p
}

func (p *pauseAt) resume() {
	p.resumed.Do(func() { close(p.release) })
}

func (p *pauseAt) hold(s observe.Stage, atEnd bool) {
	if s.Name != p.stage || atEnd != p.atEnd {
		return
	}
	if !p.armed.CompareAndSwap(true, false) {
		return
	}
	close(p.reached)
	<-p.release
}

func (p *pauseAt) StageStart(ctx context.Context, s observe.Stage) context.Context {
	p.hold(s, false)
	return ctx
}

func (p *pauseAt) StageEnd(_ context.Context, s observe.Stage, _ observe.StageEnd) {
	p.hold(s, true)
}

// await is the first value ch sends, or the test's failure once ctx ends.
func await[T any](t *testing.T, ctx context.Context, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatalf("%s: %v", what, ctx.Err())
		var zero T
		return zero
	}
}

// lockedTargets is the catalog with a provider over o's pool that holds
// the first write at pause, nil for none, d and e of tenant A, d deleted and e
// live, and the filter target of both.
type lockedTargets struct {
	c      *catalog
	o      observed
	paused *quarry.Resource[product]
	d, e   uuid.UUID
	both   quarry.Target
}

func newLockedTargets(t *testing.T, conns int32, pause *pauseAt) lockedTargets {
	t.Helper()
	c := newCatalog(t)
	o := c.observed(t, conns)
	paused := o.products
	if pause != nil {
		paused = newProducts(provider(t, testContext(t), o.pool, quarrypgx.Observer(pause)))
	}
	d, e := c.ids["d"], c.ids["e"]
	require.Less(t, d.String(), e.String(), "d's key orders before e's")
	lt := lockedTargets{c: c, o: o, paused: paused, d: d, e: e}
	lt.both = lt.targets(t, d, e)
	return lt
}

// targets is the filter target of the rows a and b.
func (lt lockedTargets) targets(t *testing.T, a, b uuid.UUID) quarry.Target {
	t.Helper()
	filter, err := lt.paused.Table().ParseFilterMap(map[string]any{"id": map[string]any{"$in": []string{a.String(), b.String()}}})
	require.NoError(t, err)
	target := quarry.ByFilter(filter)
	return target
}

type updated struct {
	res quarry.UpdateResult[product]
	err error
}

// restoredWhile runs write, whose first statement takes locks alone, while another
// transaction holds table in a mode the write's next statement waits for, and
// returns once that transaction has restored d and committed: the restore falls
// between the two statements, which are sent together. Both are prepared on the
// pool's one connection already, since a statement waits for the table as it is
// prepared too.
func (lt lockedTargets) restoredWhile(t *testing.T, ctx context.Context, table string, write func()) {
	t.Helper()
	restoring, err := lt.c.pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = restoring.Rollback(context.WithoutCancel(ctx)) }()
	_, err = restoring.Exec(ctx, `LOCK TABLE `+table+` IN SHARE MODE`)
	require.NoError(t, err)
	go write()
	lt.o.await(t, ctx, lt.c, "wait_event_type = 'Lock'", 1)
	_, err = restoring.Exec(ctx, `UPDATE products SET deleted_at = NULL WHERE id = $1`, lt.d)
	require.NoError(t, err)
	require.NoError(t, restoring.Commit(ctx))
}

// An update of a filter target locks it first (Lock), in key order; a row
// restored once Lock ran is not the update's.
func TestLockedTargets_AnUpdateWritesTheRowsItsLockLocked(t *testing.T) {
	ctx := testContext(t)
	lt := newLockedTargets(t, 1, nil)
	price, err := lt.o.products.Table().ParseMergePatch([]byte(`{"price":1}`))
	require.NoError(t, err)
	_, err = lt.o.products.Update(ctx, price, lt.targets(t, uuid.New(), uuid.New()), lt.c.scopeA)
	require.NoError(t, err, "of no row, which prepares the statements")
	done := make(chan updated, 1)
	lt.restoredWhile(t, ctx, "products", func() {
		res, err := lt.o.products.Update(ctx, price, lt.both, lt.c.scopeA)
		done <- updated{res: res, err: err}
	})
	got := await(t, ctx, done, "the update")
	require.NoError(t, got.err)
	assert.Equal(t, []uuid.UUID{lt.e}, productIDs(got.res.Changed), "the row its Lock locked, not the one restored since")
	restored, err := lt.c.products.Get(ctx, nil, quarry.Key{lt.d}, lt.c.scopeA)
	require.NoError(t, err)
	assert.NotEqual(t, 1.0, restored.Item.Price)
}

// A replace that holds members to the stored row reads it first (Current)
// and judges what it read: a row restored once Current found none is not
// the replace's, which writes nothing.
func TestLockedTargets_AJudgedReplaceWritesNoRowItsJudgeDidNotRead(t *testing.T) {
	ctx := testContext(t)
	pause := newPauseAt(t, observe.StageCurrent, true)
	lt := newLockedTargets(t, 4, pause)
	body := fmt.Sprintf(`{"id":%q,"name":"replaced","category":"toys","price":3,"sizes":["m"]}`, lt.d)
	req, err := lt.paused.Table().ParseReplace([]byte(body))
	require.NoError(t, err)
	plan, err := quarryplan.Replace(ctx, lt.paused, req, quarry.Key{lt.d}, lt.c.scopeA)
	require.NoError(t, err)
	require.True(t, plan.Judges(), "the body holds its id to the stored row")
	first := make(chan error, 1)
	go func() {
		_, err := lt.paused.Replace(ctx, req, quarry.Key{lt.d}, lt.c.scopeA)
		first <- err
	}()
	await(t, ctx, pause.reached, "the replace's current statement")

	_, err = lt.c.products.Restore(ctx, quarry.ByKey(quarry.Key{lt.d}), lt.c.scopeA)
	require.NoError(t, err)
	pause.resume()
	err = await(t, ctx, first, "the held replace")
	require.ErrorIs(t, err, quarry.ErrNotFound, "Current read no live row")
	var name string
	err = lt.c.pool.QueryRow(ctx, `SELECT name FROM products WHERE id = $1`, lt.d).Scan(&name)
	require.NoError(t, err)
	assert.Equal(t, "d", name, "the restored row stands as restored")
}

// A hard delete of a filter target locks it first (Lock), then removes
// its pairs and its rows; a row restored once Lock ran is not the
// delete's.
func TestLockedTargets_AHardDeleteRemovesTheRowsItsLockLocked(t *testing.T) {
	ctx := testContext(t)
	lt := newLockedTargets(t, 1, nil)
	type deleted struct {
		res quarry.DeleteResult[product]
		err error
	}
	_, err := lt.o.products.Delete(ctx, lt.targets(t, uuid.New(), uuid.New()), lt.c.scopeA, quarry.Hard())
	require.NoError(t, err, "of no row, which prepares the statements")
	done := make(chan deleted, 1)
	lt.restoredWhile(t, ctx, "product_labels", func() {
		res, err := lt.o.products.Delete(ctx, lt.both, lt.c.scopeA, quarry.Hard())
		done <- deleted{res: res, err: err}
	})
	got := await(t, ctx, done, "the delete")
	require.NoError(t, got.err)
	assert.Equal(t, []uuid.UUID{lt.e}, productIDs(got.res.Deleted), "the row its Lock locked, not the one restored since")
	_, err = lt.c.products.Get(ctx, nil, quarry.Key{lt.d}, lt.c.scopeA)
	require.NoError(t, err, "the restored row is there")
}

// A row of the delete's that a write pairs once the delete has begun to
// remove its pairs, from the relation's other side without locking the row,
// is deleted with that pair too. The other write holds one of the row's
// pairs, which the delete's removal waits for after taking its snapshot, and
// commits a new one the removal cannot see.
func TestLockedTargets_AHardDeleteRemovesAPairAddedSince(t *testing.T) {
	tests := []struct {
		name string
		// others are the row's pairs besides the one the write holds.
		others []string
		// held is what the write does to the pair it holds.
		held string
		// removed counts the pairs the delete removes.
		removed int64
	}{
		{
			name:    "beside the row's pairs",
			others:  []string{"other"},
			held:    `SELECT 1 FROM product_labels WHERE product_id = $1 AND label_id = 'held' FOR UPDATE`,
			removed: 3,
		},
		{
			name:    "in place of the row's only pair",
			held:    `DELETE FROM product_labels WHERE product_id = $1 AND label_id = 'held'`,
			removed: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := testContext(t)
			c := newCatalog(t)
			o := c.observed(t, 4)
			a := c.ids["a"]
			_, err := c.pool.Exec(ctx, `DELETE FROM product_labels WHERE product_id = $1`, a)
			require.NoError(t, err)
			for _, label := range append([]string{"held"}, tt.others...) {
				_, err = c.pool.Exec(ctx, `INSERT INTO product_labels VALUES ($1, $2, $3)`, a, label, c.tenantA)
				require.NoError(t, err)
			}

			pairing, err := c.pool.Begin(ctx)
			require.NoError(t, err)
			defer func() { _ = pairing.Rollback(context.WithoutCancel(ctx)) }()
			_, err = pairing.Exec(ctx, tt.held, a)
			require.NoError(t, err)
			_, err = pairing.Exec(ctx, `INSERT INTO product_labels VALUES ($1, 'since', $2)`, a, c.tenantA)
			require.NoError(t, err)

			type deleted struct {
				res quarry.DeleteResult[product]
				err error
			}
			done := make(chan deleted, 1)
			go func() {
				res, err := o.products.Delete(ctx, quarry.ByKey(quarry.Key{a}), c.scopeA, quarry.Hard())
				done <- deleted{res: res, err: err}
			}()
			o.await(t, ctx, c, "wait_event_type = 'Lock'", 1)
			require.NoError(t, pairing.Commit(ctx))

			got := await(t, ctx, done, "the delete")
			require.NoError(t, got.err)
			assert.Equal(t, []uuid.UUID{a}, productIDs(got.res.Deleted))
			assert.Empty(t, got.res.Missing)
			assert.Equal(t, tt.removed, got.res.RelationRows)
			var left int
			err = c.pool.QueryRow(ctx, `SELECT count(*) FROM product_labels WHERE product_id = $1`, a).Scan(&left)
			require.NoError(t, err)
			assert.Zero(t, left)
		})
	}
}
