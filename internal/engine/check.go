package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
)

// A resource declares its columns' types in its struct tags and its unique
// constraints in its options, and a SQL database declares both in the
// schema the application's migrations created. Where the two disagree a
// statement can run and answer wrongly: a database enum orders its values
// by its labels, so a resource that does not declare the enum, or declares
// other labels, orders, seeks and compares cursors by an order the
// database does not keep; and a write's violation of a unique constraint
// is named by the declared constraint, which the database must hold. The
// provider checks each resource against the catalog once (Provider.Check,
// or the resource's first request) and caches the verdict for the
// resource's life.

// Check checks the resources' declared columns against the catalog.
func (p *Provider) Check(ctx context.Context, tables ...string) error {
	if p.catalog == nil {
		return nil
	}
	err := p.catalog.await(ctx, nil)
	if len(tables) == 0 {
		return err
	}
	read := p.catalog.awaitTables(ctx, p.catalog.provider, tables)
	checked := errors.Join(err, read)
	return checked
}

// checked is the resource's verdict (Provider.Check) for a request on its
// executor (checkedOn).
func (r *Core) checked(ctx context.Context) error {
	err := r.checkedOn(ctx, r.exec)
	return err
}

// checkedOn is the resource's verdict for a request on exec: nil once the
// catalog agrees with it, which is one atomic load on every request after
// the first; on a request before it, the resource's check, read in the
// transaction exec runs in when the provider reads it there
// (sqlexec.Executor.TxCatalog, awaitIn), or read on the database and awaited
// otherwise (await).
func (r *Core) checkedOn(ctx context.Context, exec sqlexec.Executor) error {
	if r.check == nil {
		return nil
	}
	v := r.check.verdict.Load()
	if v != nil {
		return v.refusal
	}
	reader := exec.TxCatalog()
	if reader != nil {
		err := r.check.catalog.awaitIn(ctx, r.check, reader)
		return err
	}
	err := r.check.catalog.await(ctx, r.check)
	return err
}

// ready is the resource's verdict (checked), then, where the dialect types
// statements by the catalog (filtersql.Dialect.Typed), the catalog of the
// tables s's policies read through their lookups (Scope.lookupTables) that
// no read has found, read on demand and shared (catalog.awaitTables), so a
// request's statements are typed over its lookups as over the resource's
// own tables. A dialect typed over them already, as PostgreSQL's always
// is, reads nothing.
func (r *Core) ready(ctx context.Context, s Scope) error {
	err := r.checked(ctx)
	if err != nil {
		return err
	}
	if r.check == nil {
		return nil
	}
	tables := s.lookupTables()
	if len(tables) == 0 {
		return nil
	}
	typed := r.dialect.WithCatalog(r.provider.typing()).Typed(slices.Values(tables))
	if typed == nil {
		return nil
	}
	err = r.check.catalog.awaitTables(ctx, r.Table, tables)
	return err
}

// catalog is a provider's check of its resources against its database's
// catalog (Provider.Check).
type catalog struct {
	provider string
	reader   backend.CatalogReader
	mu       sync.Mutex
	// unchecked are the checks no read has answered, and refused the ones
	// a read answered with a refusal: Check reads for the first and
	// reports the second. A check answered with no refusal is in neither,
	// so neither grows past the resources still in question.
	unchecked map[*resourceCheck]struct{}
	refused   map[*resourceCheck]struct{}
	// columns are the tables every read so far found, each as the latest
	// read of it found it, which the resources' statements are typed by
	// (backend.ListRequest.Catalog): never nil, and replaced, never
	// changed, so a request holds one for its life. It holds the tables
	// the provider's resources name and the lookup tables requests and
	// Check named that the database has (awaitTables), so it grows to the
	// database's tables at most.
	columns atomic.Pointer[core.Catalog]
	// constraints are what the reads found the tables hold: never nil,
	// replaced as columns is, and bounded as it is.
	constraints atomic.Pointer[heldConstraints]
	// tableFlights are the reads of tables no resource names under way
	// (awaitTables), by table, each removed as its read ends: no more than
	// the tables being read.
	tableFlights map[string]*catalogFlight
}

