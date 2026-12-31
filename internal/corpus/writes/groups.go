//go:build integration

package writes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/patch"
)

// groupsFixture is cr_items holding rows open rows of t1 (groupID), and
// beside them rows no walk of t1's open rows reaches: other, t2's; hidden,
// whose rank walkScope's policy refuses; and closed, which the filter does
// not match.
type groupsFixture struct {
	items *quarry.Resource[kit.CreatedItem]
	db    *sql.DB
	open  quarry.Target
}

// groupID is the key of the i-th row a walk reaches, in key order.
func groupID(i int) string {
	id := fmt.Sprintf("g%05d", i)
	return id
}

func openGroups(t *testing.T, b kit.SQLBackend, rows int, more ...string) groupsFixture {
	t.Helper()
	p, db := b.Open(t)
	at := kit.DeleteWritten
	table := kit.CreatedItemTable()
	b.Create(t, db, table)
	loaded := [][]any{
		{"g00000-other", "t2", "row", nil, "open", 1, nil, nil, at, at, nil},
		{"g00000-hidden", "t1", "row", nil, "open", 99, nil, nil, at, at, nil},
		{"g00000-closed", "t1", "row", nil, "closed", 1, nil, nil, at, at, nil},
	}
	for i := range rows {
		loaded = append(loaded, []any{groupID(i), "t1", "row", nil, "open", 1, nil, nil, at, at, nil})
	}
	for _, id := range more {
		loaded = append(loaded, []any{id, "t1", "row", nil, "open", 1, nil, nil, at, at, nil})
	}
	b.InsertMany(t, db, table, loaded)
	b.Load(t, db, kit.CreatedTagTable(), [][]any{{"red", "t1", nil}, {"blue", "t1", nil}})
	b.Load(t, db, kit.CreatedItemTagTable(), [][]any{{groupID(0), "red", "t1"}, {"g00000-hidden", "red", "t1"}})
	items := kit.BindCreatedItems[kit.CreatedItem](t, p, nil, quarry.Writable())
	require.NoError(t, p.Check(t.Context()))
	open := quarry.ByFilter(parsedFilter(t, items, map[string]any{"state": "open"}))
	f := groupsFixture{items: items, db: db, open: open}
	return f
}

// walkScope is t1's rows but those of rank 99.
func walkScope() quarry.Scope {
	scope := quarry.Scope{Tenant: "t1", Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
		{Field: "rank", Operator: filter.OpLt, Value: int64(50)},
	}}}
	return scope
}

// inGroupsOf bounds a walk's groups at n rows.
func inGroupsOf(n int) quarry.WriteOption {
	bound := quarry.WithLimits(quarry.Limits{MaxRows: n})
	return bound
}

// states count cr_items' rows by the state a walk leaves them in: deleted,
// or live under their name and rank.
func (f groupsFixture) states(t *testing.T, b kit.SQLBackend) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, row := range b.TableRows(t, f.db, "cr_items", "name", "rank", "deleted_at") {
		state := fmt.Sprintf("%s %v", kit.ColumnText(t, row[0]), row[1])
		if row[2] != nil {
			state = "deleted"
		}
		counts[state]++
	}
	return counts
}

// ranks are the ranks of cr_items' rows by key.
func (f groupsFixture) ranks(t *testing.T, b kit.SQLBackend) map[string]string {
	t.Helper()
	ranks := map[string]string{}
	for _, row := range b.TableRows(t, f.db, "cr_items", "id", "rank") {
		ranks[kit.ColumnText(t, row[0])] = fmt.Sprint(row[1])
	}
	return ranks
}

// updated is the patch the walks apply, which leaves its rows matching.
func (f groupsFixture) updated(t *testing.T, body string) *patch.ParsedPatch {
	t.Helper()
	parsed, err := f.items.Table().ParseMergePatch([]byte(body))
	require.NoError(t, err)
	return parsed
}

// itemIDs are the rows' keys.
func itemIDs(rows []kit.CreatedItem) []string {
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids
}

