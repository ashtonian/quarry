//go:build integration

package updates

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// lease is a row of ex_leases: a version quarry counts, and beside it the
// state an application compares itself, an owner and an instant.
type lease struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	Name      string     `json:"name"       db:"name"       quarry:"filter,patch"`
	Owner     *string    `json:"owner"      db:"owner"      quarry:"patch"`
	Version   int64      `json:"version"    db:"version"`
	RenewedAt time.Time  `json:"renewed_at" db:"renewed_at"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

// taggedLease is a lease with memberships, which a hard delete removes and a
// patch may move alone.
type taggedLease struct {
	lease
	Tags []string `json:"tags" db:"-" quarry:"filter,patch" relation:"ex_lease_tags,lease_id,tag_id,id,tenant_id" indexed:"true"`
}

// leaseRenewed is when every lease of the fixture was renewed.
var leaseRenewed = time.Date(2026, 3, 4, 5, 6, 7, 891000, time.UTC) //nolint:gochecknoglobals // a constant instant; time.Time has no constant form

// leaseFixture is ex_leases and its resources: Plain, whose hard delete is one
// statement, and Tagged, whose rows hold pairs.
type leaseFixture struct {
	provider *quarry.Provider
	db       *sql.DB
	Plain    *quarry.Resource[lease]
	Tagged   *quarry.Resource[taggedLease]
}

// openLeases seeds a fresh database of b with a lease of t1 for each id of
// ids, owned by ann at version 3, soft-deleted for an id of deleted, and with
// o1, t2's.
func openLeases(t *testing.T, b kit.SQLBackend, ids, deleted []string) leaseFixture {
	t.Helper()
	p, db := b.Open(t)
	table := kit.SQLTable{Name: "ex_leases", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[string]("tenant_id").Required(), kit.Column[string]("name").Required(), kit.Column[string]("owner"),
		kit.Column[int64]("version").Required(), kit.Column[time.Time]("renewed_at").Required(), kit.Column[time.Time]("deleted_at"),
	}}
	rows := [][]any{{"o1", "t2", "lease", "ann", 3, leaseRenewed, nil}}
	tags := [][]any{}
	for _, id := range ids {
		rows = append(rows, []any{id, "t1", "lease", "ann", 3, leaseRenewed, nil})
		tags = append(tags, []any{id, "red", "t1"})
	}
	for _, id := range deleted {
		rows = append(rows, []any{id, "t1", "lease", "ann", 3, leaseRenewed, leaseRenewed})
	}
	b.Load(t, db, table, rows)
	b.Load(t, db, kit.SQLTable{Name: "ex_lease_tags", Key: []string{"lease_id", "tag_id", "tenant_id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("lease_id").Required(), kit.Column[string]("tag_id").Required(), kit.Column[string]("tenant_id").Required(),
	}}, tags)
	declared := []quarry.Option{quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"), quarry.VersionColumn("version")}
	plain, err := quarry.New[lease](p, "ex_leases", declared...)
	require.NoError(t, err)
	tagged, err := quarry.New[taggedLease](p, "ex_leases", declared...)
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	f := leaseFixture{provider: p, db: db, Plain: plain, Tagged: tagged}
	return f
}

// states are ex_leases' rows as b reads them, by id, a row's columns that a
// write moves.
func (f leaseFixture) states(t *testing.T, b kit.SQLBackend) map[string]string {
	t.Helper()
	states := map[string]string{}
	for _, row := range b.TableRows(t, f.db, "ex_leases", "id", "name", "version", "deleted_at") {
		state := kit.ColumnText(t, row[1]) + " v" + kit.ColumnText(t, row[2])
		if row[3] != nil {
			state += " deleted"
		}
		states[kit.ColumnText(t, row[0])] = state
	}
	return states
}

// expectingWrite is a write of the row of one key that takes expectations.
type expectingWrite struct {
	name string
	// deleted has the write's row stored soft-deleted.
	deleted bool
	// left is the state the write leaves the row in, empty for one it removes.
	left string
	// run writes the row of id under s when it holds expect, and reports how
	// many rows it wrote.
	run func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error)
}

// leaseWriter are the fixture's resources as a write reaches them: as they
// are, or in a transaction (Resource.In).
type leaseWriter struct {
	plain  *quarry.Resource[lease]
	tagged *quarry.Resource[taggedLease]
}

func (f leaseFixture) writer() leaseWriter {
	w := leaseWriter{plain: f.Plain, tagged: f.Tagged}
	return w
}

func (f leaseFixture) writerIn(tx *quarry.Tx) (leaseWriter, error) {
	plain, err := f.Plain.In(tx)
	if err != nil {
		return leaseWriter{}, err
	}
	tagged, err := f.Tagged.In(tx)
	if err != nil {
		return leaseWriter{}, err
	}
	w := leaseWriter{plain: plain, tagged: tagged}
	return w, nil
}

func updateOptions(expect []quarry.Expectation, more ...quarry.UpdateOption) []quarry.UpdateOption {
	opts := make([]quarry.UpdateOption, 0, len(expect)+len(more))
	for _, e := range expect {
		opts = append(opts, e)
	}
	opts = append(opts, more...)
	return opts
}

func deleteOptions(expect []quarry.Expectation, more ...quarry.DeleteOption) []quarry.DeleteOption {
	opts := make([]quarry.DeleteOption, 0, len(expect)+len(more))
	for _, e := range expect {
		opts = append(opts, e)
	}
	opts = append(opts, more...)
	return opts
}

// expectingWrites are the writes of one key, each path a write takes to its
// row: the write's own statement, a locking read before it, and a delete's
// lock before its pairs go.
func expectingWrites() []expectingWrite {
	renamed := []byte(`{"name":"renamed"}`)
	update := func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, opts []quarry.UpdateOption) (int, error) {
		parsed, err := in.plain.Table().ParseMergePatch(renamed)
		if err != nil {
			return 0, err
		}
		res, err := in.plain.Update(ctx, parsed, quarry.ByID(id), s, opts...)
		changed := len(res.Changed)
		return changed, err
	}
	writes := []expectingWrite{
		{name: "update", left: "renamed v4", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			n, err := update(ctx, in, id, s, updateOptions(expect))
			return n, err
		}},
		{name: "update skipping unchanged", left: "renamed v4", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			n, err := update(ctx, in, id, s, updateOptions(expect, quarry.SkipUnchanged()))
			return n, err
		}},
		{name: "judged update", left: "renamed v4", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			judge := quarry.Judge(func(_ context.Context, rows []quarry.JudgedRow[lease]) error {
				if len(rows) != 1 {
					err := errors.New("judged another count of rows than one")
					return err
				}
				return nil
			})
			n, err := update(ctx, in, id, s, updateOptions(expect, judge))
			return n, err
		}},
		{name: "membership change", left: "lease v4", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			parsed, err := in.tagged.Table().ParseMergePatch([]byte(`{"tags":["blue"]}`))
			if err != nil {
				return 0, err
			}
			res, err := in.tagged.Update(ctx, parsed, quarry.ByID(id), s, updateOptions(expect)...)
			changed := len(res.Changed)
			return changed, err
		}},
		{name: "replace", left: "renamed v4", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			req, err := in.plain.Table().ParseReplace([]byte(`{"name":"renamed","owner":"bob"}`))
			if err != nil {
				return 0, err
			}
			res, err := in.plain.Replace(ctx, req, quarry.Key{id}, s, updateOptions(expect)...)
			changed := len(res.Changed)
			return changed, err
		}},
		{name: "restore", deleted: true, left: "lease v4", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			res, err := in.plain.Restore(ctx, quarry.ByID(id), s, updateOptions(expect)...)
			changed := len(res.Changed)
			return changed, err
		}},
		{name: "soft delete", left: "lease v4 deleted", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			res, err := in.plain.Delete(ctx, quarry.ByID(id), s, deleteOptions(expect)...)
			deleted := len(res.Deleted)
			return deleted, err
		}},
		{name: "soft delete requiring its key", left: "lease v4 deleted", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			res, err := in.plain.Delete(ctx, quarry.ByID(id), s, deleteOptions(expect, quarry.RequireAll())...)
			deleted := len(res.Deleted)
			return deleted, err
		}},
		{name: "hard delete", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			res, err := in.plain.Delete(ctx, quarry.ByID(id), s, deleteOptions(expect, quarry.Hard())...)
			deleted := len(res.Deleted)
			return deleted, err
		}},
		{name: "hard delete of a row with pairs", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			res, err := in.tagged.Delete(ctx, quarry.ByID(id), s, deleteOptions(expect, quarry.Hard())...)
			deleted := len(res.Deleted)
			return deleted, err
		}},
		{name: "batch", left: "renamed v4", run: func(ctx context.Context, in leaseWriter, id string, s quarry.Scope, expect ...quarry.Expectation) (int, error) {
			parsed, err := in.plain.Table().ParseMergePatch(renamed)
			if err != nil {
				return 0, err
			}
			res, err := in.plain.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{id}, Patch: parsed, Expect: expect}}, s)
			changed := len(res.Changed)
			return changed, err
		}},
	}
	return writes
}

// expectHoldsEachWriteToItsRow: every write of one key writes a row that holds
// what it expects, by the version and by other columns, one at a time and
// together; refuses one that holds anything else with E2094 and writes
// nothing; and reports a key its scope reaches no row of, absent, another
// tenant's or hidden by the policy, as it does without an expectation. So it
// does in a transaction of the application's own.
func expectHoldsEachWriteToItsRow(t *testing.T, engine kit.Engine) {
	writes := expectingWrites()
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		var ids, deleted []string
		for _, w := range writes {
			if w.deleted {
				deleted = append(deleted, w.name, "tx "+w.name)
				continue
			}
			ids = append(ids, w.name, "tx "+w.name)
		}
		f := openLeases(t, b, ids, deleted)
		for _, w := range writes {
			t.Run(w.name, func(t *testing.T) {
				before := f.states(t, b)
				holdToItsRow(t.Context(), t, f.writer(), w, w.name)
				stale := f.states(t, b)
				assert.Equal(t, before, stale, "a refused write writes nothing")
				n, err := w.run(t.Context(), f.writer(), w.name, quarry.Scope{Tenant: "t1"}, quarry.ExpectVersion(3), quarry.Expect("owner", "ann"))
				require.NoError(t, err)
				assert.Equal(t, 1, n, "the row holds what is expected")
				assert.Equal(t, w.left, f.states(t, b)[w.name])

				id := "tx " + w.name
				err = f.provider.Transact(t.Context(), func(ctx context.Context, tx *quarry.Tx) error {
					in, inErr := f.writerIn(tx)
					require.NoError(t, inErr)
					holdToItsRow(ctx, t, in, w, id)
					wrote, writeErr := w.run(ctx, in, id, quarry.Scope{Tenant: "t1"}, quarry.Expect("renewed_at", leaseRenewed))
					assert.Equal(t, 1, wrote, "the transaction outlives the writes refused in it")
					return writeErr
				})
				require.NoError(t, err)
				assert.Equal(t, w.left, f.states(t, b)[id])
			})
		}
	})
}

// holdToItsRow runs w, a write of the row of id, for each expectation the row
// does not meet and each key its scope does not reach.
func holdToItsRow(ctx context.Context, t *testing.T, in leaseWriter, w expectingWrite, id string) {
	t.Helper()
	t1 := quarry.Scope{Tenant: "t1"}
	var none *string
	for _, unmet := range []struct {
		name   string
		expect []quarry.Expectation
	}{
		{"another version", []quarry.Expectation{quarry.ExpectVersion(2)}},
		{"another value", []quarry.Expectation{quarry.Expect("owner", "bob")}},
		{"another instant", []quarry.Expectation{quarry.Expect("renewed_at", leaseRenewed.Add(time.Microsecond))}},
		{"no value", []quarry.Expectation{quarry.Expect("owner", none)}},
		{"one of two", []quarry.Expectation{quarry.ExpectVersion(3), quarry.Expect("owner", "bob")}},
		{"two versions", []quarry.Expectation{quarry.ExpectVersion(3), quarry.Expect("version", 2)}},
	} {
		n, err := w.run(ctx, in, id, t1, unmet.expect...)
		require.ErrorIs(t, err, quarryerr.CodePreconditionFailed, unmet.name)
		assert.Zero(t, n, unmet.name)
	}
	admitted := quarry.Scope{Tenant: "t1", Policy: ownedBy("ann")}
	_, err := w.run(ctx, in, id, admitted, quarry.ExpectVersion(2))
	require.ErrorIs(t, err, quarryerr.CodePreconditionFailed, "a row the policy admits at another version")

	for _, unreached := range []struct {
		name  string
		id    string
		scope quarry.Scope
	}{
		{"no row", "absent", t1},
		{"another tenant's", "o1", t1},
		{"hidden by the policy", id, quarry.Scope{Tenant: "t1", Policy: ownedBy("bob")}},
	} {
		plain, plainErr := w.run(ctx, in, unreached.id, unreached.scope)
		for _, version := range []int64{2, 3} {
			n, expectErr := w.run(ctx, in, unreached.id, unreached.scope, quarry.ExpectVersion(version))
			assert.Equal(t, plain, n, unreached.name)
			require.NotErrorIs(t, expectErr, quarryerr.CodePreconditionFailed, unreached.name)
			if plainErr == nil {
				require.NoError(t, expectErr, unreached.name)
				continue
			}
			require.EqualError(t, expectErr, plainErr.Error(), unreached.name)
		}
	}
}

// ownedBy is the policy that admits the leases of owner.
func ownedBy(owner string) *filter.PolicyConstraints {
	policy := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{{Field: "owner", Operator: filter.OpEq, Value: owner}}}
	return policy
}

// expectNullHoldsAColumnWithoutAValue: a nil expectation holds for a row whose
// column is NULL, which no value equals, and fails for one that holds a value.
func expectNullHoldsAColumnWithoutAValue(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openLeases(t, b, []string{"a"}, nil)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		release, err := f.Plain.Table().ParseMergePatch([]byte(`{"owner":null}`))
		require.NoError(t, err)
		claim, err := f.Plain.Table().ParseMergePatch([]byte(`{"owner":"bob"}`))
		require.NoError(t, err)

		_, err = f.Plain.Update(ctx, claim, quarry.ByID("a"), t1, quarry.Expect("owner", nil))
		require.ErrorIs(t, err, quarryerr.CodePreconditionFailed, "ann holds it")
		_, err = f.Plain.Update(ctx, release, quarry.ByID("a"), t1, quarry.Expect("owner", "ann"))
		require.NoError(t, err)
		res, err := f.Plain.Update(ctx, claim, quarry.ByID("a"), t1, quarry.Expect("owner", nil))
		require.NoError(t, err)
		require.Len(t, res.Changed, 1)
		assert.Equal(t, new("bob"), res.Changed[0].Owner)
		_, err = f.Plain.Update(ctx, claim, quarry.ByID("a"), t1, quarry.Expect("owner", nil))
		assert.ErrorIs(t, err, quarryerr.CodePreconditionFailed, "bob holds it")
	})
}

// expectBatchNamesItsStaleRows: a batch writes its rows when each holds what
// its own RowUpdate expects; rows that hold something else fail it with E2094,
// whose details name them by their position in the call, whatever order their
// keys sort in; a key of no row beside them is ErrUpdateBatchTargets. Neither
// writes anything, and so where the batch takes several statements.
func expectBatchNamesItsStaleRows(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openLeases(t, b, []string{"a", "b", "c", "d"}, nil)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		renamed, err := f.Plain.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
		require.NoError(t, err)
		row := func(id string, expect ...quarry.Expectation) quarry.RowUpdate {
			update := quarry.RowUpdate{Key: quarry.Key{id}, Patch: renamed, Expect: expect}
			return update
		}
		held, stale := quarry.ExpectVersion(3), quarry.ExpectVersion(2)
		before := f.states(t, b)
		for _, limit := range []struct {
			name string
			opts []quarry.UpdateOption
		}{
			{"one statement", nil},
			{"several statements", []quarry.UpdateOption{quarry.WithLimits(quarry.Limits{MaxParameters: 14})}},
		} {
			t.Run(limit.name, func(t *testing.T) {
				_, err := f.Plain.UpdateBatch(t.Context(), []quarry.RowUpdate{row("d", stale), row("b", held), row("a", quarry.Expect("owner", "bob")), row("c")}, t1, limit.opts...)
				require.ErrorIs(t, err, quarryerr.CodePreconditionFailed)
				refused, ok := errors.AsType[*quarryerr.Error](err)
				require.True(t, ok)
				assert.Equal(t, []int{0, 2}, refused.Details[quarryerr.DetailRows], "the rows that hold something else")

				for _, missing := range []quarry.RowUpdate{row("absent", held), row("absent"), row("o1", stale)} {
					_, err = f.Plain.UpdateBatch(t.Context(), []quarry.RowUpdate{row("d", stale), missing, row("a", held)}, t1, limit.opts...)
					require.ErrorIs(t, err, quarry.ErrUpdateBatchTargets, "%v", missing.Key)
					require.NotErrorIs(t, err, quarryerr.CodePreconditionFailed, "%v", missing.Key)
				}
				assert.Equal(t, before, f.states(t, b), "a refused batch writes nothing")
			})
		}

		res, err := f.Plain.UpdateBatch(ctx, []quarry.RowUpdate{row("d", held), row("b", held, quarry.Expect("owner", "ann")), row("a")}, t1)
		require.NoError(t, err)
		assert.Len(t, res.Changed, 3)
		assert.Equal(t, map[string]string{"a": "renamed v4", "b": "renamed v4", "c": "lease v3", "d": "renamed v4", "o1": "lease v3"}, f.states(t, b))
	})
}

// expectSendsNoStatementMore: a write whose row holds what it expects runs the
// stages it runs without the expectation. One that finds another value reads
// the row again, once: in its transaction, rolled back after, or on PostgreSQL
// and CockroachDB once the COMMIT sent with its statement has ended the
// transaction, which wrote nothing.
func expectSendsNoStatementMore(t *testing.T, engine kit.Engine) {
	recorder := &kit.StageRecorder{}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		writes := expectingWrites()
		var ids, deleted []string
		for _, w := range writes {
			if w.deleted {
				deleted = append(deleted, w.name, "expected "+w.name)
				continue
			}
			ids = append(ids, w.name, "expected "+w.name)
		}
		f := openLeases(t, b, ids, deleted)
		t1 := quarry.Scope{Tenant: "t1"}
		for _, w := range writes {
			t.Run(w.name, func(t *testing.T) {
				ctx := t.Context()
				_, err := w.run(ctx, f.writer(), "expected "+w.name, t1, quarry.ExpectVersion(2))
				require.ErrorIs(t, err, quarryerr.CodePreconditionFailed)
				recorder.Take(t)

				_, err = w.run(ctx, f.writer(), w.name, t1)
				require.NoError(t, err)
				plain := kit.StageNames(recorder.Take(t))
				_, err = w.run(ctx, f.writer(), "expected "+w.name, t1, quarry.ExpectVersion(3))
				require.NoError(t, err)
				assert.Equal(t, plain, kit.StageNames(recorder.Take(t)))
			})
		}

		_, err := writes[0].run(t.Context(), f.writer(), writes[0].name, t1, quarry.ExpectVersion(9))
		require.ErrorIs(t, err, quarryerr.CodePreconditionFailed)
		stages := recorder.Take(t)
		var names []observe.StageName
		for _, stage := range stages {
			if stage.Name != observe.StageAcquire {
				names = append(names, stage.Name)
			}
		}
		want := []observe.StageName{observe.StageBegin, observe.StageOwner, observe.StageStale, observe.StageRollback}
		if b.PostgresFamily() {
			want = []observe.StageName{observe.StageBegin, observe.StageOwner, observe.StageCommit, observe.StageStale}
		}
		assert.Equal(t, want, names)
	}, kit.Observing(recorder))
}

// expectIsRefusedWhereItCannotHold: an expectation of a filter's target, of
// several keys, of a batch's call, of a version the resource does not keep, of
// a column it does not read, or of a value the column's type does not hold is
// an error before any statement, from a write and from its build.
func expectIsRefusedWhereItCannotHold(t *testing.T, engine kit.Engine) {
	recorder := &kit.StageRecorder{}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openLeases(t, b, []string{"a", "b"}, nil)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		unversioned, err := quarry.New[lease](f.provider, "ex_leases", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"), quarry.ReadColumns("id", "tenant_id", "name", "version", "deleted_at"))
		require.NoError(t, err)
		_, err = unversioned.Get(ctx, nil, quarry.Key{"a"}, t1)
		require.NoError(t, err)
		named, err := f.Plain.Table().ParseFilter(`{"name":{"$eq":"lease"}}`)
		require.NoError(t, err)
		recorder.Take(t)

		one := quarry.ByID("a")
		for _, tt := range []struct {
			name   string
			res    *quarry.Resource[lease]
			target quarry.Target
			expect []quarry.Expectation
			want   string
		}{
			{"a filter's target", f.Plain, quarry.ByFilter(named), []quarry.Expectation{quarry.ExpectVersion(3)}, "a filter's target may hold several"},
			{"several keys", f.Plain, quarry.ByIDs("a", "b"), []quarry.Expectation{quarry.ExpectVersion(3)}, "the target names 2 keys"},
			{"no version column", unversioned, one, []quarry.Expectation{quarry.ExpectVersion(3)}, "declares no version column"},
			{"a column not read", unversioned, one, []quarry.Expectation{quarry.Expect("owner", "ann")}, `"owner" is not a column the resource reads`},
			{"no column", f.Plain, one, []quarry.Expectation{{}}, `"" is not a column the resource reads`},
			{"another type's value", f.Plain, one, []quarry.Expectation{quarry.Expect("version", "three")}, "version"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				renamed, err := tt.res.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
				require.NoError(t, err)
				updates, deletes := updateOptions(tt.expect), deleteOptions(tt.expect)
				_, updateErr := tt.res.Update(ctx, renamed, tt.target, t1, updates...)
				_, restoreErr := tt.res.Restore(ctx, tt.target, t1, updates...)
				_, softErr := tt.res.Delete(ctx, tt.target, t1, deletes...)
				_, hardErr := tt.res.Delete(ctx, tt.target, t1, append(deletes, quarry.Hard())...)
				_, updatePlanErr := quarryplan.Update(tt.res.Table(), renamed, tt.target, t1, updates...)
				_, deletePlanErr := quarryplan.Delete(tt.res.Table(), tt.target, t1, deletes...)
				for verb, refused := range map[string]error{"update": updateErr, "restore": restoreErr, "soft delete": softErr, "hard delete": hardErr, "update's build": updatePlanErr, "delete's build": deletePlanErr} {
					require.ErrorContains(t, refused, tt.want, verb)
					assert.NotErrorIs(t, refused, quarryerr.CodePreconditionFailed, verb)
				}
			})
		}

		renamed, err := f.Plain.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
		require.NoError(t, err)
		rows := []quarry.RowUpdate{{Key: quarry.Key{"a"}, Patch: renamed}}
		_, err = f.Plain.UpdateBatch(ctx, rows, t1, quarry.ExpectVersion(3))
		require.ErrorContains(t, err, "RowUpdate.Expect")
		rows[0].Expect = []quarry.Expectation{quarry.Expect("missing", 1)}
		_, err = f.Plain.UpdateBatch(ctx, rows, t1)
		require.ErrorContains(t, err, "update batch row 0")
		assert.Empty(t, recorder.Take(t), "refused before any statement")
	}, kit.Observing(recorder))
}

// expectPlansCompareTheColumn: a build's statements compare what the write
// expects: run in one transaction, Owner writes the row that holds it and
// returns none for another, whose key Stale then reads, as it does of no key
// the scope does not reach.
func expectPlansCompareTheColumn(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openLeases(t, b, []string{"a"}, nil)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		table := f.Plain.Table()
		renamed, err := table.ParseMergePatch([]byte(`{"name":"renamed"}`))
		require.NoError(t, err)
		replaced, err := table.ParseReplace([]byte(`{"name":"renamed","owner":"ann"}`))
		require.NoError(t, err)

		plain, err := quarryplan.Update(table, renamed, quarry.ByID("a"), t1)
		require.NoError(t, err)
		assert.Nil(t, plain.Stale, "nothing is expected")
		require.NoError(t, plain.StaleError())

		returns := func(stmt *quarryplan.Statement) int {
			t.Helper()
			rows, queryErr := quarryplan.QueryStatement(ctx, f.Plain, *stmt)
			require.NoError(t, queryErr)
			count := len(rows)
			return count
		}
		plans := map[string]func(key string, version int64) *quarryplan.UpdatePlan{
			"update": func(key string, version int64) *quarryplan.UpdatePlan {
				plan, buildErr := quarryplan.Update(table, renamed, quarry.ByID(key), t1, quarry.ExpectVersion(version))
				require.NoError(t, buildErr)
				return plan
			},
			"replace": func(key string, version int64) *quarryplan.UpdatePlan {
				plan, buildErr := quarryplan.Replace(ctx, f.Plain, replaced, quarry.Key{key}, t1, quarry.ExpectVersion(version))
				require.NoError(t, buildErr)
				return plan.UpdatePlan
			},
		}
		version := int64(3)
		for _, name := range []string{"update", "replace"} {
			build := plans[name]
			stale := build("a", version-1)
			owner, ownerErr := stale.Owner(nil)
			require.NoError(t, ownerErr)
			assert.Contains(t, owner.SQL, "version", name)
			assert.Zero(t, returns(owner), "%s: the row holds another version", name)
			require.NotNil(t, stale.Stale, name)
			assert.Len(t, dbtest.QueryRows[[]any](t, f.db, stale.Stale.SQL, stale.Stale.Args...), 1, "%s: the row is there", name)
			require.ErrorIs(t, stale.StaleError(), quarryerr.CodePreconditionFailed, name)
			absent := build("absent", version)
			assert.Empty(t, dbtest.QueryRows[[]any](t, f.db, absent.Stale.SQL, absent.Stale.Args...), "%s: no row to be stale", name)

			held, ownerErr := build("a", version).Owner(nil)
			require.NoError(t, ownerErr)
			assert.Equal(t, 1, returns(held), "%s: the row holds the version", name)
			version++
		}

		hard, err := quarryplan.Delete(table, quarry.ByID("a"), t1, quarry.Hard(), quarry.ExpectVersion(version-1))
		require.NoError(t, err)
		require.NotNil(t, hard.Stale)
		require.ErrorIs(t, hard.StaleError(), quarryerr.CodePreconditionFailed)
		soft, err := quarryplan.Delete(table, quarry.ByID("a"), t1, quarry.ExpectVersion(version-1))
		require.NoError(t, err)
		require.NotNil(t, soft.Soft.Stale)
		require.ErrorIs(t, soft.StaleError(), quarryerr.CodePreconditionFailed)
	})
}

// expectLetsOneWriterThrough: writers that all read one version of a row and
// write it at once, each expecting that version, are held to it by the write's
// own statement: one writes, and every other is E2094.
func expectLetsOneWriterThrough(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openLeases(t, b, []string{"a"}, nil)
		ctx := t.Context()
		const writers = 8
		renames := make([]*patch.ParsedPatch, writers)
		for i := range renames {
			parsed, err := f.Plain.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
			require.NoError(t, err)
			renames[i] = parsed
		}
		start := make(chan struct{})
		errs := make([]error, writers)
		var wg sync.WaitGroup
		for i := range writers {
			wg.Go(func() {
				<-start
				_, errs[i] = f.Plain.Update(ctx, renames[i], quarry.ByID("a"), quarry.Scope{Tenant: "t1"}, quarry.ExpectVersion(3))
			})
		}
		close(start)
		wg.Wait()
		wrote := 0
		for i, err := range errs {
			if err == nil {
				wrote++
				continue
			}
			require.ErrorIs(t, err, quarryerr.CodePreconditionFailed, "writer %d", i)
		}
		assert.Equal(t, 1, wrote)
		assert.Equal(t, "renamed v4", f.states(t, b)["a"], "the row holds one write")
	})
}
