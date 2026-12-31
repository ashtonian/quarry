package filter

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/quarryerr"
)

// The bounds of one grouped list, where its resource sets no others.
const (
	// MaxGroupTerms bounds the terms of group_by.
	MaxGroupTerms = 3
	// DefaultMaxAggregates bounds the aggregates of one request.
	DefaultMaxAggregates = 8
	// DefaultMaxGroups bounds the groups one request answers.
	DefaultMaxGroups = 100
)

// SortCount is the group_sort name that orders groups by their rows.
const SortCount = "count"

// TimeUnit is the calendar unit a group term buckets a date or a timestamp
// by, in UTC. A week starts on Monday (ISO 8601).
type TimeUnit string

const (
	UnitHour    TimeUnit = "hour" // of a timestamp alone
	UnitDay     TimeUnit = "day"
	UnitWeek    TimeUnit = "week"
	UnitMonth   TimeUnit = "month"
	UnitQuarter TimeUnit = "quarter"
	UnitYear    TimeUnit = "year"
)

// GroupTerm is one key a list groups its rows by: a field's value, or the
// bucket holding it.
type GroupTerm struct {
	// Name is the term as the request spells it, which keys the answer:
	// "status", "created_at:day", "price:100".
	Name  string
	Field string
	// Unit buckets a date or a timestamp; its bucket's key is its first
	// instant.
	Unit TimeUnit
	// Width buckets a number, as canonical decimal text: a value v is in
	// the bucket keyed by the greatest multiple of Width not above v.
	Width string
}

// Aggregate is a function of one field's values in each group.
type Aggregate struct {
	// Name is the aggregate as the request spells it, which keys the
	// answer: "price:sum".
	Name  string
	Field string
	Func  AggregateFunc
}

// GroupSort orders groups by their count (SortCount), an aggregate or a
// term, by its Name.
type GroupSort struct {
	Name string
	Desc bool
}

// Grouping is what a list groups its matched rows by (group_by), what it
// computes over each group (aggregate), and which groups it answers: the
// first Limit in Sort's order, then in ascending order of the terms, NULL
// last either way. A Grouping without terms is one group, of every matched
// row.
type Grouping struct {
	By         []GroupTerm
	Aggregates []Aggregate
	Sort       []GroupSort
	Limit      int
}

// Clone is a copy of g that shares nothing with it; nil for nil.
func (g *Grouping) Clone() *Grouping {
	if g == nil {
		return nil
	}
	out := *g
	out.By, out.Aggregates, out.Sort = slices.Clone(g.By), slices.Clone(g.Aggregates), slices.Clone(g.Sort)
	grouping := &out
	return grouping
}

// Group is one group of a grouped list. Every key and value is canonical
// text, as a facet bucket's key is: a number's plain decimal, a timestamp's
// UTC instant.
type Group struct {
	// Key holds each term's value or bucket, by the term's Name; nil for
	// NULL, and for NaN and the infinities.
	Key map[string]*string `json:"key"`
	// Count is the rows in the group.
	Count int64 `json:"count"`
	// Values holds each aggregate, by its Name; nil where no row of the
	// group holds a value.
	Values map[string]*string `json:"values,omitempty"`
}

// Groups are the groups of a grouped list.
type Groups struct {
	// Items are the groups in order, never nil.
	Items []Group `json:"items"`
	// Truncated reports that the matched rows make more groups than Items.
	Truncated bool `json:"truncated"`
}

// GroupingRequest is a list request's grouping as text: the group_by,
// aggregate and group_sort names, and group_limit, 0 for none given.
type GroupingRequest struct {
	GroupBy   []string
	Aggregate []string
	Sort      []string
	Limit     int
}

// Requested reports that r names any part of a grouping.
func (r GroupingRequest) Requested() bool {
	requested := len(r.GroupBy) > 0 || len(r.Aggregate) > 0 || len(r.Sort) > 0 || r.Limit != 0
	return requested
}

// GroupingBounds are a resource's bounds on a grouping: the aggregates one
// request names and the groups it answers.
type GroupingBounds struct {
	Aggregates, Groups int
}

