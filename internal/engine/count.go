package engine

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/observe"
)

// A count is a list's total alone: the list of the request for no rows
// (ListRequest.NoRows), whose total its executor reads as a list's, so
// Count, a list's total and the list route's page_size=0 total cannot
// disagree. An existence check is a get of one key that reads the key's
// columns alone.

// RowCount is the size of a list's matched population (Count).
type RowCount struct {
	// N is the rows counted, at most the count's bound (TotalsUpTo, UpTo);
	// or, when Estimated, the planner's estimate of them.
	N int64
	// Estimated reports an N the database's planner estimated: a count of
	// a request for an estimated total (filter.TotalEstimated), on
	// PostgreSQL at or above the resource's EstimateThreshold (ExactBelow).
	Estimated bool
	// AtLeast reports an N the count's bound stopped at: the population
	// holds N rows or more (filter.PageInfo.TotalCountAtLeast).
	AtLeast bool
}

// countConfig is what a count's options set: a count reads as a list's
// total does, and may stop at a bound (UpTo).
type countConfig struct {
	listConfig
	// upTo is UpTo's bound; nil counts every row.
	upTo *int64
}

// countOption is an option of a count alone.
type countOption func(*countConfig)

func (o countOption) applyCount(c *countConfig) { o(c) }

// UpTo bounds a count at n.
func UpTo(n int64) CountOption {
	upTo := countOption(func(c *countConfig) { c.upTo = &n })
	return upTo
}

// Count is the number of rows a list of req under s matches.
func (a *Resource) Count(ctx context.Context, req *ListRequest, s Scope, opts ...CountOption) (RowCount, error) {
	r := a.Core
	err := r.ready(ctx, s)
	if err != nil {
		return RowCount{}, err
	}
	list, cfg, err := r.composeCount(req, s, opts)
	if err != nil {
		return RowCount{}, err
	}
	reads := r.listReads(&list, cfg.listConfig)
	sink := &countSink{list: list.List}
	err = reads.List(ctx, list, sink)
	if err != nil {
		return RowCount{}, err
	}
	return sink.counted, nil
}

// BuildCount compiles Count of req under s into the statements Count runs.
func (a *Resource) BuildCount(req *ListRequest, s Scope, opts ...CountOption) (*ListPlan, error) {
	r := a.Core
	list, cfg, err := r.composeCount(req, s, opts)
	if err != nil {
		return nil, err
	}
	r.listReads(&list, cfg.listConfig)
	plan, err := r.listPlan(list)
	return plan, err
}

// composeCount composes the count of req under s (Count): the list of
// req's filter, search and total for no rows, at the request's instant,
// counted exactly unless req asks for an estimate and UpTo does not bound
// it, and at most req's bound of rows (TotalsUpTo) or UpTo's.
func (r *Core) composeCount(req *ListRequest, s Scope, opts []CountOption) (backend.ListRequest, countConfig, error) {
	var cfg countConfig
	for _, opt := range opts {
		opt.applyCount(&cfg)
	}
	if cfg.upTo != nil && *cfg.upTo < 1 {
		err := fmt.Errorf("quarry: %s: UpTo(%d): a count's bound is at least 1", r.Table, *cfg.upTo)
		return backend.ListRequest{}, countConfig{}, err
	}
	if req == nil {
		req = &ListRequest{pageSize: r.pageSize, now: r.Cfg.Now(), schema: r.FilterSchema}
	}
	// The count is built from the parts of req that select rows, so no
	// part that shapes rows reaches it.
	counted := &ListRequest{
		filter: req.filter, search: req.search, includeDeleted: req.includeDeleted,
		pageSize: req.pageSize, noRows: true, total: req.total, countUpTo: req.countUpTo, now: req.now, schema: req.schema,
	}
	if counted.total != filter.TotalEstimated || cfg.upTo != nil {
		counted.total = filter.TotalExact
	}
	if cfg.upTo != nil {
		counted.countUpTo = *cfg.upTo
		if counted.countUpTo == math.MaxInt64 {
			// No population holds more, so the count needs no bound.
			counted.countUpTo = 0
		}
	}
	list, err := r.composeList(counted, s)
	if err != nil {
		return backend.ListRequest{}, countConfig{}, err
	}
	list.Op = observe.OperationCount
	return list, cfg, nil
}

