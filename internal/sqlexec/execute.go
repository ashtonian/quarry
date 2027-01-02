package sqlexec

import (
	"context"
	"fmt"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlplan"
	"github.com/ashtonian/quarry/internal/violation"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/patch/patchsql"
	"github.com/ashtonian/quarry/quarryerr"
)

// The sequence below is every SQL provider's: a request is compiled for
// the provider's dialect (internal/sqlplan), its statements are sent in
// the steps below, and their rows go to the request's sink, which scans
// them and builds the result.

// ListRead is one list a request reads (Lists): the composed list and the
// sink its rows go to.
type ListRead struct {
	Request backend.ListRequest
	Sink    backend.ListSink
	// Page is the list's one statement, for a caller that holds it compiled
	// (sqlplan.Kept); nil compiles Request.
	Page *sqlplan.Statement
}

// List runs one list (Lists).
func (e Executor) List(ctx context.Context, req backend.ListRequest, sink backend.ListSink) error {
	err := e.Lists(ctx, []ListRead{{Request: req, Sink: sink}})
	return err
}

// Lists runs lists as one request, that of the first: a get of more keys than
// one statement reads is a list for each page of them. For each, in order, it
// sends the page, count, facet and group statements together (a list
// for no rows, all but the page), and with them the includes and the
// expansions of the page's rows where the page's own statement can read them
// (sqlplan.RelationsWithPage). Elsewhere those follow together once its keys
// are known (backend.ListSink.Keys). Each longer path's expansion
// follows once the rows owning it are read. An estimated total sends the
// estimate in the count's place, and the count after it only
// when the estimate falls below the list's EstimateThreshold. The
// statements that end one list go with those that begin the next. Each
// statement runs in its own snapshot unless the executor runs in a
// transaction that holds one (on PostgreSQL at REPEATABLE READ or
// stricter), or the first list asks for one snapshot, which the connection
// holds for every statement of every list (Conn.Snapshot).
func (e Executor) Lists(ctx context.Context, lists []ListRead) error {
	if len(lists) == 0 {
		return nil
	}
	stages := make([]*listStages, len(lists))
	for i, list := range lists {
		staged, err := e.listStages(list)
		if err != nil {
			return err
		}
		stages[i] = staged
	}
	lead := lists[0].Request
	op := e.request(lead.Resource.Table, lead.Operation())
	// Lists the provider reads again, in one snapshot (Conn.Snapshot), start
	// from empty sinks.
	read := func(s Sender, op backend.Request) ([]Step, error) {
		if op.Attempt > 1 {
			for _, list := range lists {
				list.Sink.Reset()
			}
		}
		var last []Step
		for _, staged := range stages {
			var err error
			last, err = staged.read(ctx, s, op, last)
			if err != nil {
				return nil, err
			}
		}
		return last, nil
	}
	if lead.Snapshot {
		snapshotErr := e.conn.Snapshot(ctx, op, e.settle, read)
		return snapshotErr
	}
	holder, holds := e.conn.(Holder)
	if !holds {
		readErr := ReadThrough(ctx, e.conn, op, read)
		return readErr
	}
	readErr := holder.Hold(ctx, op, func(s Sender) error {
		err := ReadThrough(ctx, s, op, read)
		return err
	})
	return readErr
}

// listStages is a compiled list as the sends that read it.
type listStages struct {
	e    Executor
	req  backend.ListRequest
	sink backend.ListSink
	// first are the statements that need none of the page's rows.
	first []Step
	// count is the exact count, sent with first unless the list estimates its
	// total.
	count     Step
	estimates bool
	// estimate is what the planner answered, once first is sent.
	estimate int64
	// related reports that first reads the includes and the expansions of the
	// page's rows, and expanded the expansions it reads, as req.Expand has them.
	related  bool
	expanded []bool
}

func (e Executor) listStages(list ListRead) (*listStages, error) {
	req, sink := list.Request, list.Sink
	if list.Page != nil {
		l := &listStages{e: e, req: req, sink: sink}
		page, relations, err := l.page(*list.Page)
		l.first = append([]Step{page}, relations...)
		return l, err
	}
	plan, err := sqlplan.CompileList(e.dialect, req)
	if err != nil {
		return nil, err
	}
	l := &listStages{e: e, req: req, sink: sink, estimates: plan.Estimate != nil}
	var relations []Step
	if !req.NoRows {
		var page Step
		page, relations, err = l.page(plan.Page)
		if err != nil {
			return nil, err
		}
		l.first = append(l.first, page)
	}
	if plan.Count != nil {
		l.count = countStep(*plan.Count, sink.Count)
	}
	switch {
	case plan.Estimate != nil:
		l.first = append(l.first, estimateStep(*plan.Estimate, func(n int64) { l.estimate = n }))
	case plan.Count != nil:
		l.first = append(l.first, l.count)
	}
	if plan.Facets != nil {
		l.first = append(l.first, facetStep(*plan.Facets, sink.Facets))
	}
	if plan.Groups != nil {
		l.first = append(l.first, groupStep(plan.Groups, sink.Groups))
	}
	l.first = append(l.first, relations...)
	return l, nil
}

// page is the step that reads page, and the steps of the relations its
// statement reads with it (sqlplan.RelationsWithPage), sent with it.
func (l *listStages) page(page sqlplan.Statement) (Step, []Step, error) {
	l.expanded = make([]bool, len(l.req.Expand))
	alone := rowsStep(observe.StagePage, page, l.sink.Page)
	if !l.readsRelations() {
		return alone, nil, nil
	}
	with, ok, err := sqlplan.RelationsWithPage(l.e.dialect, l.req, page)
	if err != nil || !ok {
		return alone, nil, err
	}
	l.related = true
	alone.Answer = &Answer{SQL: with.Statement.SQL, Args: with.Statement.Args, Columns: with.Columns}
	relations := make([]Step, 0, len(with.Includes)+len(with.Expansions))
	for _, q := range with.Includes {
		relations = append(relations, includeStep(q, l.sink))
	}
	for i, x := range with.Expansions {
		relations = append(relations, expandStep(x, l.sink))
		l.expanded[with.Expanded[i]] = true
	}
	for i := range relations {
		relations[i].Answer = alone.Answer
	}
	return alone, relations, nil
}

// readsRelations reports a list that reads relations of its rows.
func (l *listStages) readsRelations() bool {
	reads := !l.req.NoRows && (len(l.req.Include) > 0 || len(l.req.Expand) > 0)
	return reads
}

// awaited reports whether a relation waits for the rows first reads: all do
// where none could be read with the page, and otherwise the longer paths'.
func (l *listStages) awaited() bool {
	if !l.readsRelations() {
		return false
	}
	awaited := !l.related || slices.Contains(l.expanded, false)
	return awaited
}

