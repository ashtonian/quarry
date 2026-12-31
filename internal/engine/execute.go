package engine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlexec"
	"github.com/ashtonian/quarry/patch"
)

// A resource awaits its check against the database's catalog the first
// time it runs a request (checked), composes the request (composeList,
// composeUpdate, composeBatch) with the catalog that check read, which
// types its statements, hands it to its provider's executor with a sink
// (sink.go), and builds the result from the rows the sink scanned into T.
// Which statements run, in which order and round trips, is the
// executor's: the SQL providers' is internal/sqlexec.

// Provider is the provider the resource was built on (New).
func (a *Resource) Provider() *Provider { return a.Core.provider }

// In is the view of r scoped to tx (quarry.Resource.In).
func (r *Core) In(tx *Tx) (*Core, error) {
	err := r.joins(tx)
	if err != nil {
		return nil, err
	}
	exec := r.provider.db.Join(tx.tx)
	scoped := r.on(exec)
	return scoped, nil
}

// on is the view of r that runs every request on exec, a transaction's.
func (r *Core) on(exec sqlexec.Executor) *Core {
	scoped := new(Core)
	*scoped = *r
	scoped.exec, scoped.reads, scoped.View, scoped.inTx = exec, exec, true, true
	return scoped
}

// Atomically runs fn on r, scoped to a transaction (In), with all fn's
// requests under one savepoint of it (sqlexec.Executor.Atomic): an error fn
// returns undoes what each of them wrote and leaves the transaction as one
// failed write does.
func (r *Core) Atomically(ctx context.Context, fn func(ctx context.Context, in *Core) error) error {
	err := r.exec.Atomic(ctx, r.Desc, "", func(ctx context.Context, exec sqlexec.Executor) error {
		in := r.on(exec)
		err := fn(ctx, in)
		return err
	})
	return err
}

// joins refuses a transaction the resource cannot run in (In).
func (r *Core) joins(tx *Tx) error {
	if tx == nil {
		err := fmt.Errorf("quarry: %s: nil transaction", r.Table)
		return err
	}
	if tx.provider != r.provider.name {
		err := fmt.Errorf("quarry: %s: %s transaction for a resource on %s: %w", r.Table, tx.provider, r.provider.name, ErrProviderMismatch)
		return err
	}
	if tx.began != nil && tx.began != r.provider {
		err := fmt.Errorf("quarry: %s: transaction another %s provider began: %w", r.Table, tx.provider, ErrProviderMismatch)
		return err
	}
	return nil
}

// An option names the reads it applies to by the interfaces it
// implements, as a write's does (WriteOption).
type (
	// ListOption configures a list: List and ListPartial.
	ListOption interface{ applyList(*listConfig) }
	// GetOption configures a get: Get, GetPartial and GetMany.
	GetOption interface{ applyGet(*getConfig) }
	// CountOption configures a count: Count and BuildCount.
	CountOption interface{ applyCount(*countConfig) }
	// ExistsOption configures an existence check: Exists.
	ExistsOption interface{ applyExists(*listConfig) }
	// TotalOption configures a total: a list's and a count's.
	TotalOption interface {
		ListOption
		CountOption
	}
	// ReadOption configures every read.
	ReadOption interface {
		ListOption
		GetOption
		CountOption
		ExistsOption
	}
)

type listConfig struct {
	snapshot bool
	primary  bool
	// exactBelow is ExactBelow's threshold, nil for the resource's.
	exactBelow *int64
}

// totalOption is an option of a total, a list's or a count's.
type totalOption func(*listConfig)

func (o totalOption) applyList(c *listConfig) { o(c) }

func (o totalOption) applyCount(c *countConfig) { o(&c.listConfig) }

// ExactBelow counts a read's estimated total exactly below an estimate of n.
func ExactBelow(n int64) TotalOption {
	exactBelow := totalOption(func(c *listConfig) { c.exactBelow = &n })
	return exactBelow
}

// getConfig is what a get's options set: a get reads as a list does,
// and may lock the rows it reads (ForUpdate).
type getConfig struct {
	listConfig
	lock bool
	// keys are the relations IncludeKeys names, each with its per-row cap.
	keys map[string]int
}

// getOption is an option of a get alone.
type getOption func(*getConfig)

func (o getOption) applyGet(c *getConfig) { o(c) }