// Exists reports whether Get would find the row with key under s.
func (a *Resource) Exists(ctx context.Context, key Key, s Scope, opts ...ExistsOption) (bool, error) {
	r := a.Core
	err := r.ready(ctx, s)
	if err != nil {
		return false, err
	}
	var cfg listConfig
	for _, opt := range opts {
		opt.applyExists(&cfg)
	}
	list, _, err := r.composeExists(key, s)
	if err != nil {
		return false, err
	}
	reads := r.listReads(&list, cfg)
	sink := &existsSink{}
	err = reads.List(ctx, list, sink)
	if err != nil {
		return false, err
	}
	return sink.found, nil
}

// BuildExists compiles Exists of key under s into the statement it runs.
func (a *Resource) BuildExists(key Key, s Scope, opts ...ExistsOption) (*GetPlan, error) {
	r := a.Core
	var cfg listConfig
	for _, opt := range opts {
		opt.applyExists(&cfg)
	}
	list, target, err := r.composeExists(key, s)
	if err != nil {
		return nil, err
	}
	r.listReads(&list, cfg)
	plan, err := r.getPlan(list, target.Keys)
	return plan, err
}

// composeExists composes the existence check of key under s (Exists): the
// get of key (composeGet), reading the columns its keyset needs alone, the
// key's, and the get's target.
func (r *Core) composeExists(key Key, s Scope) (backend.ListRequest, keyTarget, error) {
	get, target, err := r.composeGet(nil, []Key{key}, s)
	if err != nil {
		return backend.ListRequest{}, keyTarget{}, err
	}
	list := get.composed
	list.Op = observe.OperationExists
	list.Columns = r.maskColumns(nil, list.List.Plan())
	return list, target, nil
}

// errCountReadsNoRows is a count's sink handed rows, which a list for no
// rows never reads.
var errCountReadsNoRows = errors.New("a count reads no rows")

// countSink keeps a count's total (backend.ListSink): a list for no rows
// that facets, includes and expands nothing.
type countSink struct {
	// list is the count's composed list, whose bound a count may stop at.
	list    *filtersql.ComposedList
	counted RowCount
}

func (s *countSink) Page(backend.Rows) error { return errCountReadsNoRows }

func (s *countSink) Count(n int64) {
	atLeast := s.list.CountAtLeast(n)
	s.counted = RowCount{N: n, AtLeast: atLeast}
}

func (s *countSink) Estimate(n int64) { s.counted = RowCount{N: n, Estimated: true} }

func (s *countSink) Facets([]filter.FacetResult) {}

func (s *countSink) Groups(*filter.Groups) {}

func (s *countSink) Keys() ([]core.Key, error) { return nil, nil }

func (s *countSink) Include(string, filter.IncludeRows) {}

func (s *countSink) Expanded(string, backend.Rows) error { return errCountReadsNoRows }

func (s *countSink) ExpandedKeys(string) []core.Key { return nil }

func (s *countSink) Reset() { s.counted = RowCount{} }

// existsSink keeps whether an existence check's page holds its row
// (backend.ListSink), whose columns it never scans.
type existsSink struct {
	found bool
}

func (s *existsSink) Page(rows backend.Rows) error {
	for rows.Next() {
		s.found = true
	}
	err := rows.Err()
	return err
}

func (s *existsSink) Count(int64) {}

func (s *existsSink) Estimate(int64) {}

func (s *existsSink) Facets([]filter.FacetResult) {}

func (s *existsSink) Groups(*filter.Groups) {}

func (s *existsSink) Keys() ([]core.Key, error) { return nil, nil }

func (s *existsSink) Include(string, filter.IncludeRows) {}

func (s *existsSink) Expanded(string, backend.Rows) error {
	err := fmt.Errorf("quarry: an existence check expands nothing")
	return err
}

func (s *existsSink) ExpandedKeys(string) []core.Key { return nil }

func (s *existsSink) Reset() { s.found = false }