// read reads the list through s, lead sent with its first statements, and
// returns the statements that end it for the caller to send. A list without an
// estimate, whose relations are read with its page, ends with its first.
func (l *listStages) read(ctx context.Context, s Sender, op backend.Request, lead []Step) ([]Step, error) {
	first := lead
	first = append(first, l.first...)
	awaited := l.awaited()
	if !l.estimates && !awaited {
		return first, nil
	}
	err := s.Send(ctx, op, first...)
	if err != nil {
		return nil, err
	}
	// A small population is where the planner errs most against the
	// truth, and where a count costs least.
	var then []Step
	if l.estimates && l.estimate < l.req.EstimateThreshold {
		then = append(then, l.count)
	}
	if l.estimates && l.estimate >= l.req.EstimateThreshold {
		l.sink.Estimate(l.estimate)
	}
	if !awaited {
		return then, nil
	}
	last, err := l.readRelations(ctx, s, op, then)
	return last, err
}

// readRelations reads the relations first did not: the includes and the
// expansions of the page's rows, sent with lead, then, a send for each further
// level, the expansions of the rows those read. It returns the statements
// of the last level for the caller to send, none for a page without rows.
func (l *listStages) readRelations(ctx context.Context, s Sender, op backend.Request, lead []Step) ([]Step, error) {
	keys, err := l.sink.Keys()
	if err != nil {
		return nil, err
	}
	steps := lead
	if !l.related {
		var includes []filtersql.IncludeQuery
		includes, err = sqlplan.Includes(l.e.dialect, l.req, keys)
		if err != nil {
			return nil, err
		}
		for _, q := range includes {
			steps = append(steps, includeStep(q, l.sink))
		}
	}
	// read are the expansions sent: this attempt's, as the list may be read
	// again (Lists).
	read := slices.Clone(l.expanded)
	for {
		var level []int
		for i, e := range l.req.Expand {
			if !read[i] && (e.Parent < 0 || read[e.Parent]) {
				level = append(level, i)
			}
		}
		for _, i := range level {
			owners := keys
			parent := l.req.Expand[i].Parent
			if parent >= 0 {
				owners = l.sink.ExpandedKeys(l.req.Expand[parent].Path)
			}
			x, err := sqlplan.ExpansionOf(l.e.dialect, l.req, i, owners)
			if err != nil {
				return nil, err
			}
			if x.SQL != "" {
				steps = append(steps, expandStep(x, l.sink))
			}
			read[i] = true
		}
		if !slices.Contains(read, false) {
			return steps, nil
		}
		err = s.Send(ctx, op, steps...)
		if err != nil {
			return nil, err
		}
		steps = nil
	}
}

// expandStep reads x's related rows into the sink, and then the keys its
// rows' pairs name.
func expandStep(x sqlplan.Expansion, sink backend.ListSink) Step {
	path := x.Path
	step := Step{Name: observe.StageExpand, Relation: path, SQL: x.SQL, Args: x.Args, Read: func(rows backend.Rows) error {
		pairs := x.Query.Pairs()
		err := sink.Expanded(path, expandedRows{Rows: rows, pairs: pairs})
		if err != nil {
			return err
		}
		sink.Include(path, pairs.Include())
		return nil
	}}
	return step
}

// expandedRows are an expansion's rows as the sink scans its related rows:
// each row's leading pair into pairs, the rest into the sink's
// destinations.
type expandedRows struct {
	backend.Rows
	pairs *filtersql.ExpandPairs
}

func (r expandedRows) Scan(dest ...any) error {
	err := r.pairs.Scan(r.Rows, dest...)
	return err
}

// includeStep reads q's related keys and hands them to the sink.
func includeStep(q filtersql.IncludeQuery, sink backend.ListSink) Step {
	step := Step{Name: observe.StageInclude, Relation: q.Field, SQL: q.SQL, Args: q.Args, Read: func(rows backend.Rows) error {
		res, err := q.Scan(rows)
		if err != nil {
			return err
		}
		sink.Include(q.Field, res)
		return nil
	}}
	return step
}

// Facets sends the facet statement the list compiles to; a request naming
// no facets compiles to none and sends nothing.
func (e Executor) Facets(ctx context.Context, req backend.ListRequest) ([]filter.FacetResult, error) {
	plan, err := sqlplan.CompileList(e.dialect, req)
	if err != nil || plan.Facets == nil {
		return nil, err
	}
	var results []filter.FacetResult
	op := e.request(req.Resource.Table, observe.OperationFacets)
	err = e.conn.Send(ctx, op, facetStep(*plan.Facets, func(read []filter.FacetResult) { results = read }))
	if err != nil {
		return nil, err
	}
	return results, nil
}

func (e Executor) Query(ctx context.Context, req backend.QueryRequest, sink backend.QuerySink) error {
	op := e.request(req.Resource.Table, observe.OperationQuery)
	err := e.conn.Send(ctx, op, rowsStep(observe.StageQuery, sqlplan.Statement{SQL: req.SQL, Args: req.Args}, sink.Rows))
	return err
}

// Update runs the update in one transaction, or under a savepoint of the
// one the executor runs in. Its statements run in order. Current goes
// first when the plan has it (SkipUnchanged, a patch of document members,
// a judged update), reading and locking every target; otherwise Lock,
// which takes a multi-row target's rows in key order. Then Conflict, whose
// row fails the update (E2077), and Owner, both reaching the rows the
// first statement locked and no other. An update that expects something of
// its row reads it again when none of them reached it (refuseStale). A patch
// that changes relation memberships changes them for the keys of the rows
// Owner returned (changed, then unchanged), never the requested keys (relate).
func (e Executor) Update(ctx context.Context, req backend.UpdateRequest, sink backend.UpdateSink) error {
	plan, err := sqlplan.CompileUpdate(e.dialect, req)
	if err != nil {
		return err
	}
	rows := func() violation.Written {
		w := violation.OfUpdate(req)
		return w
	}
	pairs := func() violation.Written {
		w := violation.OfUpdateRelations(req)
		return w
	}
	err = e.refuseOverflow(req.Resource, req.Catalog, func(o violation.Overflows) *quarryerr.ConstraintError {
		overflow := o.Update(req)
		return overflow
	})
	if err != nil {
		return err
	}
	handed, hands, err := sqlplan.HandUpdate(e.dialect, req, plan)
	if err != nil {
		return err
	}
	op := e.request(req.Resource.Table, req.Op())
	violated := e.violation(req.Resource, rows)
	related := e.violation(req.Resource, pairs)
	transactErr := e.conn.Transact(ctx, op, e.settle, violated, func(tx Conn, op backend.Request) error {
		// An attempt the provider runs again starts from an empty sink.
		if op.Attempt > 1 {
			sink.Reset()
		}
		compare := e.compareTexts(ctx, tx, op, req.Resource, req.Catalog, req.Resource.Table)
		var attemptErr error
		if hands {
			attemptErr = updateHanded(ctx, tx, op, plan, handed, sink, compare, violated, related)
		} else {
			attemptErr = updateTargets(ctx, tx, op, plan, sink, compare, violated)
		}
		if attemptErr != nil {
			return attemptErr
		}
		attemptErr = sink.Split()
		if attemptErr != nil {
			return attemptErr
		}
		attemptErr = sink.Pair(compare)
		if attemptErr != nil || !plan.HasRelations() {
			return attemptErr
		}
		if !handed.Related {
			attemptErr = e.relate(ctx, tx, op, req, plan, sink, related)
			return attemptErr
		}
		if handed.Splits {
			_, _, attemptErr = sink.Moved(e.comparePairs(ctx, tx, op, req.Resource, req.Catalog))
			if attemptErr != nil {
				return attemptErr
			}
		}
		attemptErr = sink.Settle()
		return attemptErr
	})
	return transactErr
}