// ForUpdate locks the rows a get reads until the transaction ends.
func ForUpdate() GetOption {
	forUpdate := getOption(func(c *getConfig) { c.lock = true })
	return forUpdate
}

// IncludeKeys also reads the related keys of each named relation.
func IncludeKeys(limit int, relations ...string) GetOption {
	includeKeys := getOption(func(c *getConfig) {
		if c.keys == nil {
			c.keys = make(map[string]int, len(relations))
		}
		for _, name := range relations {
			c.keys[name] = limit
		}
	})
	return includeKeys
}

// readOption is an option of every read.
type readOption func(*listConfig)

func (o readOption) applyList(c *listConfig) { o(c) }

func (o readOption) applyGet(c *getConfig) { o(&c.listConfig) }

func (o readOption) applyCount(c *countConfig) { o(&c.listConfig) }

func (o readOption) applyExists(c *listConfig) { o(c) }

// OneSnapshot makes a read's parts read one snapshot of the database.
func OneSnapshot() ReadOption {
	oneSnapshot := readOption(func(c *listConfig) { c.snapshot = true })
	return oneSnapshot
}

// Primary makes a read run on the provider's writer, not its reader.
func Primary() ReadOption {
	primary := readOption(func(c *listConfig) { c.primary = true })
	return primary
}

// listOptions applies opts to the composed list and returns the executor
// it reads on.
func (r *Core) listOptions(list *backend.ListRequest, opts []ListOption) sqlexec.Executor {
	var cfg listConfig
	for _, opt := range opts {
		opt.applyList(&cfg)
	}
	reads := r.listReads(list, cfg)
	return reads
}

// listReads applies cfg, a list's or a count's options, to the composed
// list and returns the executor it reads on.
func (r *Core) listReads(list *backend.ListRequest, cfg listConfig) sqlexec.Executor {
	list.Snapshot = cfg.snapshot
	if cfg.exactBelow != nil {
		list.EstimateThreshold = *cfg.exactBelow
	}
	reads := r.readsOn(cfg)
	return reads
}

// getOptions applies opts to the list a get composed (applyGetConfig),
// refusing a lock (ForUpdate) outside a transaction, and returns the
// executor it reads on.
func (r *Core) getOptions(list *backend.ListRequest, opts []GetOption) (sqlexec.Executor, error) {
	cfg := getConfigOf(opts)
	if cfg.lock && !r.inTx {
		err := fmt.Errorf("quarry: %s: ForUpdate: %w", r.Table, ErrNoTransaction)
		return sqlexec.Executor{}, err
	}
	err := r.applyGetConfig(list, cfg)
	if err != nil {
		return sqlexec.Executor{}, err
	}
	reads := r.readsOn(cfg.listConfig)
	return reads, nil
}

// getConfigOf is what opts, a get's options, set.
func getConfigOf(opts []GetOption) getConfig {
	var cfg getConfig
	for _, opt := range opts {
		opt.applyGet(&cfg)
	}
	return cfg
}

// applyGetConfig applies cfg to the list a get composed: its snapshot, its
// lock (ForUpdate) and the relations IncludeKeys reads.
func (r *Core) applyGetConfig(list *backend.ListRequest, cfg getConfig) error {
	list.Snapshot, list.Lock = cfg.snapshot, cfg.lock
	err := r.includeKeys(list, cfg.keys)
	return err
}

// CheckIncludeKeys reports whether quarry.IncludeKeys reads the related
// keys of each of relations: a has-many or many-to-many of the resource
// whose rows it correlates on its key, the key an include groups related
// keys by. A belongs-to has no include: its related key is the row's own
// foreign key.
func (a *Resource) CheckIncludeKeys(relations ...string) error {
	err := a.Core.checkIncludeKeys(relations)
	return err
}

// checkIncludeKeys is CheckIncludeKeys.
func (r *Core) checkIncludeKeys(relations []string) error {
	for _, name := range relations {
		field, ok := r.FilterSchema.Fields[name]
		if !ok || field.Relation == nil {
			err := fmt.Errorf("quarry: %s: IncludeKeys: %q is no relation of the resource", r.Table, name)
			return err
		}
		if field.Relation.Kind == core.BelongsTo {
			err := fmt.Errorf("quarry: %s: IncludeKeys: %q is a belongs-to, whose related key is the row's own foreign key", r.Table, name)
			return err
		}
		owner := field.Relation.OwnerColumns()
		if !slices.Equal(owner, r.PK) {
			err := fmt.Errorf("quarry: %s: IncludeKeys: %q correlates on %s, and an include groups related keys by the owner's key (%s)",
				r.Table, name, strings.Join(owner, ", "), strings.Join(r.PK, ", "))
			return err
		}
	}
	return nil
}

