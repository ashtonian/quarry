package filtersql

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
)

// PageRead is one statement that reads a page and the relations of its rows:
// the page's rows, then each relation's (WithPageOwners), in the order they
// were added. The page is read once, and its relations by the rows it gave, so
// that they wait for no round trip and no commit comes between the two.
//
// Every row holds a column that is NULL, the page's columns, and then each
// relation's, all but its own NULL. A row whose first column is not NULL comes
// before each relation's: the one before it has given its last, whatever then
// becomes of the next.
//
// PostgreSQL reads the parts one after another, as an Append of its plan does,
// and each in the order it was sorted in. CockroachDB promises no order but
// ORDER BY's, so there the rows of a part are numbered and the whole is sorted
// by part and number, which the numbers already are.
type PageRead struct {
	d       postgresFamily
	table   string
	page    string
	columns []string
	key     []string
	args    []any
	// limit is the parameter that holds how many of the page's rows own
	// relations: those past its size only tell that another page follows.
	limit     string
	relations []pageRelation
}

// pageRelation is a relation's rows, as a query of the page's.
type pageRelation struct {
	sql     string
	columns []string
}

// The names a page read gives its own: the page and the related rows' columns
// that hold no column of theirs, and, on CockroachDB, a row's part and its
// number there.
const (
	pageName      = ComputedColumnPrefix + "page"
	relatedColumn = ComputedColumnPrefix + "related"
	nextColumn    = ComputedColumnPrefix + "next"
	partColumn    = ComputedColumnPrefix + "part"
	numberColumn  = ComputedColumnPrefix + "number"
)

// NewPageRead begins the read of page, a statement of args that selects
// columns of table, among them those of key, and whose first limit rows own its
// relations. Its dialect is PostgreSQL's or CockroachDB's (OwnedByPage).
func NewPageRead(dialect Dialect, table, page string, args []any, columns, key []string, limit int) (*PageRead, error) {
	d, ok := dialect.(postgresFamily)
	if !ok {
		err := fmt.Errorf("reading a page's relations with it: %w", ErrUnsupportedDialect)
		return nil, err
	}
	held := make([]any, len(args), len(args)+4)
	copy(held, args)
	p := &PageRead{d: d, table: table, page: page, columns: columns, key: key, args: append(held, limit)}
	p.limit = d.Placeholder(len(p.args))
	return p, nil
}

// WithPageOwners adds the query built to page, whose rows are its owners: it
// reads their related rows, and BuildIncludeQuery and BuildExpandQuery are
// given no owner keys. The query's Args are those it adds to the page's.
func WithPageOwners(page *PageRead) IncludeQueryOption {
	includeQueryOption := func(c *includeQueryConfig) { c.page = page }
	return includeQueryOption
}

// OwnedByPage reports whether a page read of table, whose key columns are key,
// can read field's relation: in dialect, where each key column is of the type
// the relation compares it with, by what the catalog declares of both, or of
// one it compares alike (ownerCast).
func OwnedByPage(dialect Dialect, table string, key []string, field *filter.FieldSchema) bool {
	d, ok := dialect.(postgresFamily)
	if !ok || field.Relation == nil || len(key) != len(field.Relation.SourceColumns) {
		return false
	}
	_, ok = ownerCasts(d, table, key, field.Relation)
	return ok
}

// ownerCasts is the type each column of key, table's, is cast to where rel
// compares it with its source columns (ownerCast).
func ownerCasts(d postgresFamily, table string, key []string, rel *core.RelationSchema) ([]string, bool) {
	casts := make([]string, len(key))
	for i, c := range key {
		held, err := d.catalogColumn(table, c)
		if err != nil {
			return nil, false
		}
		compared, err := d.catalogColumn(rel.JoinTable, rel.SourceColumns[i])
		if err != nil {
			return nil, false
		}
		if collates(d, held) || collates(d, compared) {
			return nil, false
		}
		cast, ok := ownerCast(held, compared)
		if !ok {
			return nil, false
		}
		casts[i] = cast
	}
	return casts, true
}