// ParseGrouping reads req against schema, nil for a request that groups and
// aggregates nothing. A field that is not groupable, or not aggregatable, is
// E2071; a malformed term, a function the field does not take, a name in
// group_sort that the request does not compute, and a request past a bound
// are E2067 on their parameter. A group_limit above bounds.Groups is
// bounds.Groups.
func ParseGrouping(schema *ResourceSchema, req GroupingRequest, bounds GroupingBounds) (*Grouping, error) {
	if !req.Requested() {
		return nil, nil
	}
	g := &Grouping{Limit: bounds.Groups}
	err := eachName(req.GroupBy, func(name string) error {
		added := g.addTerm(schema, name)
		return added
	})
	if err != nil {
		return nil, err
	}
	err = eachName(req.Aggregate, func(name string) error {
		aggregate, parseErr := parseAggregate(schema, name)
		if parseErr != nil {
			return parseErr
		}
		g.Aggregates = append(g.Aggregates, aggregate)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(g.Aggregates) > bounds.Aggregates {
		err = groupingError(ParamAggregate, fmt.Sprintf("aggregate takes at most %d, got %d", bounds.Aggregates, len(g.Aggregates)))
		return nil, err
	}
	if len(g.By) == 0 {
		err = checkUngrouped(req, g)
		if err != nil {
			return nil, err
		}
	}
	err = eachName(req.Sort, func(name string) error {
		sort, parseErr := g.parseSort(name)
		if parseErr != nil {
			return parseErr
		}
		g.Sort = append(g.Sort, sort)
		return nil
	})
	if err != nil {
		return nil, err
	}
	switch {
	case req.Limit < 0:
		err = groupingError(ParamGroupLimit, fmt.Sprintf("group_limit must be at least 1, got %d", req.Limit))
		return nil, err
	case req.Limit > 0:
		g.Limit = min(req.Limit, bounds.Groups)
	}
	return g, nil
}

// checkUngrouped refuses a request without group_by terms that orders or
// bounds groups, or that asks for nothing.
func checkUngrouped(req GroupingRequest, g *Grouping) error {
	switch {
	case len(req.Sort) > 0:
		err := groupingError(ParamGroupSort, "group_sort orders groups, and needs group_by")
		return err
	case req.Limit != 0:
		err := groupingError(ParamGroupLimit, "group_limit bounds groups, and needs group_by")
		return err
	case len(g.Aggregates) == 0:
		err := groupingError(ParamGroupBy, "group_by and aggregate name nothing")
		return err
	}
	return nil
}

// eachName calls read with each of names, trimmed, skipping an empty and a
// repeated one, and stops at read's first error. A name is kept, to find its
// repeats, once read has accepted it, and is found by its hash, so reading
// names costs a multiple of their length however many a request sends.
func eachName(names []string, read func(name string) error) error {
	accepted := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || accepted[name] {
			continue
		}
		err := read(name)
		if err != nil {
			return err
		}
		accepted[name] = true
	}
	return nil
}

// addTerm adds the term name spells to g unless g holds it under another
// spelling (a width of 2.5 and of 2.50). It refuses the first term past
// MaxGroupTerms, so no request reads more terms than that.
func (g *Grouping) addTerm(schema *ResourceSchema, name string) error {
	term, err := parseGroupTerm(schema, name)
	if err != nil {
		return err
	}
	repeated := slices.ContainsFunc(g.By, func(t GroupTerm) bool {
		same := t.Field == term.Field && t.Unit == term.Unit && t.Width == term.Width
		return same
	})
	if repeated {
		return nil
	}
	if len(g.By) == MaxGroupTerms {
		err = groupingError(ParamGroupBy, fmt.Sprintf("group_by takes at most %d terms", MaxGroupTerms))
		return err
	}
	g.By = append(g.By, term)
	return nil
}

func groupingError(param, msg string) *quarryerr.Error {
	paramError := quarryerr.NewError(quarryerr.CodeInvalidListParam, msg, quarryerr.WithParameter(param))
	return paramError
}

// splitQualified splits name at its last colon into a field and what
// qualifies it; a name that is a field of s is a field alone.
func (s *ResourceSchema) splitQualified(name string) (string, string, bool) {
	_, whole := s.Fields[name]
	if whole {
		return name, "", false
	}
	i := strings.LastIndexByte(name, ':')
	if i < 0 {
		return name, "", false
	}
	field, qualifier := name[:i], name[i+1:]
	return field, qualifier, true
}

func parseGroupTerm(schema *ResourceSchema, name string) (GroupTerm, error) {
	fieldName, qualifier, qualified := schema.splitQualified(name)
	f, ok := schema.Fields[fieldName]
	if !ok || !f.Groupable {
		message := fmt.Sprintf("group field '%s' does not exist or is not groupable", fieldName) + schema.withheldReason(fieldName)
		err := quarryerr.NewError(quarryerr.CodeUnknownField, message, quarryerr.WithField(fieldName))
		return GroupTerm{}, err
	}
	term := GroupTerm{Name: name, Field: fieldName}
	if !qualified {
		return term, nil
	}
	switch f.DataType {
	case core.FieldTypeDate, core.FieldTypeTimestamp:
		unit := TimeUnit(qualifier)
		known := slices.Contains([]TimeUnit{UnitHour, UnitDay, UnitWeek, UnitMonth, UnitQuarter, UnitYear}, unit)
		if !known || (unit == UnitHour && f.DataType == core.FieldTypeDate) {
			err := groupingError(ParamGroupBy, fmt.Sprintf("group_by %s: a %s buckets by day, week, month, quarter or year, and a timestamp by hour too", name, f.DataType))
			return GroupTerm{}, err
		}
		term.Unit = unit
		return term, nil
	case core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal:
		width, err := core.DecimalText(qualifier)
		if err != nil || width == "0" || strings.HasPrefix(width, "-") {
			err = groupingError(ParamGroupBy, fmt.Sprintf("group_by %s: a number's bucket width is a positive decimal", name))
			return GroupTerm{}, err
		}
		term.Width = width
		return term, nil
	}
	err := groupingError(ParamGroupBy, fmt.Sprintf("group_by %s: %s values have no buckets", name, f.DataType))
	return GroupTerm{}, err
}

func parseAggregate(schema *ResourceSchema, name string) (Aggregate, error) {
	i := strings.LastIndexByte(name, ':')
	if i < 0 {
		err := groupingError(ParamAggregate, fmt.Sprintf("aggregate %s: want field:function, such as price:sum", name))
		return Aggregate{}, err
	}
	fieldName, fn := name[:i], AggregateFunc(name[i+1:])
	f, ok := schema.Fields[fieldName]
	if !ok || f.Aggregates == nil {
		message := fmt.Sprintf("aggregate field '%s' does not exist or is not aggregatable", fieldName) + schema.withheldReason(fieldName)
		err := quarryerr.NewError(quarryerr.CodeUnknownField, message, quarryerr.WithField(fieldName))
		return Aggregate{}, err
	}
	if !slices.Contains(f.Aggregates, fn) {
		err := groupingError(ParamAggregate, fmt.Sprintf("aggregate %s: %s takes %s", name, fieldName, joinFuncs(f.Aggregates)))
		return Aggregate{}, err
	}
	aggregate := Aggregate{Name: name, Field: fieldName, Func: fn}
	return aggregate, nil
}

func joinFuncs(funcs []AggregateFunc) string {
	names := make([]string, len(funcs))
	for i, fn := range funcs {
		names[i] = string(fn)
	}
	joined := strings.Join(names, ", ")
	return joined
}

// parseSort reads one group_sort name: count, or an aggregate or a term g
// computes, '-' for descending.
func (g *Grouping) parseSort(name string) (GroupSort, error) {
	bare, desc := strings.CutPrefix(name, "-")
	isAggregate := slices.ContainsFunc(g.Aggregates, func(a Aggregate) bool {
		named := a.Name == bare
		return named
	})
	isTerm := slices.ContainsFunc(g.By, func(t GroupTerm) bool {
		named := t.Name == bare
		return named
	})
	if bare != SortCount && !isAggregate && !isTerm {
		err := groupingError(ParamGroupSort, fmt.Sprintf("group_sort %s: want count, or a group_by or aggregate name of the request", bare))
		return GroupSort{}, err
	}
	sort := GroupSort{Name: bare, Desc: desc}
	return sort, nil
}

// CheckGroupingCost refuses a grouping that, with the filter ast it runs
// under, costs more than config's MaxCost: each term and aggregate costs one
// beside the filter's conditions. An aggregate reads every matched row
// whatever index its field has, so none weighs more than another.
func CheckGroupingCost(g *Grouping, ast *FilterNode, config *core.ParserConfig) error {
	if g == nil {
		return nil
	}
	limit := config.Effective().MaxCost
	cost := estimateCost(ast, &defaultCostFactors) + len(g.By) + len(g.Aggregates)
	if cost > limit {
		err := quarryerr.NewError(quarryerr.CodeQueryTooExpensive, fmt.Sprintf("query cost %d, its groups and aggregates included, exceeds maximum %d", cost, limit))
		return err
	}
	return nil
}