// updateTargets runs plan's statements up to its owner statement in tx.
// A plan with a first statement, Current or Lock, sends it alone
// (lockTargets): the rows it locks are the update's targets, and Conflict
// and Owner, sent together once they are known, reach no other. No
// locked row writes nothing. A Conflict row fails the update with its
// operation's E2077 whatever Owner did, which the transaction's rollback
// undoes. Without Current, Owner is a SELECT that reads the targets
// itself, counted against the bound, and the sink judges its rows before
// any relation changes. A constraint Owner violates is reported as
// violation reports it.
func updateTargets(ctx context.Context, tx Conn, op backend.Request, plan *sqlplan.Update, sink backend.UpdateSink, compare backend.CompareTexts, violated func(backend.Violation) error) error {
	var locked []core.Key
	var err error
	if plan.Owner.Keyed() {
		locked, err = lockTargets(ctx, tx, op, plan, sink, compare)
		if err != nil || len(locked) == 0 {
			return err
		}
	}
	var steps []Step
	var unmet *int64
	if plan.Conflict != nil {
		var conflict sqlplan.Statement
		conflict, err = plan.Conflict.For(locked)
		if err != nil {
			return err
		}
		steps = append(steps, conflictStep(conflict, &unmet))
	}
	var owner sqlplan.Statement
	owner, err = plan.Owner.For(locked)
	if err != nil {
		return err
	}
	// The rows an UPDATE returns are the ones it wrote; a SELECT's are the
	// targets it left.
	read := sink.Unchanged
	if plan.Assigns {
		read = sink.Changed
	}
	bound := boundOf(plan)
	ownerStep := rowsStep(observe.StageOwner, owner, bound.counted(read))
	ownerStep.Violation = violated
	steps = append(steps, ownerStep)
	// Every other refusal is decided before Owner writes, or leaves it no row to
	// write, as an unmet precondition of the one row locked does. Of several
	// rows, Owner writes those that meet theirs.
	refusesWritten := plan.Conflict != nil && len(locked) != 1
	last := !plan.HasRelations() && !refusesWritten
	err = send(ctx, tx, op, last, steps...)
	if unmet != nil {
		err = plan.ConflictError(*unmet)
		return err
	}
	if err != nil {
		return err
	}
	err = bound.check()
	if err != nil {
		return err
	}
	if !plan.Owner.Keyed() {
		err = refuseStale(ctx, tx, op, plan.Stale, bound.read, plan.StaleError)
		if err != nil {
			return err
		}
		err = requireTargets(plan, sink, compare)
		if err != nil {
			return err
		}
	}
	if !plan.Judged || plan.Current != nil {
		return nil
	}
	err = judgeTargets(sink, compare)
	return err
}

// updateHanded runs the update's statements in one batch of tx
// (sqlplan.HandedUpdate): the rows the first locks are the update's targets, and
// those after it reach no other. What updateTargets refuses between the two it
// refuses after both, in the same order, when none of them has written: the
// statements hold the same conditions. An update that waits for its first
// statement's rows sends that one alone, and nothing more when it read none.
func updateHanded(ctx context.Context, tx Conn, op backend.Request, plan *sqlplan.Update, handed sqlplan.HandedUpdate, sink backend.UpdateSink, compare backend.CompareTexts, violated, related func(backend.Violation) error) error {
	bound := boundOf(plan)
	bound.counts = bound.counts || handed.Waits
	// The rows an UPDATE returns are the ones it wrote; a SELECT's are the
	// targets it left.
	readOwner := sink.Unchanged
	if plan.Assigns {
		readOwner = sink.Changed
	}
	var steps []Step
	if handed.First != nil {
		steps = append(steps, firstStep(plan, *handed.First, bound, sink))
	} else {
		readOwner = bound.counted(readOwner)
	}
	var unmet *int64
	if handed.Conflict != nil {
		steps = append(steps, conflictStep(*handed.Conflict, &unmet))
	}
	owner := rowsStep(observe.StageOwner, handed.Owner, readOwner)
	owner.Violation, owner.Writes = violated, plan.Assigns
	steps = append(steps, owner)
	steps = append(steps, relatedSteps(handed, sink, violated, related)...)
	if handed.Waits {
		err := tx.Send(ctx, op, steps[0])
		if err != nil {
			return err
		}
		err = refuseTargets(ctx, tx, op, plan, bound, sink, compare)
		if err != nil {
			return err
		}
		if plan.Judged {
			err = judgeTargets(sink, compare)
			if err != nil {
				return err
			}
		}
		steps = steps[1:]
		if bound.read == 0 || len(steps) == 0 {
			return nil
		}
	}
	err := send(ctx, tx, op, handed.Related || !plan.HasRelations(), steps...)
	if unmet != nil {
		err = plan.ConflictError(*unmet)
		return err
	}
	if err != nil || handed.Waits {
		return err
	}
	err = refuseTargets(ctx, tx, op, plan, bound, sink, compare)
	return err
}

// relatedSteps are the steps of handed's relation changes and of what follows
// them.
func relatedSteps(handed sqlplan.HandedUpdate, sink backend.UpdateSink, violated, related func(backend.Violation) error) []Step {
	steps := make([]Step, 0, len(handed.Relations)+2)
	for _, stmt := range handed.Relations {
		steps = append(steps, relationStep(stmt, handed.Splits, sink, related))
	}
	if handed.Touch != nil {
		touch := rowsStep(observe.StageTouch, *handed.Touch, sink.Reread)
		touch.Violation = violated
		steps = append(steps, touch)
	}
	if handed.Reread != nil {
		steps = append(steps, rowsStep(observe.StageReread, *handed.Reread, sink.Reread))
	}
	return steps
}

// relationStep is the step of stmt, a relation change, which returns the owner of
// every pair it changes where returned.
func relationStep(stmt sqlplan.RelationStatement, returned bool, sink backend.UpdateSink, violated func(backend.Violation) error) Step {
	step := Step{Name: observe.StageRelations, SQL: stmt.SQL, Args: stmt.Args, Violation: violated, Writes: returned}
	if !returned {
		step.Changed = sink.RelationRows
		return step
	}
	step.Read = func(rows backend.Rows) error {
		err := sink.Paired(stmt.Relation, rows)
		return err
	}
	return step
}

// conflictStep reads the position of the precondition a Conflict statement
// returns, if any, into unmet.
func conflictStep(conflict sqlplan.Statement, unmet **int64) Step {
	step := rowsStep(observe.StageConflict, conflict, func(rows backend.Rows) error {
		if rows.Next() {
			var index int64
			err := rows.Scan(&index)
			if err != nil {
				return err
			}
			*unmet = &index
		}
		err := rows.Err()
		return err
	})
	return step
}