// newCatalog is the check of the resources of provider, whose database's
// catalog reader reads.
func newCatalog(provider string, reader backend.CatalogReader) *catalog {
	c := &catalog{
		provider: provider, reader: reader,
		unchecked: map[*resourceCheck]struct{}{}, refused: map[*resourceCheck]struct{}{},
		tableFlights: map[string]*catalogFlight{},
	}
	c.columns.Store(&core.Catalog{})
	c.constraints.Store(&heldConstraints{})
	return c
}

// awaitTables reads the catalog of each of tables the columns lack, tables
// no resource names (a policy's lookup tables, Check's tables), whose
// columns type the statements over them: one read of those no read is
// reading, which every caller needing one of them shares while it runs,
// as await's read is shared, run under context.WithoutCancel(ctx) and
// bounded by the catalog timeout alone. A table the read finds joins the
// columns for the provider's life. A table it does not find
// (ErrTableNotFound) and a read that fails are not kept, so the next caller
// reads again. subject, a resource's table or the provider, names the
// caller in its errors. Every table present costs one atomic load.
func (c *catalog) awaitTables(ctx context.Context, subject string, tables []string) error {
	columns := *c.columns.Load()
	held := !slices.ContainsFunc(tables, func(table string) bool {
		_, ok := columns[table]
		missing := !ok
		return missing
	})
	if held {
		return nil
	}
	claim, flights := c.claimTables(tables)
	if claim.started != nil {
		readCtx := context.WithoutCancel(ctx)
		go c.read(readCtx, claim.started, c.reader)
	}
	err := c.wait(ctx, claim)
	if err != nil {
		missing := corebase.SortedKeys(flights)
		failed := fmt.Errorf("quarry: %s: awaiting the catalog of tables %s: %w", subject, strings.Join(missing, ", "), err)
		return failed
	}
	err = c.answerTables(subject, flights)
	return err
}

// claimTables claims, for one caller of awaitTables, one read of each of
// tables the columns lack that no read is reading, and names the reads
// reading the others: by table, the read each missing table waits for.
func (c *catalog) claimTables(tables []string) (catalogClaim, map[string]*catalogFlight) {
	c.mu.Lock()
	defer c.mu.Unlock()
	columns := *c.columns.Load()
	var claim catalogClaim
	flights := map[string]*catalogFlight{}
	waiting := map[*catalogFlight]bool{}
	for _, table := range tables {
		_, held := columns[table]
		_, claimed := flights[table]
		if held || claimed {
			continue
		}
		f := c.tableFlights[table]
		switch {
		case f == nil:
			if claim.started == nil {
				claim.started = &catalogFlight{covers: map[*resourceCheck]uint64{}, done: make(chan struct{}), pending: map[*resourceCheck]error{}}
			}
			f = claim.started
			f.tables = append(f.tables, table)
			c.tableFlights[table] = f
		case !waiting[f]:
			waiting[f] = true
			claim.waiting = append(claim.waiting, f)
		}
		flights[table] = f
	}
	if claim.started != nil {
		slices.Sort(claim.started.tables)
		if len(claim.started.tables) == 1 {
			claim.started.table = claim.started.tables[0]
		}
	}
	return claim, flights
}

// answerTables is what the reads of flights, each missing table's, came
// to once they ended: each failed read's failure, once, and
// ErrTableNotFound for each table a read that succeeded did not find,
// joined; nil when the columns hold every table. A held panic it returns
// is forgotten, as answer forgets one.
func (c *catalog) answerTables(subject string, flights map[string]*catalogFlight) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	columns := *c.columns.Load()
	var errs []error
	failed := map[*catalogFlight]bool{}
	for _, table := range corebase.SortedKeys(flights) {
		f := flights[table]
		if f.err != nil {
			if !failed[f] {
				failed[f] = true
				errs = append(errs, f.err)
			}
			if f.held {
				c.forget(f)
			}
			continue
		}
		_, held := columns[table]
		if !held {
			errs = append(errs, fmt.Errorf("quarry: %s: table %s: %w", subject, table, ErrTableNotFound))
		}
	}
	err := errors.Join(errs...)
	return err
}

// typing is the catalog the provider's statements are typed by
// (catalog.columns): what the reads so far found, nil for a provider that
// reads no catalog.
func (p *Provider) typing() core.Catalog {
	columns := p.published()
	if columns == nil {
		return nil
	}
	return *columns
}

// published is typing's catalog as its reads publish it, a new one each; nil
// for a provider without one.
func (p *Provider) published() *core.Catalog {
	if p.catalog == nil {
		return nil
	}
	columns := p.catalog.columns.Load()
	return columns
}

