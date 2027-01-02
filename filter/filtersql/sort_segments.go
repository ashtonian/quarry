package filtersql

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// classKind is which of a sort key's values a class holds (keyClass).
type classKind uint8

const (
	// classValues are the values an index orders as the walk does.
	classValues classKind = iota
	// classNaN is a float's or decimal's NaN, which the walk orders after
	// +Infinity.
	classNaN
	// classNull is NULL, which the walk orders greatest.
	classNull
)

// keyClass is one class of a sort key's values (Dialect.sortClasses): the
// rows where holds, which an index orders as the walk does.
type keyClass struct {
	kind  classKind
	where string
}

// pageSegment is part of a page's candidate rows: those where holds, which one
// index reads in the walk's order, as orderBy orders them.
type pageSegment struct {
	where   []string
	orderBy string
}

// pageSegments are the segments the page of table's rows by keys, past the
// boundary b when it is not nil, is read as on d, where each of where's
// conditions holds (the filter and search). They share no row, and the page is
// the first of their rows in the walk's order, so it is among the first page
// of each. It is nil for a page one index order serves, and for one that
// passes maxSortSegments or orders by another table's column: the statement
// reads the rows its predicate holds.
//
// A dialect whose indexes order a key's classes apart from the walk reads a
// segment for each of them (splitSort), the first page too. On the others one
// index order serves a first page, a nullable key's NULLs included, and a page
// past a cursor reads a segment for each range its seek is (seekRanges), where
// the planner does not itself read the ranges as the index's spans
// (Dialect.spansRanges).
func pageSegments(d Dialect, table string, keys []filter.CursorKey, where []string, reverse bool, b *seekBounds) ([]pageSegment, error) {
	split := splitSort(d, table, keys)
	if split != nil {
		segments, err := split.pageSegments(where, reverse, b)
		return segments, err
	}
	if b == nil || d.spansRanges() {
		return nil, nil
	}
	elsewhere := func(k filter.CursorKey) bool {
		joined := k.Table != "" && k.Table != table
		return joined
	}
	if slices.ContainsFunc(keys, elsewhere) {
		return nil, nil
	}
	ranges := seekRanges(d, keys, reverse, *b)
	if len(ranges) < 2 || len(ranges) > maxSortSegments {
		return nil, nil
	}
	// Every segment is ordered by every key, one the range holds one value of
	// too: PostgreSQL does not take a key that IS NULL for a constant, and by
	// the others alone it would walk another index, filtering.
	orderBy := OrderByKeys(d, keys, reverse)
	segments := make([]pageSegment, len(ranges))
	for i, r := range ranges {
		segments[i] = pageSegment{where: append(slices.Clone(where), r), orderBy: orderBy}
	}
	return segments, nil
}

// segmentSource is the first limit rows of each segment as what a statement
// reads in place of table, under its name: terms of each row, which the
// database reads only as far as the statement does.
func segmentSource(d Dialect, table string, terms []string, segments []pageSegment, limit int) string {
	name := d.QuoteIdent(table)
	selected := strings.Join(terms, ", ")
	arms := make([]string, len(segments))
	for i, segment := range segments {
		rows := "SELECT " + selected + " FROM " + name + " WHERE " + strings.Join(segment.where, " AND ")
		if segment.orderBy != "" {
			rows += " " + segment.orderBy
		}
		// SQLite takes an ORDER BY or a LIMIT in an arm of a UNION ALL only
		// in a subquery of it.
		arms[i] = "SELECT * FROM (" + rows + " LIMIT " + strconv.Itoa(limit) + ") AS segment__"
	}
	source := "(" + strings.Join(arms, " UNION ALL ") + ") AS " + name
	return source
}

