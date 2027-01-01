package sqlplan

import (
	"encoding/json"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/sqlwrite"
)

// CompareTexts compiles the statement that says how the database compares
// texts as values of the column named column of table, res's own or one its
// statements name: a row for each text, its index
// and its rank among them, equal for two the column holds equal and in the
// order it sorts them. The column's type and collation compare the texts, and
// no row of the table is read (backend.CompareTexts).
func CompareTexts(untyped filtersql.Dialect, catalog core.Catalog, res *backend.Resource, table, column string, texts []string) (Statement, error) {
	d, err := Typed(untyped, catalog, res)
	if err != nil {
		return Statement{}, err
	}
	kind := dialect.KindOf(d)
	switch kind {
	case dialect.KindSQLite:
		stmt, sqliteErr := sqliteCompareTexts(d, table, column, texts)
		return stmt, sqliteErr
	case dialect.KindCockroach:
		stmt, cockroachErr := cockroachCompareTexts(d, catalog, table, column, texts)
		return stmt, cockroachErr
	}
	stmt := postgresCompareTexts(d, table, column, texts)
	return stmt, nil
}

// sqliteCompareTexts reads the texts as rows after none of the column's own, so
// they take its collation, which SQLite gives a compound SELECT's column from
// its first. The column's affinity does not reach them so: a column of
// numeric affinity compares a text that spells a number as that number, and
// such texts are ranked by it, below every other as SQLite sorts numbers. A
// text compared with its own CAST tells one, since the CAST has numeric
// affinity too and applies it. A declared type gives a column numeric affinity
// unless it names a text or a blob, or it is ANY in a STRICT table
// (https://sqlite.org/datatype3.html#determination_of_column_affinity).
func sqliteCompareTexts(d filtersql.Dialect, table, column string, texts []string) (Statement, error) {
	list, err := json.Marshal(texts)
	if err != nil {
		return Statement{}, err
	}
	sql := `WITH declared(numeric) AS (
	SELECT c.type LIKE '%INT%' OR NOT (c.type = '' OR c.type LIKE '%CHAR%' OR c.type LIKE '%CLOB%' OR c.type LIKE '%TEXT%' OR c.type LIKE '%BLOB%'
		OR (c.type = 'ANY' AND EXISTS (SELECT 1 FROM pragma_table_list(?2) AS t WHERE t.strict)))
	FROM pragma_table_xinfo(?2) AS c WHERE c.name = ?3 COLLATE NOCASE
),
texts(n, v) AS MATERIALIZED (
	SELECT 0, ` + d.QuoteIdent(column) + ` FROM ` + d.QuoteIdent(table) + ` WHERE FALSE
	UNION ALL SELECT key, value FROM json_each(?1)
),
valued(n, v, number) AS MATERIALIZED (
	SELECT n, v, CASE WHEN (SELECT numeric FROM declared) AND v = CAST(v AS NUMERIC) THEN CAST(v AS NUMERIC) END FROM texts
)
SELECT n, dense_rank() OVER (ORDER BY v) FROM valued WHERE number IS NULL
UNION ALL SELECT n, -dense_rank() OVER (ORDER BY number DESC) FROM valued WHERE number IS NOT NULL`
	stmt := Statement{SQL: sql, Args: []any{string(list), table, column}}
	return stmt, nil
}

// postgresCompareTexts types the texts as an array of the column's values, from
// a NULL of the column, whose type and collation an unnested text then has.
// The type is a domain's base, the type NULLIF compares by and yields, since a
// text the domain refuses is a key that names no row, not an error.
func postgresCompareTexts(d filtersql.Dialect, table, column string, texts []string) Statement {
	value := "(NULL::" + d.QuoteIdent(table) + ")." + d.QuoteIdent(column)
	sql := "SELECT k.n - 1, dense_rank() OVER (ORDER BY k.v) FROM unnest(COALESCE(" + d.Placeholder(1) +
		", ARRAY[NULLIF(" + value + ", NULL)])) WITH ORDINALITY AS k(v, n)"
	stmt := Statement{SQL: sql, Args: []any{textArray(texts)}}
	return stmt
}

// cockroachCompareTexts reads each text as the column's value of a record of
// the table: CockroachDB takes no untyped array, which the simple protocol
// sends, for one of a CITEXT or a collated column. A record holds each value to
// its domain, so a domain's column reads the texts as the domain's base type,
// which holds every collation one has: a text the domain refuses is a key that
// names no row, not an error.
func cockroachCompareTexts(d filtersql.Dialect, catalog core.Catalog, table, column string, texts []string) (Statement, error) {
	args := []any{textArray(texts)}
	value := "(jsonb_populate_record(NULL::" + d.QuoteIdent(table) + ", jsonb_build_object(" + d.Placeholder(2) + "::STRING, t.v)))." + d.QuoteIdent(column)
	declared, _ := catalog.Column(table, column)
	if declared.Domain {
		w, err := sqlwrite.Of(d)
		if err != nil {
			return Statement{}, err
		}
		value, err = w.AssignedParam(table, column, "t.v")
		if err != nil {
			return Statement{}, err
		}
	} else {
		args = append(args, column)
	}
	sql := "SELECT k.n - 1, dense_rank() OVER (ORDER BY k.v) FROM (SELECT t.n, " + value +
		" FROM unnest(" + d.Placeholder(1) + "::STRING[]) WITH ORDINALITY AS t(v, n)) AS k(n, v)"
	stmt := Statement{SQL: sql, Args: args}
	return stmt, nil
}

// textArray is texts as an array literal, every element quoted, which a
// parameter of any array type reads in the text format.
func textArray(texts []string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	quoted := make([]string, len(texts))
	for i, text := range texts {
		quoted[i] = `"` + escaped.Replace(text) + `"`
	}
	array := "{" + strings.Join(quoted, ",") + "}"
	return array
}