// groupsWritePastTheBound: a soft delete, a restore and a hard delete of
// 1,201 rows bounded at 500 write them all in three groups, each committed
// as it is reported, with the pairs of the rows a hard delete takes. The rows
// of another tenant, those the policy hides and those the filter leaves out
// are in no group, and the bound without groups refuses the write.
func groupsWritePastTheBound(t *testing.T, engine kit.Engine) {
	const rows = 1201
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openGroups(t, b, rows)
		ctx := t.Context()
		_, err := f.items.Delete(ctx, f.open, walkScope(), inGroupsOf(500))
		require.ErrorIs(t, err, quarry.ErrTooManyRows)

		var sizes []int
		var written int
		for group, err := range f.items.Groups().Delete(ctx, f.open, walkScope(), inGroupsOf(500)) {
			require.NoError(t, err)
			sizes = append(sizes, len(group.Deleted))
			written += len(group.Deleted)
			assert.Equal(t, quarry.Key{groupID(written - 1)}, group.Last)
			assert.Equal(t, written, f.states(t, b)["deleted"], "a group is deleted once it is reported")
		}
		assert.Equal(t, []int{500, 500, 201}, sizes)
		assert.Equal(t, map[string]int{"deleted": rows, "row 1": 2, "row 99": 1}, f.states(t, b), "the other tenant's, the hidden and the closed row")

		sizes = nil
		for group, err := range f.items.Groups().Restore(ctx, f.open, walkScope(), inGroupsOf(500)) {
			require.NoError(t, err)
			assert.Empty(t, group.Unchanged)
			sizes = append(sizes, len(group.Changed))
		}
		assert.Equal(t, []int{500, 500, 201}, sizes)
		assert.Zero(t, f.states(t, b)["deleted"])

		sizes = nil
		var pairs int64
		for group, err := range f.items.Groups().Delete(ctx, f.open, walkScope(), inGroupsOf(500), quarry.Hard()) {
			require.NoError(t, err)
			assert.Empty(t, group.Missing)
			sizes = append(sizes, len(group.Deleted))
			pairs += group.RelationRows
		}
		assert.Equal(t, []int{500, 500, 201}, sizes)
		assert.Equal(t, int64(1), pairs, "the pair of the first row")
		assert.Equal(t, map[string]int{"row 1": 2, "row 99": 1}, f.states(t, b))
	})
}

// groupsVisitEachRowOnce: an update that leaves its rows matching the filter
// writes each once and ends, whether or not the last group is full, and
// through a key longer than a cursor carries. A patch of memberships is
// bounded by the pairs it writes, one group at a time.
func groupsVisitEachRowOnce(t *testing.T, engine kit.Engine) {
	long := "h" + strings.Repeat("k", 5000)
	tests := []struct {
		name  string
		rows  int
		more  []string
		patch string
		opts  []quarry.UpdateOption
		want  []int
	}{
		{name: "a last group short of the bound", rows: 5, patch: `{"name":"walked"}`, opts: []quarry.UpdateOption{inGroupsOf(2)}, want: []int{2, 2, 1}},
		{name: "a last group at the bound", rows: 4, patch: `{"name":"walked"}`, opts: []quarry.UpdateOption{inGroupsOf(2)}, want: []int{2, 2}},
		{name: "groups of one row", rows: 3, patch: `{"name":"walked"}`, opts: []quarry.UpdateOption{inGroupsOf(1)}, want: []int{1, 1, 1}},
		{name: "a key past a cursor's length", rows: 1, more: []string{long, long + "2"}, patch: `{"name":"walked"}`, opts: []quarry.UpdateOption{inGroupsOf(1)}, want: []int{1, 1, 1}},
		{name: "no row", rows: 0, patch: `{"name":"walked"}`},
		{name: "memberships within their bound", rows: 5, patch: `{"name":"walked","tags":["red","blue"]}`, opts: []quarry.UpdateOption{quarry.WithLimits(quarry.Limits{MaxPairs: 5})}, want: []int{2, 2, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
				f := openGroups(t, b, tt.rows, tt.more...)
				opts := append(slices.Clip(tt.opts), quarry.Increment("rank"), quarry.RequireAll())
				var sizes []int
				for group, err := range f.items.Groups().Update(t.Context(), f.updated(t, tt.patch), f.open, walkScope(), opts...) {
					require.NoError(t, err)
					require.LessOrEqual(t, len(sizes), len(tt.want), "the walk ends")
					sizes = append(sizes, len(group.Changed))
				}
				assert.Equal(t, tt.want, sizes)
				want := map[string]int{"row 1": 2, "row 99": 1}
				if len(tt.want) > 0 {
					want["walked 2"] = tt.rows + len(tt.more)
				}
				assert.Equal(t, want, f.states(t, b), "each row counted once")
			})
		})
	}
}