// catalogColumns are the columns of the resource's table as the catalog
// reads so far found them (Provider.typing), by name.
func (r *Core) catalogColumns() map[string]core.CatalogColumn {
	columns := r.provider.typing()[r.Table]
	return columns
}

// heldConstraints are the constraints of the tables the catalog reads found,
// each as the latest read of it found them. A table whose constraints no read
// found, as under a provider's SkipCatalogCheck, is not in it.
type heldConstraints struct {
	unique map[string]uniqueHeld
	// columns are the columns of each table's named unique constraints and
	// foreign keys (backend.Constraints.Columns).
	columns map[string]map[string][]string
}

// uniqueHeld are a table's unique constraints as a catalog read found them.
type uniqueHeld struct {
	// key is the name of the key's constraint, which names a write's
	// violation of its key (backend.Constraints.Key): the one the latest read
	// that found a named one found, "" for none.
	key     string
	indexes []backend.UniqueIndex
	names   folding
}

// with is h with the constraints read found: new maps, so a request holding
// h's keeps them as they were.
func (h heldConstraints) with(read backend.CatalogRead) heldConstraints {
	held := heldConstraints{unique: map[string]uniqueHeld{}, columns: map[string]map[string][]string{}}
	maps.Copy(held.unique, h.unique)
	maps.Copy(held.columns, h.columns)
	for table, c := range read.Constraints {
		columns, key := c.Named()
		if key == "" {
			key = h.unique[table].key
		}
		held.unique[table] = uniqueHeld{key: key, indexes: c.Unique, names: foldingOf(read)}
		held.columns[table] = columns
	}
	return held
}

// uniqueHeld are table's unique constraints as the provider's catalog reads
// found them, and whether one did: none for a provider that reads no catalog.
func (p *Provider) uniqueHeld(table string) (uniqueHeld, bool) {
	if p.catalog == nil {
		return uniqueHeld{}, false
	}
	held, found := p.catalog.constraints.Load().unique[table]
	return held, found
}

// constraints are what the provider's catalog reads found a write of table may
// violate, none for a provider that reads no catalog.
func (p *Provider) constraints(table string) backend.Constraints {
	if p.catalog == nil {
		return backend.Constraints{}
	}
	held := p.catalog.constraints.Load()
	constraints := backend.Constraints{Key: held.unique[table].key, Columns: held.columns}
	return constraints
}

// arbiters are the indexes a database resolves an ON CONFLICT over target
// by: every valid one over exactly those columns and every row, and, for a
// target among the live rows alone, one over the rows liveOn is NULL in. ""
// is a target over every row.
func (u uniqueHeld) arbiters(target []string, liveOn string) []backend.UniqueIndex {
	named := foldNames(target, u.names)
	var arbiters []backend.UniqueIndex
	for _, index := range u.indexes {
		sameRows := index.LiveOn == "" || u.names.same(index.LiveOn, liveOn)
		columns := foldNames(index.Columns, u.names)
		sameColumns := backend.SameColumns(columns, named)
		if index.Invalid || !sameRows || !sameColumns {
			continue
		}
		arbiters = append(arbiters, index)
	}
	return arbiters
}

// uniques are the resource's declared unique constraints, each with whether
// two NULLs conflict on it (uniqueConstraint.nullsConflict), which the index the
// provider's catalog read found over its columns says. Where no read found the
// table's they do not, as in every index that is not declared otherwise.
func (r *Core) uniques() []uniqueConstraint {
	held, found := r.provider.uniqueHeld(r.Table)
	conflicting := found && slices.ContainsFunc(held.indexes, nullsConflict)
	if !conflicting {
		return r.writes.uniques
	}
	uniques := slices.Clone(r.writes.uniques)
	for i, u := range uniques {
		liveOn := ""
		if u.live {
			liveOn = r.deleted
		}
		arbiters := held.arbiters(u.columns, liveOn)
		uniques[i].nullsConflict = slices.ContainsFunc(arbiters, nullsConflict)
	}
	return uniques
}

func nullsConflict(index backend.UniqueIndex) bool { return index.NullsConflict }

