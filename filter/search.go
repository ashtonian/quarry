package filter

import (
	"cmp"
	"fmt"
	"reflect"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/quarryerr"
)

// SearchField describes a single field a search matches.
// It searches Column of Table, quoted by the dialect, unless Expr is set,
// as a FieldSchema does.
type SearchField struct {
	Name  string
	Table string
	// Column is the row column the field searches, set by schema generation
	// as FieldSchema.Column is.
	Column string
	// Expr is the searched SQL when it is not Column of Table (a column
	// mapper's or a computed column's), emitted as written.
	Expr string
}

// RowColumn returns the row column the field searches; "" for a computed
// expression that names none.
func (f SearchField) RowColumn() string { return f.Column }

// CheckSearchLanguage refuses lang unless it names a text search
// configuration, optionally schema-qualified: it is written into a string
// literal, so it is held to identifiers.
func CheckSearchLanguage(lang string) error {
	schema, name, qualified := strings.Cut(lang, ".")
	ok := core.IsIdentifier(lang)
	if qualified {
		ok = core.IsIdentifier(schema) && core.IsIdentifier(name)
	}
	if !ok {
		err := fmt.Errorf("search language %q is not a text search configuration name", lang)
		return err
	}
	return nil
}

// SearchMode is how a search matches its fields, as the schema document
// names it.
type SearchMode string

const (
	// SearchModeSubstring matches a row when one of its fields holds the
	// query as one string, each character compared lower-cased by Unicode's
	// simple mapping: the field matches the query, its LIKE metacharacters
	// escaped and wrapped in `%`, as `$ilike` matches (filtermem.MatchLike),
	// so LIKE's metacharacters in the query match themselves. SQLite renders
	// it as instr over quarry_fold, PostgreSQL and CockroachDB as their
	// `$ilike`.
	SearchModeSubstring SearchMode = "substring"
	// SearchModeLanguage matches stemmed words under a PostgreSQL text
	// search configuration, to_tsvector @@ plainto_tsquery, on PostgreSQL
	// and CockroachDB; SQLite has none (filtersql.ErrUnsupportedDialect).
	SearchModeLanguage SearchMode = "language"
)

// SearchSchema is a resource's free-text search: the fields it matches and
// how.
type SearchSchema struct {
	Fields []SearchField
	// Language is the text search configuration of stemmed full-text
	// search (SearchModeLanguage), such as "english"; empty searches by
	// substring (SearchModeSubstring). quarry.SearchLanguage sets it.
	Language string
	// Param is the query-string parameter the free-text search box binds
	// to: GeneratorOptions.SearchParam, defaulting to ParamSearch — the
	// parameter list handlers read.
	Param string
}

// Mode is how s matches: SearchModeLanguage when it has a Language,
// SearchModeSubstring otherwise.
func (s *SearchSchema) Mode() SearchMode {
	if s.Language != "" {
		return SearchModeLanguage
	}
	return SearchModeSubstring
}

// GenerateSearchSchema generates a SearchSchema from struct tags on type T.
// It searches by substring; set Language for stemmed full text.
func GenerateSearchSchema[T any](g *core.SchemaGenerator) (*SearchSchema, error) {
	searchSchema, err := GenerateSearchSchemaFor(g, reflect.TypeFor[T]())
	return searchSchema, err
}

// GenerateSearchSchemaFor is GenerateSearchSchema of t, as
// GenerateFilterSchemaFor is GenerateFilterSchema.
func GenerateSearchSchemaFor(g *core.SchemaGenerator, t reflect.Type) (*SearchSchema, error) {
	kind := t.Kind()
	if kind == reflect.Pointer {
		t = t.Elem()
	}
	searchSchema, err := generateSearchSchema(g, t)
	return searchSchema, err
}

func generateSearchSchema(g *core.SchemaGenerator, t reflect.Type) (*SearchSchema, error) {
	kind := t.Kind()
	if kind != reflect.Struct {
		err := fmt.Errorf("expected struct type, got %s", t.Kind())
		return nil, err
	}

	tableName, err := g.TableName(t)
	if err != nil {
		return nil, err
	}
	walk, err := g.StructFields(t)
	if err != nil {
		return nil, err
	}
	var fields []SearchField

	for field := range walk.Fields() {
		tags := field.Tags()
		if !tags.Quarry.Search {
			continue
		}
		fieldName := field.External()
		if fieldName == "" {
			continue
		}
		info, err := g.FieldType(field)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.Label(), err)
			return nil, err
		}
		fieldType := info.Type
		if fieldType != core.FieldTypeString && !g.MapsColumns() {
			// Search matches the column's text; a document, an array or a
			// number has none, and the query would fail at run time. A
			// ColumnMapper owns its expression and may make one.
			err = fmt.Errorf("field %s: only string fields are searchable, not %s", field.Label(), fieldType)
			return nil, err
		}
		if info.Enum != nil {
			// A label is a value, compared whole as a pattern filter is
			// not (enumOperators); a search would match parts of it.
			err = fmt.Errorf("field %s: a database enum field is not searchable; filter it by its labels", field.Label())
			return nil, err
		}
		expr, err := g.MappedExpr(tableName, fieldName, fieldType, field.Tags().Column)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.Label(), err)
			return nil, err
		}

		column, err := rowColumn(g, field, fieldName, expr)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.Label(), err)
			return nil, err
		}
		fields = append(fields, SearchField{Name: fieldName, Table: tableName, Column: column, Expr: expr})
	}

	if len(fields) == 0 {
		return nil, nil
	}

	param := g.SearchParam()
	if param == "" {
		param = ParamSearch
	}
	searchSchema := &SearchSchema{Fields: fields, Param: param}
	return searchSchema, nil
}

// CheckSearchQuery refuses a search term a list cannot take: text that is
// not valid UTF-8 or holds U+0000 (corevalue.CheckText), or one longer than
// config's MaxPatternLength characters, which PostgreSQL and CockroachDB
// match as an `$ilike` pattern. Either is E2073 naming the search's
// parameter (schema's Param, else ParamSearch). A nil config is
// core.DefaultConfig. filtersql.ListQuery.Compose runs it, and a quarry
// resource runs it when it parses a list request, before Compose does.
func CheckSearchQuery(schema *SearchSchema, query string, config *core.ParserConfig) error {
	err := corevalue.CheckText(query)
	if err == nil {
		err = checkPatternLength(query, config)
	}
	if err == nil {
		return nil
	}
	err = schema.TermError(err)
	return err
}

// TermError is the refusal of a search term for cause: E2073
// (quarryerr.CodeValueTypeMismatch), naming the parameter the term arrives
// in, s's Param or ParamSearch.
func (s *SearchSchema) TermError(cause error) error {
	param := ParamSearch
	if s != nil {
		param = cmp.Or(s.Param, ParamSearch)
	}
	err := quarryerr.NewError(quarryerr.CodeValueTypeMismatch, fmt.Sprintf("search term: %v", cause),
		quarryerr.WithParameter(param), quarryerr.WithCause(cause))
	return err
}
