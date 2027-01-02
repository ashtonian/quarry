package filtersql

import (
	"slices"
	"strconv"
	"strings"
)

// cockroachPairs reads each owner's first pairs.
//
// An owner's pairs are read by a correlated ARRAY, which keeps the limit inside
// the owner's own read. CockroachDB turns a LATERAL limit into a window over
// every pair, and a limit over all the owners' pairs still fetches each owner's
// whole range. The array is an apply join, which plans its query again for each
// owner: cheap for one table, and most of the statement's time where the query
// joins the target rows. So a relation with a target table lists its pairs by
// owner and joins their rows once (cockroachLists). Tuples keep each column's
// SQL type.
func cockroachPairs(d cockroachDialect, r *pairRead, expand bool) (string, error) {
	owners, err := pgOwners(d, r)
	if err != nil {
		return "", err
	}
	p := r.pairs
	include := p.names.include + "."
	var body string
	var keys []relatedKey
	if expand {
		body, keys, err = pgExpandPairs(p, r.table, owners.operands)
	} else {
		body, err = p.body(p.names.junction, owners.operands, true)
		keys = p.keys(p.names.junction)
	}
	if err != nil {
		return "", err
	}
	limit := r.limit
	if expand {
		limit++
	}
	ownerRow, err := p.ownerRow(owners.values)
	if err != nil {
		return "", err
	}
	read := cockroachRead{d: d, pairs: p, owners: owners, ownerRow: ownerRow, limit: strconv.Itoa(limit),
		ownerColumns: includeColumns(ownerColumn, len(owners.values)), names: slices.Clone(p.passed)}
	if expand {
		for _, column := range r.columns {
			read.terms = append(read.terms, column.Term)
			read.names = append(read.names, column.Name)
		}
	}
	ownersName := d.QuoteIdent(p.names.owners)
	ctes := []string{ownersName + " AS MATERIALIZED (SELECT * FROM " + owners.from + ")"}
	ranked, err := read.perOwner(ownersName, body, keys)
	if err != nil {
		return "", err
	}
	if p.field.Relation.TargetTable != "" {
		var lists []string
		lists, err = read.lists(r.table)
		if err != nil {
			return "", err
		}
		ctes = append(ctes, lists...)
		short := d.QuoteIdent(p.names.short)
		ranked, err = read.perOwner(short+" AS "+ownersName, body, keys)
		if err != nil {
			return "", err
		}
		ranked = read.whole() + " UNION ALL " + ranked
	}
	owners.values = prefixed(include, read.ownerColumns)
	selected := []string{includeText(d, owners.texts(d)), p.text(prefixed(include, p.texts))}
	order := owners.order(d, owners.values)
	if expand {
		more := "(" + include + rankColumn + " = " + strconv.Itoa(r.limit) + " AND " + include + sizeColumn + " > " + strconv.Itoa(r.limit) + ")"
		selected = append(selected, more)
		for _, column := range r.columns {
			selected = append(selected, include+d.QuoteIdent(column.Name))
		}
	} else if r.table != "" {
		order = append(order, include+rankColumn+" > "+strconv.Itoa(r.limit-1))
	}
	if p.field.Relation.TargetTable != "" {
		order = append(order, p.keyOrder(include)...)
	} else {
		order = append(order, prefixed(include, p.orders)...)
	}
	query := "WITH " + strings.Join(ctes, ", ") + " SELECT " + strings.Join(selected, ", ") + " FROM (" + ranked + ") " + p.names.include
	if expand {
		query += " WHERE " + include + rankColumn + " <= " + strconv.Itoa(r.limit)
	}
	query += " ORDER BY " + strings.Join(order, ", ")
	return query, nil
}

// The columns cockroachPairs computes beside ownerColumn and rankColumn: an
// owner's pairs as an array, how many pairs were read of it, and the tenant of
// a row tenant's owner row.
const (
	listColumn   = ComputedColumnPrefix + "rows"
	sizeColumn   = ComputedColumnPrefix + "size"
	tenantColumn = ComputedColumnPrefix + "tenant"
)