// collates reports a column of text that may be of a collation of its own, by what
// the catalog declares of it, where the dialect compares text of two collations
// not at all: CockroachDB types it by its collation, which the catalog does not
// name.
func collates(d postgresFamily, declared core.CatalogColumn) bool {
	_, cockroach := d.(cockroachDialect)
	if !cockroach || declared.Bytewise {
		return false
	}
	text := declared.Base == "text" || declared.Base == "character varying" || declared.Base == "character"
	return text
}

// ownerCast is the type a key of a column declared held is cast to, to be
// compared with a column declared compared as the key bound alone would be:
// none for two of one type, the widest for two integers, as a key may be past
// what a narrower column holds, and compared's own for two of text. It reports
// false for any other two.
func ownerCast(held, compared core.CatalogColumn) (string, bool) {
	isText := func(base string) bool {
		text := base == "text" || base == "character varying" || base == "citext"
		return text
	}
	isInteger := func(base string) bool {
		integer := base == "smallint" || base == "integer" || base == "bigint"
		return integer
	}
	switch {
	case held.Base == "" || compared.Base == "":
		return "", false
	case held.Type == compared.Type && !held.Domain:
		return "", true
	case isInteger(held.Base) && isInteger(compared.Base):
		return "bigint", true
	case held.Base == compared.Base && held.Base != "character", isText(held.Base) && isText(compared.Base):
		return compared.Base, true
	}
	return "", false
}

// owners are the page's rows that own rel's rows, as rows of alias holding a
// column per key column, under names, typed as rel compares it.
func (p *PageRead) owners(rel *core.RelationSchema, alias string, names []string) (string, error) {
	casts, ok := ownerCasts(p.d, p.table, p.key, rel)
	if !ok {
		err := fmt.Errorf("the page of %s has no key of the types %s compares it with (OwnedByPage)", p.table, rel.JoinTable)
		return "", err
	}
	columns := make([]string, len(p.key))
	for i, c := range p.key {
		columns[i] = castTo(qualified(p.d, pageName, c), casts[i]) + " AS " + p.d.QuoteIdent(names[i])
	}
	first := " LIMIT " + p.limit
	if p.numbered() {
		first = " WHERE " + qualified(p.d, pageName, numberColumn) + " <= " + p.limit
	}
	owners := "(SELECT " + strings.Join(columns, ", ") + " FROM " + p.d.QuoteIdent(pageName) + first + ") AS " + p.d.QuoteIdent(alias)
	return owners, nil
}

// add is a query built for the page with s, whose rows hold width columns of
// the pair and then columns. It returns the arguments it added.
func (p *PageRead) add(s *buildState, sql string, width int, columns []ExpandColumn) []any {
	added := slices.Clip(s.args[len(p.args):])
	p.args = s.args
	names := includeColumns(relatedColumn, width)
	for _, c := range columns {
		names = append(names, c.Name)
	}
	p.relations = append(p.relations, pageRelation{sql: sql, columns: names})
	return added
}

// state is the state a query added to the page is built with: its parameters
// follow the page's.
func (p *PageRead) state() *buildState {
	s := &buildState{args: p.args[:len(p.args):len(p.args)], paramIndex: len(p.args)}
	return s
}

// numbered reports whether the rows of each part are numbered (PageRead).
func (p *PageRead) numbered() bool {
	_, cockroach := p.d.(cockroachDialect)
	return cockroach
}

// Columns are the number of columns the page's rows hold, and those of each
// relation in turn: where each part's begin in a row, past the first.
func (p *PageRead) Columns() []int {
	columns := make([]int, 0, 1+len(p.relations))
	columns = append(columns, len(p.columns))
	for _, r := range p.relations {
		columns = append(columns, len(r.columns))
	}
	return columns
}

// pagePart is a part of the result as the statement names it: the rows of the
// CTE name, which query reads, and their columns, each quoted.
type pagePart struct {
	name    string
	query   string
	columns []string
}