// resourceCheck is one resource's check, shared by every view of it (In,
// WithPaths): pending until a read of the catalog answers it, then its
// verdict.
type resourceCheck struct {
	catalog *catalog
	// table is the resource's.
	table string
	// verdict is nil until a read answers the check.
	verdict atomic.Pointer[checkVerdict]

	// The rest is guarded by catalog.mu.
	subject checkSubject
	// declared counts the resource's declarations (declare): a read
	// claimed before the last one answers none of it.
	declared uint64
	// flight is the read answering the check; nil when none is.
	flight *catalogFlight
}

// checkVerdict is a read's answer to a check: refusal is nil when the
// resource agrees with the catalog.
type checkVerdict struct {
	refusal error
}

// declare makes subject, from the resource's latest declaration, what rc
// checks: the resource's table and columns as it was built, or as a
// relation it gained adds to them. The check is pending again until a read
// answers it.
func (c *catalog) declare(rc *resourceCheck, subject checkSubject) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rc.subject = subject
	rc.declared++
	rc.verdict.Store(nil)
	delete(c.refused, rc)
	c.unchecked[rc] = struct{}{}
}

// catalogFlight is one read of the catalog, which every caller awaiting a
// check it covers waits for.
type catalogFlight struct {
	// covers are the checks the read answers, each with its declaration
	// count when the read was claimed; tables are the tables they name,
	// sorted, and table the one check's resource's table, which the read's
	// stage names, "" for several.
	covers map[*resourceCheck]uint64
	tables []string
	table  string
	done   chan struct{}

	// The rest is guarded by catalog.mu, and set before done is closed.
	// err is the read's failure; nil when the catalog answered.
	err error
	// pending holds why a check the read covered is left unanswered: a
	// table the catalog lacks.
	pending map[*resourceCheck]error
	// panicked is the read's panic, nil for none, which err holds for every
	// caller but the one that started the read: that one panics with it
	// while it waits (wait). left reports that it stopped waiting first,
	// its ctx ended, and held that the read panicked after it left: the
	// read then stays the one answering what it covers until a caller
	// receives its panic as its error (answer, answerTables), so the panic
	// is returned to a caller rather than lost or raised where none can
	// recover it.
	panicked *quarryerr.CatalogPanicError
	left     bool
	held     bool
}

// catalogClaim is what one caller of await waits for: the checks it
// awaits, the read answering each that was pending, the read it runs
// itself, if any, and the others' reads.
type catalogClaim struct {
	checks  []*resourceCheck
	flights map[*resourceCheck]*catalogFlight
	started *catalogFlight
	waiting []*catalogFlight
}

// await answers rc's check, or every check the provider holds when rc is
// nil (Provider.Check): it starts a read of the catalog for the pending
// checks no read is answering, one statement, waits as long as ctx allows
// for it and the reads answering the others, and returns the verdicts'
// refusals and the reads' failures, joined. The read it starts answers
// every caller that waits on it, so it runs to its own deadline, the
// catalog timeout the reader sets, whatever ctx's: under
// context.WithoutCancel(ctx), which keeps ctx's values, its ids and trace.
func (c *catalog) await(ctx context.Context, rc *resourceCheck) error {
	for {
		claim := c.claim(rc)
		if claim.started != nil {
			readCtx := context.WithoutCancel(ctx)
			go c.read(readCtx, claim.started, c.reader)
		}
		err := c.wait(ctx, claim)
		if err != nil {
			failed := c.awaitFailed(rc, err)
			return failed
		}
		again, err := c.answer(claim)
		if !again {
			return err
		}
		ended := ctx.Err()
		if ended != nil {
			failed := c.awaitFailed(rc, ended)
			return failed
		}
	}
}

// awaitIn answers rc's check for a request in a transaction whose provider
// reads the catalog there (sqlexec.Executor.TxCatalog): reader reads it in the
// transaction, under ctx, for this caller alone. The read neither waits
// for a read on the database nor is waited for by another caller, so a
// transaction holding the connection a read on the database waits for
// (SQLite's one) never waits for that read; and the transaction is the
// caller's, so the read ends with its ctx. Its verdict is cached as any
// read's is.
func (c *catalog) awaitIn(ctx context.Context, rc *resourceCheck, reader backend.CatalogReader) error {
	for {
		f := c.claimOwn(rc)
		if f == nil {
			v := rc.verdict.Load()
			return v.refusal
		}
		c.read(ctx, f, reader)
		if f.panicked != nil {
			panic(f.panicked)
		}
		claim := catalogClaim{checks: []*resourceCheck{rc}, flights: map[*resourceCheck]*catalogFlight{rc: f}}
		again, err := c.answer(claim)
		if !again {
			return err
		}
		ended := ctx.Err()
		if ended != nil {
			failed := c.awaitFailed(rc, ended)
			return failed
		}
	}
}