// cockroachRead renders the reads of cockroachPairs. Each selects an owner's
// key columns, names, the pair's rank in its owner and the owner's size.
type cockroachRead struct {
	d     cockroachDialect
	pairs ownerPairs
	// owners are the owners' rows, whose key is named ownerColumns, and
	// ownerRow joins a row tenant's owner row to them.
	owners       ownerRows
	ownerColumns []string
	ownerRow     string
	// terms are an expansion's columns, and names those of every column a pair
	// is read with: the pair's own, then terms'.
	terms, names []string
	limit        string
}

// ownerKey selects the owners' key under ownerColumns.
func (r cockroachRead) ownerKey() []string {
	out := make([]string, len(r.owners.values))
	for i, value := range r.owners.values {
		out[i] = value + " AS " + r.ownerColumns[i]
	}
	return out
}

// tuples is an array of the first rows of one owner's query, in orders' order,
// each a tuple of names.
func (r cockroachRead) tuples(query string, names, orders []string) string {
	first := r.d.QuoteIdent(r.pairs.names.first)
	packed := make([]string, len(names))
	for i, name := range names {
		packed[i] = first + "." + r.d.QuoteIdent(name)
	}
	tuples := "ARRAY(SELECT ROW(" + strings.Join(packed, ", ") + ") FROM (" + query + " ORDER BY " + strings.Join(orders, ", ") + " LIMIT " + r.limit + ") " + first +
		" ORDER BY " + strings.Join(prefixed(first+".", orders), ", ") + ")"
	return tuples
}

// perOwner reads the pairs of each owner from selects, body the FROM and WHERE
// of one owner's and keys their related keys there.
func (r cockroachRead) perOwner(from, body string, keys []relatedKey) (string, error) {
	p := r.pairs
	columns, err := p.columnsOf(keys)
	if err != nil {
		return "", err
	}
	columns = append(columns, r.terms...)
	query := "SELECT DISTINCT ON (" + strings.Join(p.orders, ", ") + ") " + strings.Join(columns, ", ") + body
	kept := r.d.QuoteIdent(p.names.kept)
	list := kept + "." + listColumn
	read := prefixed(kept+".", r.ownerColumns)
	for i, name := range r.names {
		read = append(read, "("+p.names.each+".entry).@"+strconv.Itoa(i+1)+" AS "+r.d.QuoteIdent(name))
	}
	read = append(read, p.names.each+".position AS "+rankColumn, "cardinality("+list+") AS "+sizeColumn)
	lists := append(r.ownerKey(), r.tuples(query, r.names, p.orders)+" AS "+listColumn)
	perOwner := "SELECT " + strings.Join(read, ", ") + " FROM (SELECT " + strings.Join(lists, ", ") + " FROM " + from + r.ownerRow + ") " + kept +
		" CROSS JOIN LATERAL unnest(" + list + ") WITH ORDINALITY AS " + p.names.each + "(entry, position)"
	return perOwner, nil
}