// includeKeys adds the relations IncludeKeys named to list's includes,
// each at its cap or the include's own, whichever is larger; a relation
// list expands keeps the expansion's keys.
func (r *Core) includeKeys(list *backend.ListRequest, keys map[string]int) error {
	for _, name := range slices.Sorted(maps.Keys(keys)) {
		limit := keys[name]
		err := r.checkIncludeKeys([]string{name})
		if err != nil {
			return err
		}
		if limit < 1 {
			err = fmt.Errorf("quarry: %s: IncludeKeys: %q: limit %d: must be at least 1", r.Table, name, limit)
			return err
		}
		expanded := slices.ContainsFunc(list.Expand, func(e backend.Expansion) bool {
			ok := e.Path == name
			return ok
		})
		if expanded {
			continue
		}
		// A relation the request includes too is read once, at the larger
		// of the two caps; any other at IncludeKeys' own.
		capped := limit
		if slices.Contains(list.Include, name) {
			capped = max(limit, list.IncludeLimit(name))
		} else {
			list.Include = append(list.Include, name)
		}
		if capped == filtersql.DefaultMaxIncludePerRelation {
			continue
		}
		if list.IncludeLimits == nil {
			list.IncludeLimits = make(map[string]int)
		}
		list.IncludeLimits[name] = capped
	}
	return nil
}

// readsOn is the executor a read cfg configures runs on: the writer's
// when it asks for it (Primary), the resource's reads otherwise.
func (r *Core) readsOn(cfg listConfig) sqlexec.Executor {
	if cfg.primary {
		return r.exec
	}
	return r.reads
}

// ListRows reads the page of req under s as List does, or, when partial,
// as ListPartial does under the request's field mask, which it returns.
func (r *Core) ListRows(ctx context.Context, req *ListRequest, s Scope, opts []ListOption, partial bool) (RowsPage, *FieldMask, error) {
	err := r.ready(ctx, s)
	if err != nil {
		return RowsPage{}, nil, err
	}
	list, err := r.composeList(req, s)
	if err != nil {
		return RowsPage{}, nil, err
	}
	reads := r.listOptions(&list, opts)
	var mask *FieldMask
	if partial && req != nil && len(req.fields) > 0 {
		mask = NewFieldMask(req.fields, req.members)
		list.Columns = r.maskColumns(req.fields, list.List.Plan())
	}
	list.List, err = r.resume(ctx, reads, list.List, s)
	if err != nil {
		return RowsPage{}, nil, err
	}
	page, err := r.list(ctx, reads, list, req.expansions())
	if err != nil {
		return RowsPage{}, nil, err
	}
	return page, mask, nil
}

// list runs the composed list, which expands expand, on reads and builds
// its page (lists).
func (r *Core) list(ctx context.Context, reads sqlexec.Executor, list backend.ListRequest, expand []listExpansion) (RowsPage, error) {
	pages, err := r.lists(ctx, reads, []composedList{{composed: list, expand: expand}})
	if err != nil {
		return RowsPage{}, err
	}
	page := pages[0]
	return page, nil
}

// lists runs the composed lists on reads as one request and builds each
// one's page, once each resource they expand is checked (checked), as the
// resource itself is before it composes a list: an expansion reads and
// orders the target's rows.
func (r *Core) lists(ctx context.Context, reads sqlexec.Executor, lists []composedList) ([]RowsPage, error) {
	sinks := make([]*listSink, len(lists))
	runs := make([]sqlexec.ListRead, len(lists))
	for i, list := range lists {
		for _, e := range list.expand {
			err := e.exp.target.checkedOn(ctx, r.exec)
			if err != nil {
				return nil, err
			}
		}
		// A path's statement is typed by the tables of the resource owning its
		// rows, which the checks above may have read since the list composed.
		if len(list.expand) > 0 {
			list.composed.Catalog = r.provider.typing()
		}
		sinks[i] = &listSink{r: r, list: list.composed, expand: list.expand}
		runs[i] = sqlexec.ListRead{Request: list.composed, Sink: sinks[i]}
	}
	err := reads.Lists(ctx, runs)
	if err != nil {
		return nil, err
	}
	pages := make([]RowsPage, len(sinks))
	for i, sink := range sinks {
		pages[i], err = sink.result()
		if err != nil {
			return nil, err
		}
	}
	return pages, nil
}

