package filtersql

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/decimals"
)

// averagePlaces is the digits after the point an average keeps.
const averagePlaces = 16

// GroupQuery is the statement that groups a list's matched population
// (ListGroups): its SQL, its arguments and how its rows read.
type GroupQuery struct {
	SQL  string
	Args []any

	terms      []groupColumn
	aggregates []aggregateColumns
	limit      int
	// maxRows is the most matched rows the groups aggregate, 0 for every one
	// (ListMaxAggregatedRows). Bounded, the statement's last column is the
	// rows it read.
	maxRows int64
}

// groupColumn is one term's key column: its name in the answer, and
// whether its text is a number's, read canonically.
type groupColumn struct {
	name   string
	number bool
}

// aggregateColumns are the columns one aggregate reads: a count, a value's
// text, or for an average the sum's text and the count.
type aggregateColumns struct {
	name   string
	fn     filter.AggregateFunc
	number bool
}

// CheckGroups refuses each groupable or aggregatable field of schema whose
// values d does not key or add as the other dialects do, naming the field,
// wrapping ErrUnsupportedDialect: a resource checks its schema when it is
// built, so a provider's refusal comes before any request.
func CheckGroups(schema *filter.ResourceSchema, d Dialect) error {
	var errs []error
	for _, name := range corebase.SortedKeys(schema.Fields) {
		f := schema.Fields[name]
		if f.Groupable || f.Aggregates != nil {
			errs = append(errs, checkDialectGroup(d, name, f))
		}
	}
	err := errors.Join(errs...)
	return err
}

// checkDialectGroup refuses grouping or aggregating field name where d does
// not read its values as the other dialects do, which is where it keys no
// terms facet of them.
func checkDialectGroup(d Dialect, name string, f *filter.FieldSchema) error {
	err := d.checkTermsFacet(f)
	if err != nil {
		err = fmt.Errorf("group or aggregate %s: %w", name, err)
		return err
	}
	return nil
}

// groupBuilder renders a group statement: the matched rows project each
// term's key and each aggregated value, the middle select groups them, and
// the outer one orders the groups and keeps the first.
type groupBuilder struct {
	d      Dialect
	schema *filter.ResourceSchema
	st     *buildState

	rows, groups []string // select lists
	grouped      []string // GROUP BY
	// columns are the outer select list, named apart from the columns it
	// selects, which ORDER BY names: a bare name there is an output's first.
	columns []string
	// values are the aliases of the projected aggregate inputs, by expression;
	// computed those of the group's aggregates.
	values   map[string]string
	computed map[string]string
	// order is what orders the groups by each name a request may sort by.
	order map[string]groupOrder
}

// groupOrder orders groups by expr, those where null is NULL last.
type groupOrder struct{ null, expr string }

// buildGroupQuery renders g over the rows of schema's table that where,
// numbering its placeholders from 1 over args, selects: at most maxRows of
// them and one more, or every one where maxRows is 0.
func buildGroupQuery(schema *filter.ResourceSchema, d Dialect, where string, args []any, g *filter.Grouping, maxRows int64) (*GroupQuery, error) {
	b := &groupBuilder{
		d: d, schema: schema, st: &buildState{paramIndex: len(args), args: slices.Clone(args)},
		values: map[string]string{}, computed: map[string]string{}, order: map[string]groupOrder{},
	}
	query := &GroupQuery{limit: g.Limit, maxRows: maxRows}
	for i, term := range g.By {
		column, err := b.term(i, term)
		if err != nil {
			return nil, err
		}
		query.terms = append(query.terms, column)
	}
	b.groups = append(b.groups, "COUNT(*) AS n")
	b.output("n")
	b.order[filter.SortCount] = groupOrder{expr: "n"}
	for _, aggregate := range g.Aggregates {
		columns, err := b.aggregate(aggregate)
		if err != nil {
			return nil, err
		}
		query.aggregates = append(query.aggregates, columns)
	}

	if maxRows > 0 {
		// Every group's rows, those of the groups past the limit included:
		// the window sums them before the outer select keeps the first.
		b.output("CAST(SUM(n) OVER () AS BIGINT)")
	}

	inner := "SELECT " + selectList(b.rows) + " FROM " + d.QuoteIdent(schema.Name) + " WHERE " + where + boundedRows(maxRows)
	middle := "SELECT " + strings.Join(b.groups, ", ") + " FROM (" + inner + ") AS " + ComputedColumnPrefix + "rows"
	if len(b.grouped) > 0 {
		middle += " GROUP BY " + strings.Join(b.grouped, ", ")
	}
	statement := "SELECT " + strings.Join(b.columns, ", ") + " FROM (" + middle + ") AS " + ComputedColumnPrefix + "groups"
	if len(g.By) > 0 {
		statement += " ORDER BY " + b.orderBy(g) + " LIMIT " + strconv.Itoa(g.Limit+1)
	}
	query.SQL, query.Args = statement, b.st.args
	return query, nil
}

