package filtersql

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/filterbase"
)

func searchFieldSQL(f filter.SearchField, d Dialect) string {
	sql := columnSQL(d, f.Table, f.Column, f.Expr)
	return sql
}

// SearchesLanguage reports whether d compiles stemmed full-text search
// (filter.SearchModeLanguage): PostgreSQL's and CockroachDB's do, and
// SQLite's refuses a schema with a Language (ErrUnsupportedDialect). Every
// dialect compiles substring search.
func SearchesLanguage(d Dialect) bool {
	ok := d.languageSearch()
	return ok
}

// searchCondition is the generated SQL for a search: a WHERE-only
// predicate (it never reorders results, so keyset pagination stays stable).
type searchCondition struct {
	Where string
	Args  []any
}

// andSearch ANDs a free-text search onto a WHERE fragment, numbering the
// search's placeholders after args (themselves after offset earlier
// placeholders). The fragment is parenthesized, so one whose top level is an
// OR stays one operand; an empty fragment, no condition, leaves the search
// alone. An empty query, or a schema with no searchable fields, returns the
// fragment unchanged. Count, list and facet queries fold search through
// it, so all three describe the same population.
func andSearch(schema *filter.SearchSchema, d Dialect, where string, args []any, offset int, query string) (string, []any, error) {
	sc, err := buildSearchCondition(schema, d, query, offset+len(args))
	if err != nil || sc == nil {
		return where, args, err
	}
	combined := append(slices.Clone(args), sc.Args...)
	trimmed := strings.TrimSpace(where)
	if trimmed == "" {
		return sc.Where, combined, nil
	}
	s := "((" + where + ") AND " + sc.Where + ")"
	return s, combined, nil
}

// buildSearchCondition generates the dialect's SQL for a search. It returns
// nil when there is nothing to search.
func buildSearchCondition(schema *filter.SearchSchema, dialect Dialect, query string, startParamIdx int) (*searchCondition, error) {
	if schema == nil || query == "" || len(schema.Fields) == 0 {
		return nil, nil
	}
	err := corevalue.CheckText(query)
	if err != nil {
		err = schema.TermError(err)
		return nil, err
	}

	condition, err := dialect.search(schema, query, startParamIdx)
	return condition, err
}

// buildLanguageSearch matches the fields' text search vector against the
// query's, under the schema's Language, which is emitted into SQL and so
// held to a (schema-qualified) identifier.
func buildLanguageSearch(schema *filter.SearchSchema, d Dialect, query string, startIdx int) (*searchCondition, error) {
	err := filter.CheckSearchLanguage(schema.Language)
	if err != nil {
		return nil, err
	}
	var tsvParts []string
	for _, f := range schema.Fields {
		tsvParts = append(tsvParts, fmt.Sprintf("coalesce(%s, '')", searchFieldSQL(f, d)))
	}
	tsvExpr := fmt.Sprintf("to_tsvector('%s', %s)", schema.Language, strings.Join(tsvParts, " || ' ' || "))
	tsqExpr := fmt.Sprintf("plainto_tsquery('%s', %s)", schema.Language, d.Placeholder(startIdx+1))
	languageSearch := &searchCondition{
		Where: fmt.Sprintf("%s @@ %s", tsvExpr, tsqExpr),
		Args:  []any{query},
	}
	return languageSearch, nil
}

// substringPattern is the `$ilike` pattern a field matches under substring
// search (filter.SearchModeSubstring): query escaped (filter.EscapeLike), so
// "50%" matches its own text, between % signs.
func substringPattern(query string) string {
	pattern := "%" + filterbase.EscapeLike(query) + "%"
	return pattern
}

// buildFoldedLikeSearch is substring search on PostgreSQL and CockroachDB:
// each field rendered as `$ilike` renders it (foldedLike) against
// substringPattern, ORed, so search folds case as the dialect's `$ilike`
// does.
func buildFoldedLikeSearch(schema *filter.SearchSchema, d postgresFamily, query string, startIdx int) *searchCondition {
	pattern := substringPattern(query)
	var args []any
	bind := func(v any) string {
		args = append(args, v)
		ph := d.Placeholder(startIdx + len(args))
		return ph
	}
	var parts []string
	for _, f := range schema.Fields {
		parts = append(parts, d.foldedLike(searchFieldSQL(f, d), pattern, bind))
	}
	foldedLikeSearch := &searchCondition{
		Where: "(" + strings.Join(parts, " OR ") + ")",
		Args:  args,
	}
	return foldedLikeSearch
}

// buildFoldSearch is substring search on SQLite: the query, folded in Go
// (corevalue.FoldText), found in each field folded by quarry_fold, which
// applies the same mapping, as filtermem.MatchLike compares
// substringPattern; SQLite's lower() and LIKE fold ASCII alone. instr takes
// the query as text, so it has no metacharacters to escape.
func buildFoldSearch(schema *filter.SearchSchema, d sqliteDialect, query string, startIdx int) *searchCondition {
	folded := corevalue.FoldText(query)
	var parts []string
	var args []any
	for i, f := range schema.Fields {
		ph := d.Placeholder(startIdx + i + 1)
		parts = append(parts, "instr("+d.fold(searchFieldSQL(f, d))+", "+ph+") > 0")
		args = append(args, folded)
	}
	foldSearch := &searchCondition{
		Where: "(" + strings.Join(parts, " OR ") + ")",
		Args:  args,
	}
	return foldSearch
}