// Facets composes a facets request.
func (a *Resource) Facets(ctx context.Context, req *ListRequest, s Scope, opts ...ListOption) (map[string][]filter.FacetBucket, error) {
	r := a.Core
	err := r.ready(ctx, s)
	if err != nil {
		return nil, err
	}
	list, err := r.composeList(req, s)
	if err != nil {
		return nil, err
	}
	reads := r.listOptions(&list, opts)
	list.List, err = r.resume(ctx, reads, list.List, s)
	if err != nil {
		return nil, err
	}
	results, err := reads.Facets(ctx, list)
	if err != nil {
		return nil, err
	}
	facets := filter.FacetMap(results)
	return facets, nil
}

// QueryStatement is quarryplan.QueryStatement's rows, untyped.
func (r *Core) QueryStatement(ctx context.Context, st Statement) (RowSlice, error) {
	err := r.checked(ctx)
	if err != nil {
		return RowSlice{}, err
	}
	sink := &querySink{r: r}
	err = r.exec.Query(ctx, backend.QueryRequest{Resource: r.Desc, SQL: st.SQL, Args: st.Args}, sink)
	if err != nil {
		return RowSlice{}, err
	}
	return sink.rows, nil
}

// Update is quarry.Resource.Update's result, its rows untyped.
func (r *Core) Update(ctx context.Context, p patch.Input, target Target, s Scope, opts []UpdateOption) (RowsUpdate, error) {
	err := r.ready(ctx, s)
	if err != nil {
		return RowsUpdate{}, err
	}
	cfg := newUpdateConfig(opts)
	now := r.Cfg.Now()
	req, keys, err := r.composeUpdate(p, target, s, cfg, now)
	if err != nil {
		return RowsUpdate{}, err
	}
	pairs := r.targetPairs(target, keys)
	require := r.requiring(cfg.requireAll, "update", pairs)
	req.RequireAll = require != nil
	sink := &updateSink{r: r, keys: len(req.Keys), pairs: pairs, require: require, judge: r.judging(ctx, cfg, req.Options, onePatch(req.Patch))}
	err = r.exec.Update(ctx, req, sink)
	if err != nil {
		err = refusedBy(err)
		return RowsUpdate{}, err
	}
	updated := sink.result()
	return updated, nil
}

// UpdateBatch is quarry.Resource.UpdateBatch's result, its rows untyped.
func (r *Core) UpdateBatch(ctx context.Context, rows []RowUpdate, s Scope, opts []UpdateOption) (RowsUpdate, error) {
	err := r.ready(ctx, s)
	if err != nil {
		return RowsUpdate{}, err
	}
	cfg := newUpdateConfig(opts)
	req, err := r.composeBatch(rows, s, cfg)
	if err != nil {
		return RowsUpdate{}, err
	}
	sink, err := r.newBatchSink(req)
	if err != nil {
		return RowsUpdate{}, err
	}
	sink.judge = r.batchJudging(ctx, cfg, req, sink.pairs)
	err = r.exec.UpdateBatch(ctx, req, sink)
	if err != nil {
		err = refusedBy(err)
		return RowsUpdate{}, err
	}
	return sink.res, nil
}

// scanRows scans rows, a result's over Columns, through the row contract.
func (r *Core) scanRows(rows backend.Rows) (RowSlice, error) {
	scanned, err := r.scanRowsOver(rows, nil, 0)
	return scanned, err
}