// boundOf counts the rows plan's first statement, or its owner statement
// without one, reads.
func boundOf(plan *sqlplan.Update) *targetBound {
	bound := &targetBound{max: plan.MaxRows, refusal: plan.TooManyRows, counts: plan.Stale != nil}
	return bound
}

// firstStep is the step of plan's first statement, its Current or its Lock, as
// stmt runs it.
func firstStep(plan *sqlplan.Update, stmt sqlplan.Statement, bound *targetBound, sink backend.UpdateSink) Step {
	if plan.Current != nil {
		current := rowsStep(observe.StageCurrent, stmt, bound.counted(sink.Targets))
		return current
	}
	lock := rowsStep(observe.StageLock, stmt, bound.counted(sink.Locked))
	return lock
}

// refuseTargets refuses plan's update for the rows its first statement read: more
// than its bound (sqlplan.Update.MaxRows) is ErrTooManyRows, a row that does
// not hold what the update expects of it is E2094 (refuseStale), and a key that
// reached no row of an update that requires every one is refused
// (requireTargets).
func refuseTargets(ctx context.Context, tx Conn, op backend.Request, plan *sqlplan.Update, bound *targetBound, sink backend.UpdateSink, compare backend.CompareTexts) error {
	err := bound.check()
	if err != nil {
		return err
	}
	err = refuseStale(ctx, tx, op, plan.Stale, bound.read, plan.StaleError)
	if err != nil {
		return err
	}
	err = requireTargets(plan, sink, compare)
	return err
}

// requireTargets refuses plan's update when it requires every key to reach a
// row (backend.UpdateRequest.RequireAll) and one reached none.
func requireTargets(plan *sqlplan.Update, sink backend.UpdateSink, compare backend.CompareTexts) error {
	if !plan.RequireAll {
		return nil
	}
	err := sink.Pair(compare)
	if err != nil {
		return err
	}
	err = sink.Require()
	return err
}

// judgeTargets hands a judged update's targets to its sink
// (backend.UpdateSink.Judge), each paired with its key.
func judgeTargets(sink backend.UpdateSink, compare backend.CompareTexts) error {
	err := sink.Pair(compare)
	if err != nil {
		return err
	}
	err = sink.Judge()
	return err
}

// refuseStale fails a write that expects something of its row (stale, nil
// for one that expects nothing) with refusal, when the statement that reaches
// the row returned none, read of them, and the row is there all the same: it
// holds something else. A row that is not there is a target the scope does
// not reach, which the write reports as it reports any.
func refuseStale(ctx context.Context, tx Conn, op backend.Request, stale *sqlplan.Statement, read int, refusal func() error) error {
	if stale == nil || read > 0 {
		return nil
	}
	found, err := countStale(ctx, tx, op, *stale)
	if err != nil || found == 0 {
		return err
	}
	err = refusal()
	return err
}

// countStale is how many rows the stale statements stmts return.
func countStale(ctx context.Context, tx Conn, op backend.Request, stmts ...sqlplan.Statement) (int, error) {
	found := 0
	steps := make([]Step, len(stmts))
	for i, stmt := range stmts {
		steps[i] = rowsStep(observe.StageStale, stmt, func(rows backend.Rows) error {
			for rows.Next() {
				found++
			}
			rowsErr := rows.Err()
			return rowsErr
		})
	}
	err := tx.Send(ctx, op, steps...)
	if err != nil {
		return 0, err
	}
	return found, nil
}

// lockTargets sends plan's first statement, Current or Lock, alone and
// returns the keys of the rows it locked, which the update's later
// statements are bound to. The update is refused for them (refuseTargets), and
// a judged update's targets are judged (judgeTargets), before anything is
// written.
func lockTargets(ctx context.Context, tx Conn, op backend.Request, plan *sqlplan.Update, sink backend.UpdateSink, compare backend.CompareTexts) ([]core.Key, error) {
	bound := boundOf(plan)
	first := plan.Lock
	if plan.Current != nil {
		first = plan.Current
	}
	err := tx.Send(ctx, op, firstStep(plan, *first, bound, sink))
	if err != nil {
		return nil, err
	}
	err = refuseTargets(ctx, tx, op, plan, bound, sink, compare)
	if err != nil {
		return nil, err
	}
	if plan.Judged && plan.Current != nil {
		err = judgeTargets(sink, compare)
		if err != nil {
			return nil, err
		}
	}
	locked, err := sink.LockedKeys()
	return locked, err
}

// targetBound counts the rows the statements that read a filter target
// return, against its bound, max; zero bounds nothing. refusal is the
// error of a target past it. counts has the rows of a target without a bound
// counted too, for a write that expects something of its row (refuseStale).
type targetBound struct {
	max     int
	read    int
	refusal func() error
	counts  bool
}

// counted is read, a step's, counting the rows it reads.
func (b *targetBound) counted(read func(backend.Rows) error) func(backend.Rows) error {
	if b.max == 0 && !b.counts {
		return read
	}
	countedRead := func(rows backend.Rows) error {
		counter := &countedRows{Rows: rows, n: &b.read}
		err := read(counter)
		return err
	}
	return countedRead
}

// check refuses a target that read more rows than its bound.
func (b *targetBound) check() error {
	if b.max == 0 || b.read <= b.max {
		return nil
	}
	err := b.refusal()
	return err
}

// countedRows counts the rows a read advances to.
type countedRows struct {
	backend.Rows
	n *int
}

func (r *countedRows) Next() bool {
	next := r.Rows.Next()
	if next {
		*r.n++
	}
	return next
}

// relate sends what an update that changes relations sends once its
// targets are split: the membership changes for the keys of the rows the
// owner statement returned, then the touch of the rows whose memberships
// they moved, then, for a resource with computed columns, the rereads of
// the changed and the unchanged rows apart, so each row keeps its side of
// the split and a column over a relation's pairs reads them as the update
// left them. A constraint a statement violates is reported as violation
// reports it.
//
// A membership is part of the row a read answers, so a change of one is a
// write of the row, as a write of its columns is. The changed rows were
// written already. An unchanged row whose memberships moved is changed from
// then on (backend.UpdateSink.Moved), and the touch writes it
// (sqlplan.Touch), stamping and counting it as Owner stamps and counts the
// rows it writes, in the round trip after the membership changes, the first
// that knows which rows they moved. A row whose memberships no statement
// moved stays unchanged and is not written. Every row's changes go together,
// so the statements do not grow with the rows. The rows a statement affects
// say whether the one row it is of moved; where it is of several, some of
// them unchanged, it returns the owner of every pair it changed, which says
// whose did.
func (e Executor) relate(ctx context.Context, tx Conn, op backend.Request, req backend.UpdateRequest, plan *sqlplan.Update, sink backend.UpdateSink, violated func(backend.Violation) error) error {
	changed, unchanged, err := sink.Keys()
	if err != nil {
		return err
	}
	owners := slices.Concat(changed, unchanged)
	returned := len(unchanged) > 0 && len(owners) > 1
	relations, err := sqlplan.Relations(e.dialect, req, plan, owners, returned)
	if err != nil || len(relations) == 0 {
		return err
	}
	steps := make([]Step, 0, len(relations)+1)
	for _, stmt := range relations {
		steps = append(steps, relationStep(stmt, returned, sink, violated))
	}
	reread, err := sqlplan.Reread(e.dialect, req, plan, owners)
	if err != nil {
		return err
	}
	var rereads []Step
	if reread != nil {
		rereads = []Step{rowsStep(observe.StageReread, *reread, sink.Reread)}
	}
	if len(unchanged) == 0 || !plan.Touches() {
		// No statement waits for the rows the membership changes moved.
		steps = append(steps, rereads...)
		err = send(ctx, tx, op, true, steps...)
		if err != nil {
			return err
		}
		if len(unchanged) > 0 {
			_, _, err = sink.Moved(e.comparePairs(ctx, tx, op, req.Resource, req.Catalog))
			if err != nil {
				return err
			}
		}
		err = sink.Settle()
		return err
	}
	err = send(ctx, tx, op, false, steps...)
	if err != nil {
		return err
	}
	moved, _, err := sink.Moved(e.comparePairs(ctx, tx, op, req.Resource, req.Catalog))
	if err != nil {
		return err
	}
	touch, err := sqlplan.Touch(e.dialect, req, plan, moved)
	if err != nil {
		return err
	}
	var after []Step
	if touch != nil {
		touchStep := rowsStep(observe.StageTouch, *touch, sink.Reread)
		touchStep.Violation = violated
		after = append(after, touchStep)
	}
	after = append(after, rereads...)
	if len(after) == 0 {
		return nil
	}
	err = send(ctx, tx, op, true, after...)
	if err != nil {
		return err
	}
	err = sink.Settle()
	return err
}