// claimOwn is a read answering rc's check that no other caller waits for
// (awaitIn); nil once a verdict answers it.
func (c *catalog) claimOwn(rc *resourceCheck) *catalogFlight {
	c.mu.Lock()
	defer c.mu.Unlock()
	verdict := rc.verdict.Load()
	if verdict != nil {
		return nil
	}
	f := &catalogFlight{covers: map[*resourceCheck]uint64{rc: rc.declared}, done: make(chan struct{}), pending: map[*resourceCheck]error{}}
	f.name()
	return f
}

// wait waits for the reads claim is answered by, the one it started
// included, until ctx ends, whose error it returns. A panic in the read
// claim started is raised again here, in its caller's goroutine, as a
// statement's is in its request's, as the read's *quarryerr.CatalogPanicError; a
// caller whose ctx ends first leaves it to the next caller that claims the
// read (catalogFlight.held). A read another caller started that panicked
// is its *quarryerr.CatalogPanicError here (answer).
func (c *catalog) wait(ctx context.Context, claim catalogClaim) error {
	flights := claim.waiting
	if claim.started != nil {
		flights = append([]*catalogFlight{claim.started}, flights...)
	}
	for _, f := range flights {
		select {
		case <-f.done:
		case <-ctx.Done():
			c.leave(claim.started)
			ended := ctx.Err()
			return ended
		}
		if f == claim.started && f.panicked != nil {
			panic(f.panicked)
		}
	}
	return nil
}

// leave records that the caller that started f stops waiting for it, so a
// panic in it is held for the next caller that claims it; or, when the
// read has already panicked, raises that panic here. A nil f is no read
// started.
func (c *catalog) leave(f *catalogFlight) {
	if f == nil {
		return
	}
	c.mu.Lock()
	panicked := f.panicked
	if panicked == nil {
		f.left = true
	}
	c.mu.Unlock()
	if panicked != nil {
		panic(panicked)
	}
}

// awaitFailed is err, the end of await's caller's ctx, as the failure of
// rc's check, or of the provider's (rc nil).
func (c *catalog) awaitFailed(rc *resourceCheck, err error) error {
	name := c.provider
	if rc != nil {
		name = rc.table
	}
	failed := fmt.Errorf("quarry: %s: awaiting the catalog check: %w", name, err)
	return failed
}

// claim claims, for one caller of await, the read of every check it awaits
// that is pending and that no read is answering, and names the reads
// answering the rest: rc's check, or every unchecked or refused check when
// rc is nil, in their tables' order.
func (c *catalog) claim(rc *resourceCheck) catalogClaim {
	c.mu.Lock()
	defer c.mu.Unlock()
	checks := []*resourceCheck{rc}
	if rc == nil {
		checks = slices.Concat(slices.Collect(maps.Keys(c.unchecked)), slices.Collect(maps.Keys(c.refused)))
		slices.SortFunc(checks, func(a, b *resourceCheck) int {
			order := cmp.Compare(a.table, b.table)
			return order
		})
	}
	claim := catalogClaim{checks: checks, flights: map[*resourceCheck]*catalogFlight{}}
	waiting := map[*catalogFlight]bool{}
	for _, check := range checks {
		verdict := check.verdict.Load()
		if verdict != nil {
			continue
		}
		if check.flight == nil {
			if claim.started == nil {
				claim.started = &catalogFlight{covers: map[*resourceCheck]uint64{}, done: make(chan struct{}), pending: map[*resourceCheck]error{}}
			}
			claim.started.covers[check] = check.declared
			check.flight = claim.started
		}
		claim.flights[check] = check.flight
		if check.flight != claim.started && !waiting[check.flight] {
			waiting[check.flight] = true
			claim.waiting = append(claim.waiting, check.flight)
		}
	}
	if claim.started != nil {
		claim.started.name()
	}
	return claim
}

// name names the tables f reads, from the subjects of the checks it
// covers as they were claimed, and the table its stage names.
func (f *catalogFlight) name() {
	for check := range f.covers {
		f.table = check.table
		for _, t := range check.subject.tables {
			f.tables = append(f.tables, t.name)
		}
	}
	if len(f.covers) > 1 {
		f.table = ""
	}
	slices.Sort(f.tables)
	f.tables = slices.Compact(f.tables)
}