// groupsKeepWhatWasWritten: a failure in the second group leaves the first
// written and the rest as they were, and is the walk's last value; a walk
// started after the last key reported writes the rest, each row once. A
// caller that leaves the range stops the walk before the next group.
func groupsKeepWhatWasWritten(t *testing.T, engine kit.Engine) {
	errRefused := errors.New("refused")
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openGroups(t, b, 5)
		ctx := t.Context()
		renamed := f.updated(t, `{"name":"walked"}`)
		judged := &kit.Judgments[kit.CreatedItem]{Err: errRefused, Refuses: func(row quarry.JudgedRow[kit.CreatedItem]) bool {
			refused := row.Stored.ID == groupID(3)
			return refused
		}}
		var last quarry.Key
		var failures []error
		for group, err := range f.items.Groups().Update(ctx, renamed, f.open, walkScope(), inGroupsOf(2), quarry.Increment("rank"), quarry.Judge(judged.Judge)) {
			if err != nil {
				failures = append(failures, err)
				assert.Nil(t, group.Last)
				continue
			}
			last = group.Last
		}
		require.Len(t, failures, 1)
		require.ErrorIs(t, failures[0], errRefused)
		assert.Equal(t, quarry.Key{groupID(1)}, last)
		assert.Equal(t, map[string]int{"walked 2": 2, "row 1": 5, "row 99": 1}, f.states(t, b))

		var rest [][]string
		for group, err := range f.items.Groups().After(last).Update(ctx, renamed, f.open, walkScope(), inGroupsOf(2), quarry.Increment("rank")) {
			require.NoError(t, err)
			rest = append(rest, itemIDs(group.Changed))
		}
		assert.Equal(t, [][]string{{groupID(2), groupID(3)}, {groupID(4)}}, rest)
		assert.Equal(t, map[string]int{"walked 2": 5, "row 1": 2, "row 99": 1}, f.states(t, b))

		for _, err := range f.items.Groups().Delete(ctx, f.open, walkScope(), inGroupsOf(2)) {
			require.NoError(t, err)
			break
		}
		assert.Equal(t, 2, f.states(t, b)["deleted"], "the group before the range was left")
	})
}

// onPage runs then once the page of keys a walk's group reads has been read.
type onPage struct{ then func() }

func (*onPage) StageStart(ctx context.Context, _ observe.Stage) context.Context { return ctx }

func (o *onPage) StageEnd(_ context.Context, s observe.Stage, _ observe.StageEnd) {
	if o.then != nil && s.Operation == quarry.OperationList && s.Name == observe.StagePage {
		o.then()
	}
}

// groupsHoldTheirRowsToTheFilter: a row that stops matching the filter
// between the read of its group's keys and the group's write is not written,
// and a group none of whose rows are left is reported with none, the walk
// going on after it.
func groupsHoldTheirRowsToTheFilter(t *testing.T, engine kit.Engine) {
	hook := &onPage{}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		hook.then = nil
		f := openGroups(t, b, 6)
		ctx := t.Context()
		renamed := f.updated(t, `{"name":"walked"}`)
		pages := 0
		closing := [][]string{{groupID(0)}, {groupID(2), groupID(3)}, nil}
		hook.then = func() {
			for _, id := range closing[pages] {
				_, err := f.db.ExecContext(ctx, "UPDATE cr_items SET state = 'closed' WHERE id = '"+id+"'") //nolint:gosec // the fixture's own keys
				assert.NoError(t, err)
			}
			pages++
		}
		var groups [][]string
		for group, err := range f.items.Groups().Update(ctx, renamed, f.open, walkScope(), inGroupsOf(2), quarry.Increment("rank"), quarry.RequireAll()) {
			require.NoError(t, err)
			groups = append(groups, itemIDs(group.Changed))
		}
		hook.then = nil
		assert.Equal(t, [][]string{{groupID(1)}, {}, {groupID(4), groupID(5)}}, groups)
		ranks := f.ranks(t, b)
		assert.Equal(t, []string{"1", "2", "1", "1", "2", "2"}, []string{ranks[groupID(0)], ranks[groupID(1)], ranks[groupID(2)], ranks[groupID(3)], ranks[groupID(4)], ranks[groupID(5)]})
	}, kit.Observing(hook))
}