// lists are the CTEs that read the pairs of a relation with a target table:
// each owner's first pairs in the junction; the rows of table they name, joined
// as one set and ranked; and the owners that set leaves short, whose list was
// cut at the limit and lost pairs whose rows the request cannot read, or that
// name one row twice. Only those may have more pairs to answer with.
func (r cockroachRead) lists(table string) ([]string, error) {
	p, d := r.pairs, r.d
	junction, err := p.junctionBody(r.owners.operands)
	if err != nil {
		return nil, err
	}
	pairs := includeColumns(pairColumn, len(p.field.Relation.TargetColumns))
	orders := make([]string, len(pairs))
	listed := make([]string, 0, 2*len(pairs))
	entry := make([]string, len(pairs))
	for i, k := range p.keys(p.names.junction) {
		var order string
		order, err = d.pairOrder(k.source, k.order, k.t)
		if err != nil {
			return nil, err
		}
		orders[i] = pairs[i] + "_o"
		listed = append(listed, k.source.Expr+" AS "+pairs[i], order+" AS "+orders[i])
		entry[i] = "(" + p.names.each + ".entry).@" + strconv.Itoa(i+1) + " AS " + pairs[i]
	}
	query := "SELECT DISTINCT ON (" + strings.Join(orders, ", ") + ") " + strings.Join(listed, ", ") + junction
	lists := append(r.ownerKey(), r.tuples(query, pairs, orders)+" AS "+listColumn)
	owners := d.QuoteIdent(p.names.owners)
	// An expansion's terms may name a column without its table, so the owner's
	// row, whose table may have one of that name, is not joined beside them.
	scope := p.relationScope()
	if scope.row.column != "" {
		lists = append(lists, scope.row.expr+" AS "+tenantColumn)
		scope.row.expr = owners + "." + tenantColumn
	}

	// CockroachDB cannot tell how few keys the lists hold, and would read a
	// small table whole.
	join, keys, err := p.targetJoin(table, "@{AVOID_FULL_SCAN}", scope)
	if err != nil {
		return nil, err
	}
	columns, err := p.columnsOf(keys)
	if err != nil {
		return nil, err
	}
	distinct := append(slices.Clone(r.owners.values), p.orders...)
	read := append(r.ownerKey(), columns...)
	read = append(read, r.terms...)
	rows := "SELECT DISTINCT ON (" + strings.Join(distinct, ", ") + ") " + strings.Join(read, ", ") +
		" FROM " + d.QuoteIdent(p.names.lists) + " AS " + owners +
		" CROSS JOIN LATERAL (SELECT " + strings.Join(entry, ", ") + " FROM unnest(" + owners + "." + listColumn + ") AS " + p.names.each + "(entry)) " + p.names.junction + join
	partition := "PARTITION BY " + strings.Join(r.ownerColumns, ", ")
	ranked := "SELECT *, ROW_NUMBER() OVER (" + partition + " ORDER BY " + strings.Join(p.orders, ", ") + ") AS " + rankColumn +
		", count(*) OVER (" + partition + ") AS " + sizeColumn + " FROM (" + rows + ") " + d.QuoteIdent(p.names.kept)

	set := d.QuoteIdent(p.names.set)
	full := "SELECT 1 FROM " + set + " WHERE " + r.sameOwner(set, owners) + " AND " + set + "." + rankColumn + " = " + r.limit
	short := "SELECT " + strings.Join(r.owners.values, ", ") + " FROM " + d.QuoteIdent(p.names.lists) + " AS " + owners +
		" WHERE cardinality(" + owners + "." + listColumn + ") = " + r.limit + " AND NOT EXISTS (" + full + ")"
	ctes := []string{
		d.QuoteIdent(p.names.lists) + " AS MATERIALIZED (SELECT " + strings.Join(lists, ", ") + " FROM " + owners + r.ownerRow + ")",
		set + " AS MATERIALIZED (" + ranked + ")",
		d.QuoteIdent(p.names.short) + " AS MATERIALIZED (" + short + ")",
	}
	return ctes, nil
}

// whole reads the set's pairs of every owner it does not leave short.
func (r cockroachRead) whole() string {
	set, short := r.d.QuoteIdent(r.pairs.names.set), r.d.QuoteIdent(r.pairs.names.short)
	columns := prefixed(set+".", r.ownerColumns)
	for _, name := range r.names {
		columns = append(columns, set+"."+r.d.QuoteIdent(name))
	}
	columns = append(columns, set+"."+rankColumn, set+"."+sizeColumn)
	whole := "SELECT " + strings.Join(columns, ", ") + " FROM " + set +
		" WHERE NOT EXISTS (SELECT 1 FROM " + short + " WHERE " + r.sameOwner(set, short) + ")"
	return whole
}

// sameOwner compares the owner of a's row with b's.
func (r cockroachRead) sameOwner(a, b string) string {
	terms := make([]string, len(r.ownerColumns))
	for i, c := range r.ownerColumns {
		terms[i] = a + "." + c + " = " + b + "." + c
	}
	same := strings.Join(terms, " AND ")
	return same
}