// parts are the page's rows and then each relation's.
func (p *PageRead) parts() []pagePart {
	parts := make([]pagePart, 0, 1+len(p.relations))
	page := p.part(pageName, p.page, p.columns)
	parts = append(parts, page)
	for i, r := range p.relations {
		related := p.part(relatedColumn+"_"+strconv.Itoa(i+1), r.sql, r.columns)
		parts = append(parts, related)
	}
	return parts
}

func (p *PageRead) part(name, query string, columns []string) pagePart {
	quoted := make([]string, len(columns))
	for i, c := range columns {
		quoted[i] = p.d.QuoteIdent(c)
	}
	part := pagePart{name: p.d.QuoteIdent(name), query: query, columns: quoted}
	return part
}

// SQL is the statement, and its arguments.
func (p *PageRead) SQL() (string, []any) {
	parts := p.parts()
	w := pageWriter{numbered: p.numbered()}
	if w.numbered {
		w.part, w.number = p.d.QuoteIdent(partColumn), p.d.QuoteIdent(numberColumn)
	}
	for i, part := range parts {
		w.cte(i, part)
	}
	// The first part's NULLs give the columns of the others their types, which
	// a bare NULL then takes.
	w.write(" SELECT NULL::boolean AS ", p.d.QuoteIdent(nextColumn))
	for _, part := range parts {
		w.selected(part)
	}
	w.numbers(0, parts[0].name)
	w.write(" FROM ", parts[0].name)
	for _, related := range parts[1:] {
		w.write(" LEFT JOIN ", related.name, " ON false")
	}
	for i := 1; i < len(parts); i++ {
		w.write(" UNION ALL SELECT true")
		for _, part := range parts {
			w.nulls(part)
		}
		w.numbers(i, "")
		w.write(" UNION ALL SELECT NULL")
		for j, part := range parts {
			if j == i {
				w.selected(part)
			} else {
				w.nulls(part)
			}
		}
		w.numbers(i, parts[i].name)
		w.write(" FROM ", parts[i].name)
	}
	if w.numbered {
		w.write(" ORDER BY ", w.part, ", ", w.number)
	}
	sql := w.b.String()
	return sql, p.args
}

// pageWriter writes a page read's statement. Its names come quoted.
type pageWriter struct {
	b strings.Builder
	// numbered places each row by part and number, the columns that hold them
	// (PageRead.numbered).
	numbered     bool
	part, number string
}

func (w *pageWriter) write(texts ...string) {
	for _, text := range texts {
		w.b.WriteString(text)
	}
}

// cte writes part as the i'th CTE, its rows numbered in the order its query
// sorts them in where the statement places them so.
func (w *pageWriter) cte(i int, part pagePart) {
	opening := "WITH "
	if i > 0 {
		opening = ", "
	}
	w.write(opening, part.name, "(")
	for j, c := range part.columns {
		if j > 0 {
			w.write(", ")
		}
		w.write(c)
	}
	if w.numbered {
		w.write(", ", w.number, ") AS MATERIALIZED (SELECT * FROM (", part.query, ") WITH ORDINALITY)")
		return
	}
	w.write(") AS MATERIALIZED (", part.query, ")")
}

// selected writes part's columns, each after a comma.
func (w *pageWriter) selected(part pagePart) {
	for _, c := range part.columns {
		w.write(", ", part.name, ".", c)
	}
}

// nulls writes a NULL in the place of each of part's columns.
func (w *pageWriter) nulls(part pagePart) {
	for range part.columns {
		w.write(", NULL")
	}
}

// numbers writes the columns that place a row: in the i'th part, by the number
// it has in from, or ahead of them all without one.
func (w *pageWriter) numbers(i int, from string) {
	if !w.numbered {
		return
	}
	w.write(", ", strconv.Itoa(i), " AS ", w.part, ", ")
	if from == "" {
		w.write("0")
	} else {
		w.write(from, ".", w.number)
	}
	w.write(" AS ", w.number)
}