// comparePairs is how each pair table of res's relations compares texts
// (backend.UpdateSink.Moved), asked in tx.
func (e Executor) comparePairs(ctx context.Context, tx Conn, op backend.Request, res *backend.Resource, catalog core.Catalog) func(table string) backend.CompareTexts {
	compared := func(table string) backend.CompareTexts {
		compare := e.compareTexts(ctx, tx, op, res, catalog, table)
		return compare
	}
	return compared
}

// UpdateBatch runs the batch in one transaction, held as Update holds its
// own. Every chunk's Current goes first, locking its targets in key order.
// Each chunk's rows must be exactly its keys (backend.BatchSink.Check), a row
// that does not hold what the batch expects of it told apart from a key of no
// row (refuseStaleRows), and pass the sink's judgment
// (backend.BatchSink.Judge), or nothing is written. Every Owner then goes, in
// one batch of statements. A batch of no rows sends nothing.
func (e Executor) UpdateBatch(ctx context.Context, req backend.UpdateBatchRequest, sink backend.BatchSink) error {
	plan, err := sqlplan.CompileBatch(e.dialect, req)
	if err != nil || len(plan.Chunks) == 0 {
		return err
	}
	rows := func() violation.Written {
		w := violation.OfUpdateBatch(req)
		return w
	}
	err = e.refuseOverflow(req.Resource, req.Catalog, func(o violation.Overflows) *quarryerr.ConstraintError {
		overflow := o.UpdateBatch(req)
		return overflow
	})
	if err != nil {
		return err
	}
	related, err := sqlplan.RelateBatch(e.dialect, req, plan)
	if err != nil {
		return err
	}
	op := e.request(req.Resource.Table, observe.OperationUpdateBatch)
	violated := e.violation(req.Resource, rows)
	transactErr := e.conn.Transact(ctx, op, e.settle, violated, func(tx Conn, op backend.Request) error {
		if op.Attempt > 1 {
			sink.Reset()
		}
		steps := make([]Step, len(plan.Chunks))
		for i, chunk := range plan.Chunks {
			keys := chunk.Keys
			steps[i] = rowsStep(observe.StageCurrent, chunk.Current, func(rows backend.Rows) error {
				targetsErr := sink.Targets(keys, rows)
				return targetsErr
			})
		}
		err := tx.Send(ctx, op, steps...)
		if err != nil {
			return err
		}
		err = sink.Pair(e.compareTexts(ctx, tx, op, req.Resource, req.Catalog, req.Resource.Table))
		if err != nil {
			return err
		}
		err = refuseStaleRows(ctx, tx, op, req, plan, sink.Missed())
		if err != nil {
			return err
		}
		err = sink.Check()
		if err != nil {
			return err
		}
		err = sink.Judge()
		if err != nil {
			return err
		}
		err = e.writeBatch(ctx, tx, op, req, plan, related, sink, violated)
		if err != nil {
			return err
		}
		err = sink.Split()
		if err != nil {
			return err
		}
		err = sink.Settle()
		return err
	})
	return transactErr
}

// writeBatch sends what writes a batch's rows once they are judged: its owner
// statements, then those that replace its rows' pairs (sqlplan.RelatedBatch), the
// touch of the rows they moved, and the reread of those that replace any. The touch
// waits for the keys of the rows that moved where the database does not hand them
// on.
func (e Executor) writeBatch(ctx context.Context, tx Conn, op backend.Request, req backend.UpdateBatchRequest, plan *sqlplan.Batch, related sqlplan.RelatedBatch, sink backend.BatchSink, violated func(backend.Violation) error) error {
	steps := make([]Step, 0, len(related.Owners)+len(related.Relations)+2)
	for _, owner := range related.Owners {
		step := rowsStep(observe.StageOwner, owner, sink.Changed)
		step.Violation, step.Writes = violated, true
		steps = append(steps, step)
	}
	paired := e.violation(req.Resource, func() violation.Written {
		w := violation.OfBatchRelations(req)
		return w
	})
	for _, stmt := range related.Relations {
		step := rowsStep(observe.StageRelations, stmt.Statement, func(rows backend.Rows) error {
			pairedErr := sink.Paired(stmt.Relation, rows)
			return pairedErr
		})
		step.Violation, step.Writes = paired, true
		steps = append(steps, step)
	}
	var rereads []Step
	if related.Reread != nil {
		rereads = []Step{rowsStep(observe.StageReread, *related.Reread, sink.Reread)}
	}
	touched := func(stmt sqlplan.Statement) Step {
		step := rowsStep(observe.StageTouch, stmt, sink.Reread)
		step.Violation = violated
		return step
	}
	if related.Touch != nil {
		steps = append(steps, touched(*related.Touch))
	}
	waits := !related.Handed && plan.Touches()
	if !waits {
		steps = append(steps, rereads...)
	}
	if len(steps) > 0 {
		err := send(ctx, tx, op, !waits, steps...)
		if err != nil {
			return err
		}
	}
	if !plan.ReplacesPairs() {
		return nil
	}
	moved, err := sink.Moved(e.comparePairs(ctx, tx, op, req.Resource, req.Catalog))
	if err != nil || !waits {
		return err
	}
	var after []Step
	touch, err := sqlplan.TouchBatch(e.dialect, req, plan, moved)
	if err != nil {
		return err
	}
	if touch != nil {
		after = append(after, touched(*touch))
	}
	after = append(after, rereads...)
	if len(after) == 0 {
		return nil
	}
	err = send(ctx, tx, op, true, after...)
	return err
}