// segmentRowKeys are keys as a statement reads them of the rows of table's
// segments (segmentSource), and the terms the segments select for those that
// are not columns of table: a key read through an expression is a term of its
// own, since the expression may read what the table alone has, a system column
// or its row.
func segmentRowKeys(d Dialect, table string, keys []filter.CursorKey) ([]filter.CursorKey, []string) {
	rowKeys := slices.Clone(keys)
	var terms []string
	for i, k := range keys {
		if k.Expr == "" {
			continue
		}
		// A table key the sort also orders by is the same term.
		same := func(other filter.CursorKey) bool {
			ok := other.Expr == k.Expr
			return ok
		}
		first := slices.IndexFunc(keys, same)
		name := ComputedColumnPrefix + "key" + strconv.Itoa(first)
		if first == i {
			terms = append(terms, k.Expr+" AS "+d.QuoteIdent(name))
		}
		rowKeys[i].Expr = qualified(d, table, name)
		if k.Path != nil {
			path := *k.Path
			path.Expr = rowKeys[i].Expr
			rowKeys[i].Path = &path
		}
	}
	return rowKeys, terms
}

// segmentRows reads the first limit rows of each segment in place of table,
// whole and in the walk's order: what follows the SELECT list of a statement
// that reads table's columns, but for its LIMIT.
func segmentRows(d Dialect, table string, keys []filter.CursorKey, segments []pageSegment, reverse bool, limit int) string {
	rowKeys, terms := segmentRowKeys(d, table, keys)
	terms = append([]string{"*"}, terms...)
	rows := "FROM " + segmentSource(d, table, terms, segments, limit)
	orderBy := OrderByKeys(d, rowKeys, reverse)
	if orderBy != "" {
		rows += " " + orderBy
	}
	return rows
}

// segmentMembers holds the rows whose table key pk is among the first limit
// of the segments' rows in the walk's order: the page's candidates, for a
// statement that reads table itself.
func segmentMembers(d Dialect, table string, keys, pk []filter.CursorKey, segments []pageSegment, reverse bool, limit int) string {
	read := slices.Concat(keys, pk)
	rowKeys, terms := segmentRowKeys(d, table, read)
	for _, k := range read {
		if k.Expr != "" {
			continue
		}
		column := columnSQL(d, k.Table, k.Column, "")
		if !slices.Contains(terms, column) {
			terms = append(terms, column)
		}
	}
	source := segmentSource(d, table, terms, segments, limit)

	stored, selected := make([]string, len(pk)), make([]string, len(pk))
	for i, k := range pk {
		stored[i] = keySQL(k, d)
		selected[i] = keySQL(rowKeys[len(keys)+i], d)
	}
	key := strings.Join(stored, ", ")
	if len(pk) > 1 {
		key = "(" + key + ")"
	}
	members := key + " IN (SELECT " + strings.Join(selected, ", ") + " FROM " + source
	orderBy := OrderByKeys(d, rowKeys[:len(keys)], reverse)
	if orderBy != "" {
		members += " " + orderBy
	}
	members += " LIMIT " + strconv.Itoa(limit) + ")"
	return members
}

// maxSortSegments bounds the segments one page reads. Each reads up to a
// page of rows, so it bounds the pages of rows a page reads: two keys of
// three classes each, a nullable float and a nullable decimal, reach it. A
// sort of more classes reads every row its filter selects and sorts them, and
// a seek of more ranges walks the index from its leading bound.
const maxSortSegments = 9

// sortSplit is a page read as segments, on a dialect whose indexes order a
// key's classes apart from the walk (Dialect.sortClasses): one segment per
// combination of the keys' classes, each the rows of its classes in index
// order.
type sortSplit struct {
	d    Dialect
	keys []filter.CursorKey
	// classes are each key's classes, nil for a key one index order serves.
	classes [][]keyClass
	// segments are, per segment, each key's class index in classes, -1
	// for a key not split.
	segments [][]int
}