// groupsRefuseWhatOneWriteDoes: a walk refuses a target of keys, no target,
// an expected value, a scope a write refuses and a start that is no key of
// the resource, once, before it reads or writes anything.
func groupsRefuseWhatOneWriteDoes(t *testing.T, engine kit.Engine) {
	recorder := &kit.StageRecorder{}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openGroups(t, b, 3)
		ctx := t.Context()
		governed := walkScope()
		governed.Governance = &filter.PolicyConstraints{}
		recorder.Take(t)
		tests := []struct {
			name    string
			groups  *quarry.Groups[kit.CreatedItem]
			target  quarry.Target
			scope   quarry.Scope
			opts    []quarry.DeleteOption
			is      error
			message string
		}{
			{name: "keys", groups: f.items.Groups(), target: quarry.ByID(groupID(0)), scope: walkScope(), message: "the target names keys"},
			{name: "no target", groups: f.items.Groups(), scope: walkScope(), is: quarry.ErrNoTarget},
			{name: "an expected value", groups: f.items.Groups(), target: f.open, scope: walkScope(), opts: []quarry.DeleteOption{quarry.Expect("name", "row")}, message: "an expected value is one row's"},
			{name: "governance", groups: f.items.Groups(), target: f.open, scope: governed, is: quarry.ErrWriteScope},
			{name: "a start of two columns", groups: f.items.Groups().After(quarry.Key{"a", "b"}), target: f.open, scope: walkScope(), is: quarry.ErrKeyInvalid},
		}
		for _, tt := range tests {
			var refusals []error
			for _, err := range tt.groups.Delete(ctx, tt.target, tt.scope, tt.opts...) {
				refusals = append(refusals, err)
			}
			require.Len(t, refusals, 1, tt.name)
			if tt.is != nil {
				require.ErrorIs(t, refusals[0], tt.is, tt.name)
			}
			require.ErrorContains(t, refusals[0], tt.message, tt.name)
			assert.Empty(t, recorder.Take(t), tt.name)
		}
		assert.Zero(t, f.states(t, b)["deleted"])
	}, kit.Observing(recorder))
}

// groupedLine is a row of a composite key.
type groupedLine struct {
	Order int64  `json:"order" db:"order_id" quarry:"filter"`
	Line  int64  `json:"line"  db:"line"     quarry:"filter"`
	Note  string `json:"note"  db:"note"     quarry:"filter,patch"`
}

// groupsOfACompositeKey: groups follow a key of several columns in the key's
// order, across the values of its first column, and start after a whole key,
// one no row has included. In a transaction every group is kept or lost with
// it.
func groupsOfACompositeKey(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		table := kit.SQLTable{Name: "gr_lines", Key: []string{"order_id", "line"}, Columns: []kit.SQLColumn{
			kit.Column[int64]("order_id").Required(), kit.Column[int64]("line").Required(), kit.Column[string]("note").Required(),
		}}
		b.Load(t, db, table, [][]any{{1, 1, "open"}, {1, 2, "open"}, {2, 1, "open"}, {2, 10, "open"}, {10, 1, "open"}})
		lines := quarry.MustNew[groupedLine](p, "gr_lines", quarry.PrimaryKey("order_id", "line"))
		ctx := t.Context()
		open := quarry.ByFilter(parsedFilter(t, lines, map[string]any{"note": "open"}))
		same, err := lines.Table().ParseMergePatch([]byte(`{"note":"open"}`))
		require.NoError(t, err)
		walk := func(groups *quarry.Groups[groupedLine]) []quarry.Key {
			var lasts []quarry.Key
			for group, err := range groups.Update(ctx, same, open, quarry.Scope{}, inGroupsOf(2)) {
				require.NoError(t, err)
				lasts = append(lasts, group.Last)
			}
			return lasts
		}
		assert.Equal(t, []quarry.Key{{int64(1), int64(2)}, {int64(2), int64(10)}, {int64(10), int64(1)}}, walk(lines.Groups()))
		assert.Equal(t, []quarry.Key{{int64(2), int64(10)}, {int64(10), int64(1)}}, walk(lines.Groups().After(quarry.Key{int64(1), int64(7)})))

		errUndone := errors.New("undone")
		err = p.Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
			in, err := lines.In(tx)
			if err != nil {
				return err
			}
			for _, err := range in.Groups().Delete(ctx, open, quarry.Scope{}, inGroupsOf(2)) {
				if err != nil {
					return err
				}
			}
			return errUndone
		})
		require.ErrorIs(t, err, errUndone)
		assert.Len(t, b.TableRows(t, db, "gr_lines", "line"), 5)
	})
}