// refuseStaleRows fails a batch whose rows at missed, positions among req's,
// selected no row, when every one of them is there all the same: each holds
// something other than the batch expects of it (E2094). A key of no row fails
// the batch whatever else it misses, since no other attempt at it can
// succeed: the sink refuses that batch (backend.BatchSink.Check).
func refuseStaleRows(ctx context.Context, tx Conn, op backend.Request, req backend.UpdateBatchRequest, plan *sqlplan.Batch, missed []int) error {
	if len(missed) == 0 {
		return nil
	}
	stale := make([]int, len(missed))
	for i, at := range missed {
		row := req.Rows[at]
		if row.Expected == nil {
			return nil
		}
		stale[i] = row.At
	}
	expecting := 0
	var stmts []sqlplan.Statement
	for _, chunk := range plan.Chunks {
		if chunk.Stale != nil {
			expecting += chunk.Expecting
			stmts = append(stmts, *chunk.Stale)
		}
	}
	// A row the batch reached is among those the statements return, so they
	// return one for each only when every row missed is there too.
	found, err := countStale(ctx, tx, op, stmts...)
	if err != nil || found < expecting {
		return err
	}
	err = backend.StaleRows(req.Resource.Table, stale)
	return err
}

// Insert runs the insert in one transaction, or under a savepoint of the
// one the executor runs in, its chunks sent together (sqlplan.Insert): on
// PostgreSQL and CockroachDB one statement of every row, unless the
// database fills the keys and its RETURNING keeps no order, when each row
// is a statement of its own; on SQLite as many rows a statement as its
// parameter budget holds. A violation names the batch row of a statement
// that wrote one, and no row of one that wrote several. The pairs go once
// every row has scanned, for the keys the rows were written with
// (backend.InsertSink.Keys), a statement per relation whose rows name a
// target (sqlplan.InsertRelations), then the reread of the rows
// (sqlplan.RereadInserted): under the scope's policy, when the insert has
// one (backend.InsertRequest.Admit), the insert refused before it commits
// unless every row is read back (backend.InsertSink.Admitted); otherwise
// for a resource whose computed columns may read the pairs. An insert of
// no rows sends nothing. form is the insert's where the caller holds it, nil
// to compile it (sqlplan.CompileInsert).
func (e Executor) Insert(ctx context.Context, req backend.InsertRequest, form *sqlplan.InsertForm, sink backend.InsertSink) error {
	if len(req.Rows) == 0 {
		return nil
	}
	plan, err := sqlplan.CompileInsert(e.dialect, req, form)
	if err != nil {
		return err
	}
	rows := func() violation.Written {
		w := violation.OfInsert(req, 0, len(req.Rows))
		return w
	}
	err = e.refuseOverflow(req.Resource, req.Catalog, func(o violation.Overflows) *quarryerr.ConstraintError {
		overflow := o.Insert(req)
		return overflow
	})
	if err != nil {
		return err
	}
	related, relates, err := sqlplan.RelateInsert(e.dialect, req, plan)
	if err != nil {
		return err
	}
	op := e.request(req.Resource.Table, observe.OperationCreate)
	steps := make([]Step, len(plan.Chunks))
	for i, chunk := range plan.Chunks {
		first, stmt := chunk.First, chunk.Statement
		if relates {
			stmt = related.Chunks[i]
		}
		steps[i] = rowsStep(observe.StageInsert, stmt, func(rows backend.Rows) error {
			insertedErr := sink.Inserted(first, rows)
			return insertedErr
		})
		steps[i].Writes = true
		steps[i].Violation = e.violation(req.Resource, func() violation.Written {
			w := violation.OfInsert(req, first, chunk.Rows)
			return w
		})
	}
	violated := e.violation(req.Resource, rows)
	// An insert that skips conflicts may return rows no telling whose they are
	// (InsertSink.Pair), and one under a policy a row the policy does not admit
	// (InsertSink.Admitted): each refuses the rows once they are written.
	refusesWritten := req.Admit != nil || len(req.SkipConflicts) > 0
	waits := req.HasPairs() && !relates
	if relates {
		steps = append(steps, e.pairSteps(req, related.Relations, related.Reread, sink)...)
	}
	transactErr := e.conn.Transact(ctx, op, e.settle, violated, func(tx Conn, op backend.Request) error {
		if op.Attempt > 1 {
			sink.Reset()
		}
		attemptErr := send(ctx, tx, op, !refusesWritten && !waits, steps...)
		if attemptErr != nil {
			return attemptErr
		}
		attemptErr = sink.Pair(e.compareTexts(ctx, tx, op, req.Resource, req.Catalog, req.Resource.Table))
		if attemptErr != nil || relates {
			return attemptErr
		}
		after, attemptErr := e.afterInsertSteps(req, sink)
		if attemptErr != nil {
			return attemptErr
		}
		if len(after) > 0 {
			attemptErr = send(ctx, tx, op, !refusesWritten, after...)
			if attemptErr != nil {
				return attemptErr
			}
		}
		if req.Admit == nil {
			return nil
		}
		admitErr := sink.Admitted()
		return admitErr
	})
	return transactErr
}

// afterInsertSteps are what an insert sends once its rows have scanned:
// the pairs of the rows' keys, then their reread, of the rows it wrote
// alone when it skips conflicts (backend.InsertRequest.SkipConflicts). An
// insert with neither pairs nor a policy sends nothing more, and asks its
// sink for no key.
func (e Executor) afterInsertSteps(req backend.InsertRequest, sink backend.InsertSink) ([]Step, error) {
	if !req.HasPairs() && req.Admit == nil {
		return nil, nil
	}
	owners, err := sink.Keys()
	if err != nil {
		return nil, err
	}
	relations, err := sqlplan.InsertRelations(e.dialect, req, owners)
	if err != nil {
		return nil, err
	}
	reread, err := sqlplan.RereadInserted(e.dialect, req, owners)
	if err != nil {
		return nil, err
	}
	steps := e.pairSteps(req, relations, reread, sink)
	return steps, nil
}

// pairSteps are the steps of an insert's pairs, relations, and of reread, which
// reads its rows again once they are written, nil for none.
func (e Executor) pairSteps(req backend.InsertRequest, relations []patchsql.RelationStatement, reread *sqlplan.Statement, sink backend.InsertSink) []Step {
	violated := e.violation(req.Resource, func() violation.Written {
		w := violation.OfInsertRelations(req)
		return w
	})
	steps := make([]Step, 0, len(relations)+1)
	for _, stmt := range relations {
		steps = append(steps, Step{Name: observe.StageRelations, SQL: stmt.SQL, Args: stmt.Args, Changed: sink.RelationRows, Violation: violated})
	}
	if reread != nil {
		steps = append(steps, rowsStep(observe.StageReread, *reread, sink.Reread))
	}
	return steps
}