// output selects expr in the outer select list.
func (b *groupBuilder) output(expr string) {
	b.columns = append(b.columns, expr+" AS c"+strconv.Itoa(len(b.columns)))
}

// selectList is columns, or a constant for a statement that projects none:
// a count alone reads no column.
func selectList(columns []string) string {
	if len(columns) == 0 {
		return "1 AS one"
	}
	list := strings.Join(columns, ", ")
	return list
}

// field is the schema's field name, reading a computed column as the filter
// does, refused where the dialect reads it unlike the others.
func (b *groupBuilder) field(name string) (*filter.FieldSchema, error) {
	f, ok := b.schema.Fields[name]
	if !ok {
		err := fmt.Errorf("group statement: %s has no field %s", b.schema.Name, name)
		return nil, err
	}
	f = columnExprs(b.schema.ComputedSQL()).field(f)
	err := checkDialectGroup(b.d, name, f)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// term projects and groups the i-th term's key.
func (b *groupBuilder) term(i int, term filter.GroupTerm) (groupColumn, error) {
	f, err := b.field(term.Field)
	if err != nil {
		return groupColumn{}, err
	}
	if !f.Groupable {
		err = fmt.Errorf("group statement: %s is not groupable", term.Field)
		return groupColumn{}, err
	}
	key := "k" + strconv.Itoa(i)
	column := groupColumn{name: term.Name}
	order := groupOrder{null: key, expr: b.d.CodePointOrder(key)}
	output := key
	switch {
	case term.Unit != "":
		b.rows = append(b.rows, b.d.timeBucket(f, term.Unit)+" AS "+key)
		output = b.d.timeBucketKey(f, key)
		order.expr = b.d.CodePointOrder("(" + output + ")")
	case term.Width != "":
		width := b.st.binder(b.d)(term.Width)
		bucket := b.d.numberBucket(b.d.exactNumber(f), width)
		b.rows = append(b.rows, bucket+" AS "+key)
		order.expr = b.d.decimalOrder(DecimalColumn(key))
		output = b.d.textKey(key)
		column.number = true
	default:
		grouped := groupingOf(f, b.d)
		if f.DataType == core.FieldTypeString {
			// Grouped by code point, as a relation facet's keys are: a column
			// collation that equates two texts must not merge their groups.
			grouped.row = b.d.CodePointOrder("(" + b.d.textKey(grouped.row) + ")")
		}
		b.rows = append(b.rows, grouped.row+" AS "+key)
		value := facetValueOrder(f, b.d)
		switch {
		case grouped.field != nil:
			output = grouped.key(key)
			order.expr = grouped.order(key)
			if order.expr == "" {
				order.expr = b.d.CodePointOrder("(" + output + ")")
			}
		case value != "":
			ordered := "o" + strconv.Itoa(i)
			b.rows = append(b.rows, value+" AS "+ordered)
			b.groups = append(b.groups, "MIN("+ordered+") AS "+ordered)
			order.expr = ordered
		}
	}
	b.groups = append(b.groups, key)
	b.grouped = append(b.grouped, key)
	b.output(output)
	b.order[term.Name] = order
	return column, nil
}

// value projects expr, what an aggregate reads of each row, once.
func (b *groupBuilder) value(expr string) string {
	alias, ok := b.values[expr]
	if ok {
		return alias
	}
	alias = "v" + strconv.Itoa(len(b.values))
	b.rows = append(b.rows, expr+" AS "+alias)
	b.values[expr] = alias
	return alias
}

// compute selects aggregate, once.
func (b *groupBuilder) compute(aggregate string) string {
	alias, ok := b.computed[aggregate]
	if ok {
		return alias
	}
	alias = "a" + strconv.Itoa(len(b.computed))
	b.groups = append(b.groups, aggregate+" AS "+alias)
	b.computed[aggregate] = alias
	return alias
}

// aggregate selects the columns aggregate a reads.
func (b *groupBuilder) aggregate(a filter.Aggregate) (aggregateColumns, error) {
	f, err := b.field(a.Field)
	if err != nil {
		return aggregateColumns{}, err
	}
	if !slices.Contains(f.Aggregates, a.Func) {
		err = fmt.Errorf("group statement: %s takes no %s", a.Field, a.Func)
		return aggregateColumns{}, err
	}
	number := f.DataType == core.FieldTypeInt || f.DataType == core.FieldTypeFloat || f.DataType == core.FieldTypeDecimal
	columns := aggregateColumns{name: a.Name, fn: a.Func, number: number}
	switch a.Func {
	case filter.AggregateCount:
		count := b.compute("COUNT(" + b.value(groupingOf(f, b.d).row) + ")")
		b.output(count)
		b.order[a.Name] = groupOrder{expr: count}
	case filter.AggregateAvg:
		value := b.value(b.d.exactNumber(f))
		sum := b.compute(b.d.aggregateNumbers(filter.AggregateSum, value))
		count := b.compute("COUNT(" + value + ")")
		b.output(b.d.textKey(sum))
		b.output(count)
		b.order[a.Name] = groupOrder{null: sum, expr: b.d.averageOrder(sum, count)}
	case filter.AggregateSum:
		sum := b.compute(b.d.aggregateNumbers(filter.AggregateSum, b.value(b.d.exactNumber(f))))
		b.output(b.d.textKey(sum))
		b.order[a.Name] = groupOrder{null: sum, expr: b.d.decimalOrder(DecimalColumn(sum))}
	default:
		b.extreme(a, f, number)
	}
	return columns, nil
}

// extreme selects f's least or greatest value: the values' own where the
// dialect compares them, and otherwise a number's exact one or a text's by
// code point, in which a date's and a timestamp's canonical text orders as its
// value.
func (b *groupBuilder) extreme(a filter.Aggregate, f *filter.FieldSchema, number bool) {
	fn := "MIN"
	if a.Func == filter.AggregateMax {
		fn = "MAX"
	}
	grouped := groupingOf(f, b.d)
	if grouped.field != nil {
		result := b.compute(fn + "(" + b.value(grouped.row) + ")")
		key := grouped.key(result)
		order := grouped.order(result)
		if order == "" {
			order = b.d.CodePointOrder("(" + key + ")")
		}
		b.output(key)
		b.order[a.Name] = groupOrder{null: result, expr: order}
		return
	}
	if number {
		result := b.compute(b.d.aggregateNumbers(a.Func, b.value(b.d.exactNumber(f))))
		b.output(b.d.textKey(result))
		b.order[a.Name] = groupOrder{null: result, expr: b.d.decimalOrder(DecimalColumn(result))}
		return
	}
	result := b.compute(fn + "(" + b.value(b.d.CodePointOrder("("+grouped.row+")")) + ")")
	b.output(result)
	b.order[a.Name] = groupOrder{null: result, expr: b.d.CodePointOrder(result)}
}

// orderBy orders the groups as g.Sort names, then by each term ascending,
// NULL last either way.
func (b *groupBuilder) orderBy(g *filter.Grouping) string {
	sorts := slices.Clone(g.Sort)
	for _, term := range g.By {
		named := slices.ContainsFunc(sorts, func(s filter.GroupSort) bool {
			same := s.Name == term.Name
			return same
		})
		if !named {
			sorts = append(sorts, filter.GroupSort{Name: term.Name})
		}
	}
	var parts []string
	for _, s := range sorts {
		order := b.order[s.Name]
		if order.null != "" {
			parts = append(parts, "("+order.null+" IS NULL)")
		}
		direction := ""
		if s.Desc {
			direction = " DESC"
		}
		parts = append(parts, order.expr+direction)
	}
	orderBy := strings.Join(parts, ", ")
	return orderBy
}

// Scan reads the statement's rows into the groups it answers. Groups over more
// rows than the list's bound (ListMaxAggregatedRows) are
// quarryerr.CodeQueryTooExpensive. The caller closes rows.
func (q *GroupQuery) Scan(rows Rows) (*filter.Groups, error) {
	groups := &filter.Groups{Items: []filter.Group{}}
	keys := make([]sql.NullString, len(q.terms))
	var count int64
	texts := make([]sql.NullString, len(q.aggregates))
	counts := make([]int64, len(q.aggregates))
	var dest []any
	for i := range keys {
		dest = append(dest, &keys[i])
	}
	dest = append(dest, &count)
	for i, a := range q.aggregates {
		switch a.fn {
		case filter.AggregateCount:
			dest = append(dest, &counts[i])
		case filter.AggregateAvg:
			dest = append(dest, &texts[i], &counts[i])
		default:
			dest = append(dest, &texts[i])
		}
	}
	var read int64
	if q.maxRows > 0 {
		dest = append(dest, &read)
	}
	for rows.Next() {
		err := rows.Scan(dest...)
		if err != nil {
			err = fmt.Errorf("scanning group row: %w", err)
			return nil, err
		}
		if read > q.maxRows {
			err = tooManyAggregated(q.parameter(), q.maxRows)
			return nil, err
		}
		if len(q.terms) > 0 && len(groups.Items) == q.limit {
			groups.Truncated = true
			continue
		}
		group, err := q.group(keys, count, texts, counts)
		if err != nil {
			return nil, err
		}
		groups.Items = append(groups.Items, group)
	}
	err := rows.Err()
	if err != nil {
		return nil, err
	}
	return groups, nil
}

// parameter is the list parameter that asks for the groups: group_by, or
// aggregate for a grouping of no terms.
func (q *GroupQuery) parameter() string {
	if len(q.terms) == 0 {
		return filter.ParamAggregate
	}
	return filter.ParamGroupBy
}

// group is one row's group.
func (q *GroupQuery) group(keys []sql.NullString, count int64, texts []sql.NullString, counts []int64) (filter.Group, error) {
	group := filter.Group{Key: make(map[string]*string, len(q.terms)), Count: count}
	for i, term := range q.terms {
		key, err := canonicalText(keys[i], term.number)
		if err != nil {
			err = fmt.Errorf("group key %s: %w", term.name, err)
			return filter.Group{}, err
		}
		group.Key[term.name] = key
	}
	if len(q.aggregates) > 0 {
		group.Values = make(map[string]*string, len(q.aggregates))
	}
	for i, a := range q.aggregates {
		value, err := a.value(texts[i], counts[i])
		if err != nil {
			err = fmt.Errorf("aggregate %s: %w", a.name, err)
			return filter.Group{}, err
		}
		group.Values[a.name] = value
	}
	return group, nil
}

// value is the aggregate's canonical text of a row's columns, nil where no
// row of the group holds a value.
func (a aggregateColumns) value(text sql.NullString, count int64) (*string, error) {
	switch a.fn {
	case filter.AggregateCount:
		counted := strconv.FormatInt(count, 10)
		answer := &counted
		return answer, nil
	case filter.AggregateAvg:
		sum, err := canonicalText(text, true)
		if err != nil || sum == nil {
			return nil, err
		}
		divisor := strconv.FormatInt(count, 10)
		average, err := decimals.DivPlaces(*sum, divisor, averagePlaces)
		if err != nil {
			return nil, err
		}
		answer := &average
		return answer, nil
	}
	value, err := canonicalText(text, a.number)
	return value, err
}

// canonicalText is text, a number's rewritten as its canonical decimal
// (core.DecimalText): a database writes trailing zeros and exponents.
func canonicalText(text sql.NullString, number bool) (*string, error) {
	if !text.Valid {
		return nil, nil
	}
	canonical := text.String
	if number {
		decimal, err := core.DecimalText(canonical)
		if err != nil {
			return nil, err
		}
		canonical = decimal
	}
	answer := &canonical
	return answer, nil
}