// splitSort is how a list of table's rows by keys reads its page on d as
// segments, or nil when it reads none: d splits no key, a key is no column of
// table an index holds (an expression, a document member), or the combinations
// pass maxSortSegments.
func splitSort(d Dialect, table string, keys []filter.CursorKey) *sortSplit {
	// The keys' classes come first: most keys have none, on every dialect but
	// one, and the columns are rendered for a sort that is split alone.
	var classes [][]keyClass
	count := 1
	for i, k := range keys {
		of := d.sortClasses(k)
		if len(of) == 0 {
			continue
		}
		count *= len(of)
		if count > maxSortSegments {
			return nil
		}
		if classes == nil {
			classes = make([][]keyClass, len(keys))
		}
		classes[i] = of
	}
	if count == 1 {
		return nil
	}
	unindexed := func(k filter.CursorKey) bool {
		unheld := !tableColumn(d, table, k)
		return unheld
	}
	if slices.ContainsFunc(keys, unindexed) {
		return nil
	}
	s := &sortSplit{d: d, keys: keys, classes: classes, segments: [][]int{nil}}
	for _, of := range classes {
		if len(of) == 0 {
			s.extend(-1)
			continue
		}
		s.extend(len(of))
	}
	return s
}

// tableColumn reports whether k reads a column of table as an index holds
// it.
func tableColumn(d Dialect, table string, k filter.CursorKey) bool {
	if k.Expr != "" || k.Path != nil || (k.Table != "" && k.Table != table) {
		return false
	}
	ok := keyValue(d, k) == keySQL(k, d)
	return ok
}

// extend appends a key to every segment: unsplit for n < 0, else each of
// its n classes in turn, a segment for each.
func (s *sortSplit) extend(n int) {
	if n < 0 {
		for i := range s.segments {
			s.segments[i] = append(s.segments[i], -1)
		}
		return
	}
	segments := make([][]int, 0, len(s.segments)*n)
	for _, seg := range s.segments {
		for c := range n {
			segments = append(segments, append(slices.Clone(seg), c))
		}
	}
	s.segments = segments
}

// pageSegments are the page's segments (pageSegment): of each segment, the
// rows where holds (the filter and search), of its classes and, after a
// cursor, past its boundary b. A segment none of whose rows follows the
// boundary is left out. A boundary value of no class of its key (seek) is
// refused.
func (s *sortSplit) pageSegments(where []string, reverse bool, b *seekBounds) ([]pageSegment, error) {
	segments := make([]pageSegment, 0, len(s.segments))
	for _, seg := range s.segments {
		parts := slices.Clone(where)
		for i, c := range seg {
			if c >= 0 {
				parts = append(parts, s.classes[i][c].where)
			}
		}
		if b != nil {
			seek, follows, err := s.seek(seg, reverse, b)
			if err != nil {
				return nil, err
			}
			if !follows {
				continue
			}
			if seek != "" {
				parts = append(parts, seek)
			}
		}
		segment := pageSegment{where: parts, orderBy: s.orderBy(seg, reverse)}
		segments = append(segments, segment)
	}
	return segments, nil
}

// orderBy is a segment's ORDER BY: each key by its values' order, which
// the segment's classes leave an index to serve, but a key the segment
// holds one value of (NaN, NULL). It is "" when the segment holds one
// value of every key, so one row at most: a float or decimal key's NaN.
func (s *sortSplit) orderBy(seg []int, reverse bool) string {
	terms := make([]string, 0, len(s.keys))
	for i, k := range s.keys {
		if seg[i] >= 0 && s.classes[i][seg[i]].kind != classValues {
			continue
		}
		direction := " ASC"
		sortDirection := effectiveDirection(k, reverse)
		if sortDirection == filter.SortDesc {
			direction = " DESC"
		}
		terms = append(terms, valueOrder(s.d, k)+direction)
	}
	if len(terms) == 0 {
		return ""
	}
	orderBy := "ORDER BY " + strings.Join(terms, ", ")
	return orderBy
}