// Atomic runs compose, requests a caller composes from what earlier ones
// returned, as one write of res's: in one transaction, or under one
// savepoint of the transaction the executor runs in (Conn.Transact),
// settled once compose returns. compose runs its requests on exec, the
// transaction joined (join): each sends its statements there directly,
// under no savepoint of its own, so the composition costs one
// transaction's begin and commit whatever its requests. An error compose
// returns, a request's included, means nothing any of them wrote is kept,
// unless errors.Is(err, quarry.ErrCommitUnknown). The begin and the
// settling of the transaction or savepoint are stages of a transaction
// request of res's table (observe.OperationTransaction). A provider that runs its
// own transactions again (CockroachDB) runs compose again from the start,
// exec reporting the attempt (backend.Request.Attempt). A constraint the
// COMMIT finds violated is a violation of res's, told by constraints
// (backend.UpdateRequest.Constraints).
func (e Executor) Atomic(ctx context.Context, res *backend.Resource, constraints backend.Constraints, compose func(ctx context.Context, exec Executor) error) error {
	op := e.request(res.Table, observe.OperationTransaction)
	violated := e.violation(res, valueless(constraints))
	err := e.conn.Transact(ctx, op, e.settle, violated, func(tx Conn, op backend.Request) error {
		exec := e.in(join(tx), op.Attempt)
		composeErr := compose(ctx, exec)
		return composeErr
	})
	return err
}

// Delete runs the delete in one transaction, or under a savepoint of the
// one the executor runs in. Lock goes first when the plan has it, alone:
// it takes a target of several rows in key order, reads a filter target to
// one row past its bound, which fails the delete before anything is
// deleted, and returns the keys of the rows it locked, which the pair
// removals and the DELETE reach and no other row (deleteRows); no locked
// row deletes nothing. A foreign key that restricts the delete is a
// violation of the resource's (quarryerr.ConstraintReference). The sink
// judges the deleted rows last, and its refusal rolls the delete back. A
// delete that expects something of its row reads it again when neither Lock
// nor the DELETE reached it (refuseStale).
func (e Executor) Delete(ctx context.Context, req backend.DeleteRequest, sink backend.DeleteSink) error {
	plan, err := sqlplan.CompileDelete(e.dialect, req)
	if err != nil {
		return err
	}
	handed, hands, err := sqlplan.HandDelete(e.dialect, req, plan)
	if err != nil {
		return err
	}
	op := e.request(req.Resource.Table, observe.OperationDelete)
	violated := e.violation(req.Resource, valueless(req.Constraints))
	// Of several keys the sink finds one that reached no row once the others'
	// are deleted (DeleteSink.Judge).
	refusesDeleted := req.RequireAll && len(req.Keys) > 1
	transactErr := e.conn.Transact(ctx, op, e.settle, violated, func(tx Conn, op backend.Request) error {
		if op.Attempt > 1 {
			sink.Reset()
		}
		d := &deletion{tx: tx, op: op, plan: plan, sink: sink, violated: violated, last: !refusesDeleted}
		var reached int
		var attemptErr error
		if hands {
			reached, attemptErr = d.handing(ctx, handed)
		} else {
			reached, attemptErr = d.locking(ctx)
		}
		if attemptErr != nil {
			return attemptErr
		}
		attemptErr = refuseStale(ctx, tx, op, plan.Stale, reached, plan.StaleError)
		if attemptErr != nil {
			return attemptErr
		}
		attemptErr = sink.Pair(e.compareTexts(ctx, tx, op, req.Resource, req.Catalog, req.Resource.Table))
		if attemptErr != nil {
			return attemptErr
		}
		attemptErr = sink.Judge()
		return attemptErr
	})
	return transactErr
}

// deletion is one attempt at a delete, in its transaction.
type deletion struct {
	tx       Conn
	op       backend.Request
	plan     *sqlplan.Delete
	sink     backend.DeleteSink
	violated func(backend.Violation) error
	// last says that a DELETE nothing follows is the delete's last statement
	// (send).
	last bool
	// unpaired are the pairs removed so far.
	unpaired int64
}

// run is what a run of the delete's statements found: the pairs it removed and
// the rows it deleted.
type run struct {
	moved   int64
	deleted int
}

// locking runs the delete with its Lock, if it has one, sent alone: the rows it
// locks are the delete's, and a filter target past its bound is refused before
// any goes. It returns how many rows the delete reached.
func (d *deletion) locking(ctx context.Context) (int, error) {
	var locked []core.Key
	if d.plan.Lock != nil {
		bound, step := d.lockStep(*d.plan.Lock)
		err := d.tx.Send(ctx, d.op, step)
		if err != nil {
			return 0, err
		}
		locked, err = d.locked(bound)
		if err != nil || len(locked) == 0 {
			return 0, err
		}
	}
	steps, err := d.boundSteps(locked, d.plan.Reread)
	if err != nil {
		return 0, err
	}
	first := &run{}
	err = d.send(ctx, first, nil, steps)
	if err != nil {
		return 0, err
	}
	reached, err := d.settle(ctx, locked, first)
	return reached, err
}

// handing runs the delete with its Lock in the batch of the statements that
// reach the rows it locks (sqlplan.HandedDelete), which reach none of a filter
// target past its bound: the delete is refused after them as locking refuses it
// before. It returns how many rows the delete reached.
func (d *deletion) handing(ctx context.Context, handed sqlplan.HandedDelete) (int, error) {
	bound, lock := d.lockStep(handed.Lock)
	first := &run{}
	err := d.send(ctx, first, []Step{lock}, deleteSteps{reread: handed.Reread, pairs: handed.Pairs, owner: handed.Owner})
	if err != nil {
		return 0, err
	}
	locked, err := d.locked(bound)
	if err != nil || len(locked) == 0 {
		return 0, err
	}
	reached, err := d.settle(ctx, locked, first)
	return reached, err
}

// lockStep is the step of the delete's Lock as stmt runs it, and the count of
// the rows it reads.
func (d *deletion) lockStep(stmt sqlplan.Statement) (*targetBound, Step) {
	bound := &targetBound{max: d.plan.MaxRows, refusal: d.plan.TooManyRows}
	step := rowsStep(observe.StageLock, stmt, bound.counted(d.sink.Locked))
	return bound, step
}

// locked are the keys of the rows the delete's Lock locked, as bound admits them.
func (d *deletion) locked(bound *targetBound) ([]core.Key, error) {
	err := bound.check()
	if err != nil {
		return nil, err
	}
	keys, err := d.sink.LockedKeys()
	return keys, err
}

// deleteSteps are the statements of one run: the reread, for a delete that has
// one, the pair removals and the DELETE.
type deleteSteps struct {
	reread *sqlplan.Statement
	pairs  []sqlplan.Statement
	owner  sqlplan.Statement
}

// boundSteps are a run's statements bound to the keys locked.
func (d *deletion) boundSteps(locked []core.Key, rereads *sqlplan.Bound) (deleteSteps, error) {
	steps := deleteSteps{pairs: make([]sqlplan.Statement, len(d.plan.Pairs))}
	if rereads != nil {
		reread, err := rereads.For(locked)
		if err != nil {
			return deleteSteps{}, err
		}
		steps.reread = &reread
	}
	for i, pairs := range d.plan.Pairs {
		removal, err := pairs.For(locked)
		if err != nil {
			return deleteSteps{}, err
		}
		steps.pairs[i] = removal
	}
	owner, err := d.plan.Owner.For(locked)
	if err != nil {
		return deleteSteps{}, err
	}
	steps.owner = owner
	return steps, nil
}