// scanRowsOver scans rows, a result's over columns, a subsequence of the
// columns the resource reads, or over every one when columns is nil. A
// provider that reports which of the result's columns are documents
// (backend.Rows.Documents) does so once the first row is read; they decode
// as stored documents, so their rules, and the scan every row reuses, are
// built then. Each row is scanned in place, into the result's next element.
//
// capacity is the rows the result is allocated for when its first row
// arrives: no more than the caller knows the result can hold, so a result
// that holds them never grows, and one that holds more grows as append
// grows it. An empty result allocates nothing. The result is allocated at
// its full length, every row zero, and cut to the rows scanned once they
// are read, so a row costs one reflect.Value.Index rather than the
// appends of a slice held in reflect.
func (r *Core) scanRowsOver(rows backend.Rows, columns []string, capacity int) (RowSlice, error) {
	var (
		out     RowSlice
		scan    *RowScan
		scanned int
	)
	for rows.Next() {
		if scan == nil {
			rules, err := r.rulesFor(columns, rows.Documents(r.textDocuments))
			if err != nil {
				return RowSlice{}, err
			}
			scan = NewRowScan(rules)
			out = newRowSlice(r.rowsType, capacity, capacity)
			out.rules = rules
		}
		allocated := out.Len()
		if scanned == allocated {
			out.extend()
		}
		item := out.at(scanned)
		err := scan.Row(item, rows.Scan)
		if err != nil {
			return RowSlice{}, err
		}
		scanned++
	}
	err := rows.Err()
	if err != nil {
		return RowSlice{}, err
	}
	out.truncate(scanned)
	return out, nil
}

// rulesFor are the scan rules for a result over columns (every column the
// resource reads when nil) whose documents columns the database reports as
// JSON documents: the resource's own for every column and no such report,
// where the catalog declares none of its scannedLists a native array.
// Its errors, as a scan's, are a statement's, which name the table.
func (r *Core) rulesFor(columns, documents []string) (*RowRules, error) {
	arrays := slices.ContainsFunc(r.scannedLists, r.nativeArray)
	if columns == nil && len(documents) == 0 && !arrays {
		rulesFor := &r.scanRules
		return rulesFor, nil
	}
	if columns == nil {
		columns = r.read
	}
	rules, err := r.RowRulesOver(columns, ScanJSON(documents...))
	if err != nil {
		return nil, err
	}
	rulesFor := &rules
	return rulesFor, nil
}

// lockedKeys scans rows, a write's Lock's, which hold the key columns
// alone in key order, as the keys of the rows it locked, normalized as the
// statements bound to them bind them (normalizedKeys).
func (r *Core) lockedKeys(rows backend.Rows) ([]core.Key, error) {
	items, err := r.scanRowsOver(rows, r.PK, 0)
	if err != nil {
		return nil, err
	}
	keys, err := r.normalizedKeys(items)
	return keys, err
}

// normalizedKeys are the rows' keys, in the rows' order, normalized
// (ownerKeys) as statements over the rows bind them; a row without a key
// is refused (storedKey).
func (r *Core) normalizedKeys(items RowSlice) ([]core.Key, error) {
	keys := make([]Key, items.Len())
	for i := range items.Len() {
		k, err := r.storedKey(items.at(i))
		if err != nil {
			return nil, err
		}
		keys[i] = k
	}
	normalized, err := r.ownerKeys(keys)
	return normalized, err
}

// keys are the rows' keys (Key), in the rows' order.
func (r *Core) keys(items RowSlice) ([]Key, error) {
	keys := make([]Key, items.Len())
	for i := range items.Len() {
		k, err := r.KeyOf(items.at(i))
		if err != nil {
			return nil, err
		}
		keys[i] = k
	}
	return keys, nil
}

// ownsPlan refuses a list plan r did not build (ownsRead). It reads plan
// through its own type rather than ReadPlan, so a plan its caller holds on
// the stack (quarryplan's copy for Page) stays there.
func (r *Core) ownsPlan(plan *ListPlan) error {
	read := plan.read()
	_, err := r.ownsBuilt(read)
	return err
}

// ownsRead refuses a read plan r did not build: its keyset and includes
// name another table's columns. It returns the composed read the plan
// compiled, its includes the plan's Include.
func (r *Core) ownsRead(plan ReadPlan) (backend.ListRequest, error) {
	if plan == nil {
		err := fmt.Errorf("quarry: %s: nil plan", r.Table)
		return backend.ListRequest{}, err
	}
	read := plan.read()
	request, err := r.ownsBuilt(read)
	return request, err
}

// ownsBuilt refuses a read that is not of a plan r built: an unbuilt
// plan's, or one built for another table.
func (r *Core) ownsBuilt(read plannedRead) (backend.ListRequest, error) {
	if !read.built {
		err := fmt.Errorf("quarry: %s: nil %s plan", r.Table, read.kind)
		return backend.ListRequest{}, err
	}
	if read.table != r.Table {
		err := fmt.Errorf("quarry: %s: %s plan built for %q", r.Table, read.kind, read.table)
		return backend.ListRequest{}, err
	}
	return read.request, nil
}