// seek renders a segment's rows past the boundary b. The keys compare as
// the walk orders them, which the segment's classes make an index's order,
// up to the first key whose class in the segment is not the boundary's:
// the segment's rows hold that key's values all after the boundary's, so
// its rows whose earlier keys equal the boundary's follow it, or all
// before, so those do not. A key the segment holds one value of compares
// equal. follows is false when no row of the segment is past the
// boundary, and the predicate is "" when every row is. A boundary value of
// no class of its key, which filter.ValidateCursor refuses, has no place in the
// walk and is refused here too.
func (s *sortSplit) seek(seg []int, reverse bool, b *seekBounds) (predicate string, follows bool, err error) {
	d := s.d
	var exprs, bounds []string
	var directions []filter.SortDirection
	strict := true
	for i, k := range s.keys {
		direction := effectiveDirection(k, reverse)
		c := seg[i]
		if c >= 0 {
			at, classed := s.classOf(i, b.values[i])
			if !classed {
				err = quarryerr.NewError(quarryerr.CodeInvalidCursor, fmt.Sprintf("invalid cursor value for field %q", k.Name),
					quarryerr.WithCause(errors.New("no class of the sort holds it")))
				return "", false, err
			}
			if at != c {
				after := c > at
				if direction == filter.SortDesc {
					after = c < at
				}
				strict = !after
				break
			}
			if s.classes[i][c].kind != classValues {
				continue
			}
		}
		expr, bound := valueOrder(d, k), b.bounds[i]
		if codePointKey(k) {
			expr, bound = d.codePointPair(keyColumn(k), keyValue(d, k), bound)
		}
		exprs, bounds, directions = append(exprs, expr), append(bounds, bound), append(directions, direction)
	}
	if len(exprs) == 0 {
		follows = !strict
		return "", follows, nil
	}
	predicate = compareRows(exprs, bounds, directions, strict)
	return predicate, true, nil
}

// classOf is the index among key i's classes of the class holding v, the
// boundary's value of the key; classed is false when none does: a NULL of
// a key that is not nullable.
func (s *sortSplit) classOf(i int, v any) (at int, classed bool) {
	kind := classValues
	switch {
	case v == nil:
		kind = classNull
	case corevalue.IsNaN(s.keys[i].DataType, v):
		kind = classNaN
	}
	at = slices.IndexFunc(s.classes[i], func(c keyClass) bool {
		ok := c.kind == kind
		return ok
	})
	classed = at >= 0
	return at, classed
}

// compareRows renders exprs after bounds lexicographically, each in its
// direction, or at them too unless strict: a row-value comparison when the
// directions agree, which an index on the expressions seeks, else its
// expansion.
func compareRows(exprs, bounds []string, directions []filter.SortDirection, strict bool) string {
	op := func(direction filter.SortDirection, strict bool) string {
		switch {
		case direction == filter.SortAsc && strict:
			return " > "
		case direction == filter.SortAsc:
			return " >= "
		case strict:
			return " < "
		}
		return " <= "
	}
	if !slices.ContainsFunc(directions, func(d filter.SortDirection) bool {
		ok := d != directions[0]
		return ok
	}) {
		if len(exprs) == 1 {
			rows := exprs[0] + op(directions[0], strict) + bounds[0]
			return rows
		}
		rows := "(" + strings.Join(exprs, ", ") + ")" + op(directions[0], strict) + "(" + strings.Join(bounds, ", ") + ")"
		return rows
	}
	branches := make([]string, 0, len(exprs)+1)
	for i := range exprs {
		terms := make([]string, 0, i+1)
		for j := range i {
			terms = append(terms, exprs[j]+" = "+bounds[j])
		}
		terms = append(terms, exprs[i]+op(directions[i], true)+bounds[i])
		branches = append(branches, "("+strings.Join(terms, " AND ")+")")
	}
	if !strict {
		equal := make([]string, len(exprs))
		for i := range exprs {
			equal[i] = exprs[i] + " = " + bounds[i]
		}
		branches = append(branches, "("+strings.Join(equal, " AND ")+")")
	}
	rows := "(" + strings.Join(branches, " OR ") + ")"
	return rows
}