// read reads the catalog of the tables f names through reader, in one round
// trip under ctx, and answers each check f covers from it (settle). A panic
// in the read, an observer's, settles f as it unwinds with a
// *quarryerr.CatalogPanicError holding the panic's value and this goroutine's
// stack, so every caller waiting on f returns it at once, and the caller
// that started f panics with it while it waits (wait). Once that caller has
// left, the read ends as its error, held for the next caller that claims
// it: a panic in a goroutine no request runs would end the process.
func (c *catalog) read(ctx context.Context, f *catalogFlight, reader backend.CatalogReader) {
	settled := false
	defer func() {
		if settled {
			return
		}
		value := recover()
		if value == nil {
			// runtime.Goexit, which no recover stops: nothing to raise, but
			// no caller may wait on f for an answer it will never get.
			ended := fmt.Errorf("quarry: %s: reading the catalog: %w", c.provider, observe.ErrStagePanicked)
			c.settle(f, backend.CatalogRead{}, ended, nil)
			return
		}
		panicked := &quarryerr.CatalogPanicError{Provider: c.provider, Value: value, Stack: debug.Stack()}
		c.settle(f, backend.CatalogRead{}, panicked, panicked)
	}()
	read, err := reader.ReadCatalog(ctx, f.table, f.tables)
	if err != nil && f.table == "" {
		// The stage's failure names no table: name the provider.
		err = fmt.Errorf("quarry: %s: %w", c.provider, err)
	}
	c.settle(f, read, err, nil)
	settled = true
}

// settle answers each check f covers from read, the catalog f read, or
// leaves it pending when the read failed with err, when the resource was
// declared again since f was claimed, or when the catalog lacks a table it
// names; then it ends f, a read of tables no resource names among them
// (awaitTables). The tables read found join the catalog the resources'
// statements are typed by (columns) before any verdict is published, so a
// request that sees its resource's verdict sees them. panicked is the
// read's panic, nil for none, and err then; a panic the caller that
// started f left is held (catalogFlight.held), f still the read of its
// checks and tables.
func (c *catalog) settle(f *catalogFlight, read backend.CatalogRead, err error, panicked *quarryerr.CatalogPanicError) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		merged := c.columns.Load().Merged(read.Columns)
		c.columns.Store(&merged)
		held := c.constraints.Load().with(read)
		c.constraints.Store(&held)
	}
	f.held = panicked != nil && f.left
	if !f.held {
		c.forget(f)
	}
	for check, declared := range f.covers {
		if err != nil || check.declared != declared {
			continue
		}
		verdict, pending := check.subject.judge(check.table, read)
		if pending != nil {
			f.pending[check] = pending
			continue
		}
		check.verdict.Store(verdict)
		delete(c.unchecked, check)
		if verdict.refusal != nil {
			c.refused[check] = struct{}{}
		}
	}
	f.err, f.panicked = err, panicked
	close(f.done)
}

// forget ends f as the read of the checks and tables it covers, so the
// next caller needing one claims a read of its own. c.mu is held.
func (c *catalog) forget(f *catalogFlight) {
	for _, table := range f.tables {
		if c.tableFlights[table] == f {
			delete(c.tableFlights, table)
		}
	}
	for check := range f.covers {
		if check.flight == f {
			check.flight = nil
		}
	}
}

// answer is what claim's checks come to once the reads it waited for have
// ended: their refusals and the reads' failures, joined; or again, when a
// check is still pending with nothing to say why, as when it was declared
// again since the read that covered it was claimed, and await must claim
// again. A held panic it returns is forgotten, so the next caller reads
// again.
func (c *catalog) answer(claim catalogClaim) (again bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var errs []error
	failed := map[*catalogFlight]bool{}
	for _, check := range claim.checks {
		v := check.verdict.Load()
		if v != nil {
			errs = append(errs, v.refusal)
			continue
		}
		f := claim.flights[check]
		switch {
		case f == nil:
			again = true
		case f.err != nil:
			if !failed[f] {
				failed[f] = true
				errs = append(errs, f.err)
			}
			if f.held {
				c.forget(f)
			}
		case f.pending[check] != nil:
			errs = append(errs, f.pending[check])
		default:
			again = true
		}
	}
	err = errors.Join(errs...)
	return again, err
}