// send sends a run's statements after lead and counts what they did into r, each
// pair removed into the sink's relation rows.
func (d *deletion) send(ctx context.Context, r *run, lead []Step, stmts deleteSteps) error {
	steps := make([]Step, 0, len(lead)+len(stmts.pairs)+2)
	steps = append(steps, lead...)
	if stmts.reread != nil {
		steps = append(steps, rowsStep(observe.StageReread, *stmts.reread, d.sink.Reread))
	}
	removed := func(n int64) {
		d.sink.RelationRows(n)
		d.unpaired += n
		r.moved += n
	}
	for _, removal := range stmts.pairs {
		steps = append(steps, Step{Name: observe.StageRelations, SQL: removal.SQL, Args: removal.Args, Changed: removed})
	}
	deleteStep := rowsStep(observe.StageDelete, stmts.owner, func(rows backend.Rows) error {
		counted := &countedRows{Rows: rows, n: &r.deleted}
		err := d.sink.Deleted(counted)
		return err
	})
	deleteStep.Violation = d.violated
	steps = append(steps, deleteStep)
	err := send(ctx, d.tx, d.op, d.last && len(stmts.pairs) == 0, steps...)
	return err
}

// settle ends a delete whose first run over the rows with keys locked is done.
// The DELETE leaves a row that holds a pair again, one another transaction
// committed since the removal without locking the row, and the row's earlier
// pairs are gone by then; so while locked rows are left (sqlplan.Delete.Left), it
// removes their pairs and deletes them again. Each further run is one more such
// pair, so ctx is the only bound the loop needs. A repeated run that found
// neither a pair nor a row to delete leaves rows that are the database's to keep:
// they fail the delete once it has removed pairs (sqlplan.Delete.Kept), and are
// missing otherwise. It returns how many rows the delete reached.
func (d *deletion) settle(ctx context.Context, locked []core.Key, first *run) (int, error) {
	reached := max(len(locked), first.deleted)
	last := first
	for repeated := false; len(d.plan.Pairs) > 0 && last.deleted != len(locked); repeated = true {
		left, err := lockedLeft(ctx, d.tx, d.op, d.plan, d.sink, locked)
		if err != nil || len(left) == 0 {
			return reached, err
		}
		if repeated && last.moved == 0 && last.deleted == 0 {
			if d.unpaired == 0 {
				return reached, nil
			}
			err = d.plan.Kept(len(left))
			return reached, err
		}
		locked = left
		steps, err := d.boundSteps(locked, nil)
		if err != nil {
			return reached, err
		}
		last = &run{}
		err = d.send(ctx, last, nil, steps)
		if err != nil {
			return reached, err
		}
	}
	return reached, nil
}

// lockedLeft are the keys of the rows with keys locked that are still
// there: none of a delete whose DELETE returned fewer rows because a
// cascade of its own took the rest.
func lockedLeft(ctx context.Context, tx Conn, op backend.Request, plan *sqlplan.Delete, sink backend.DeleteSink, locked []core.Key) ([]core.Key, error) {
	stmt, err := plan.Left.For(locked)
	if err != nil {
		return nil, err
	}
	err = tx.Send(ctx, op, rowsStep(observe.StageLock, stmt, sink.Locked))
	if err != nil {
		return nil, err
	}
	left, err := sink.LockedKeys()
	return left, err
}

// CompareTexts is how a request of operation op asks the database how a
// column of res compares texts, between the statements the executor runs for
// it.
func (e Executor) CompareTexts(ctx context.Context, res *backend.Resource, catalog core.Catalog, op observe.Operation) backend.CompareTexts {
	compare := e.compareTexts(ctx, e.conn, e.request(res.Table, op), res, catalog, res.Table)
	return compare
}

// compareTexts asks how table, res's own or one its statements name,
// compares texts, each question of op a statement of its own
// (sqlplan.CompareTexts), sent through s.
func (e Executor) compareTexts(ctx context.Context, s Sender, op backend.Request, res *backend.Resource, catalog core.Catalog, table string) backend.CompareTexts {
	compare := func(column string, texts []string) ([]int, error) {
		stmt, err := sqlplan.CompareTexts(e.dialect, catalog, res, table, column, texts)
		if err != nil {
			return nil, err
		}
		ranks := make([]int, len(texts))
		answered := 0
		err = s.Send(ctx, op, rowsStep(observe.StageKeys, stmt, func(rows backend.Rows) error {
			for rows.Next() {
				var text, rank int
				scanErr := rows.Scan(&text, &rank)
				if scanErr != nil {
					return scanErr
				}
				ranks[text] = rank
				answered++
			}
			rowsErr := rows.Err()
			return rowsErr
		}))
		if err != nil {
			return nil, err
		}
		if answered != len(texts) {
			err = fmt.Errorf("quarry: %s: the database compared %d of %d texts of column %s", table, answered, len(texts), column)
			return nil, err
		}
		return ranks, nil
	}
	return compare
}

// rowsStep runs stmt, a statement over the resource's Columns, and hands
// its rows to read, a sink's.
func rowsStep(name observe.StageName, stmt sqlplan.Statement, read func(backend.Rows) error) Step {
	step := Step{Name: name, SQL: stmt.SQL, Args: stmt.Args, Read: read}
	return step
}

// countStep runs the count and hands its total to keep.
func countStep(stmt sqlplan.Statement, keep func(int64)) Step {
	step := Step{Name: observe.StageCount, SQL: stmt.SQL, Args: stmt.Args, Read: func(rows backend.Rows) error {
		var total int64
		err := ReadOne(rows, &total)
		if err != nil {
			return err
		}
		keep(total)
		return nil
	}}
	return step
}

// estimateStep runs the estimate and hands the planner's rows to keep
// (filtersql.ScanEstimate).
func estimateStep(stmt sqlplan.Statement, keep func(int64)) Step {
	step := Step{Name: observe.StageEstimate, SQL: stmt.SQL, Args: stmt.Args, Read: func(rows backend.Rows) error {
		estimate, err := filtersql.ScanEstimate(rows)
		if err != nil {
			return err
		}
		keep(estimate)
		return nil
	}}
	return step
}

// groupStep runs q and hands its groups to keep.
func groupStep(q *filtersql.GroupQuery, keep func(*filter.Groups)) Step {
	step := Step{Name: observe.StageGroups, SQL: q.SQL, Args: q.Args, Read: func(rows backend.Rows) error {
		groups, err := q.Scan(rows)
		if err != nil {
			return err
		}
		keep(groups)
		return nil
	}}
	return step
}

// facetStep runs q and hands its counts to keep (filtersql.ScanFacetUnion).
func facetStep(q filter.FacetQuery, keep func([]filter.FacetResult)) Step {
	step := Step{Name: observe.StageFacets, SQL: q.SQL, Args: q.Args, Read: func(rows backend.Rows) error {
		results, err := filtersql.ScanFacetUnion(rows)
		if err != nil {
			return err
		}
		keep(results)
		return nil
	}}
	return step
}
