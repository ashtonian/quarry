package filtersql

import (
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
)

// PlanHints write into a statement which of its conditions finds its rows,
// for a database that cannot tell. Every form selects what its condition
// selects. The zero PlanHints writes each condition as it is: PostgreSQL and
// CockroachDB choose among conditions by the table's statistics.
//
// SQLite does not see how long a bound list is and, until ANALYZE has run,
// how many rows an index's columns tell apart. It takes a list for 25 rows
// and an equality on any index that is not unique for 10, so a tenant's
// rows, or every live one, look fewer than a few rows listed by key.
type PlanHints struct{ sqlite bool }

// Needed reports whether the database needs the hints.
func (h PlanHints) Needed() bool { return h.sqlite }

// Over is h for a statement that finds the rows of a table by columns of
// types: the zero PlanHints when one is a decimal. SQLite compares a decimal
// by a function of the column, which the column's own index does not serve,
// and a hint to search by it would read the whole table where the planner
// may have another index to use.
func (h PlanHints) Over(types []core.TypeInfo) PlanHints {
	for _, t := range types {
		if t.Type == core.FieldTypeDecimal {
			return PlanHints{}
		}
	}
	return h
}

// Finding is cond, one comparison that few rows of its table meet: a key's,
// or a pair's with its owner. A conjunction takes the hint term by term,
// since SQLite drops the one around it.
func (h PlanHints) Finding(cond string) string {
	if !h.sqlite {
		return cond
	}
	before, after := h.AroundFinding()
	finding := before + cond + after
	return finding
}

// AroundFinding is what Finding writes before its condition and after it,
// for a statement that ends the condition only once it has its rows' keys.
func (h PlanHints) AroundFinding() (before, after string) {
	if !h.sqlite {
		return "", ""
	}
	return "likelihood(", ", 0.000001)"
}

// Scoping is cond, one comparison that most rows a statement could read
// meet: the scope's tenant, or the deleted column's NULL test. An index that
// leads with its column is still searched by it on the way to a Finding
// condition's, and one partial on it still serves the statement.
func (h PlanHints) Scoping(cond string) string {
	if !h.sqlite {
		return cond
	}
	scoping := "likely(" + cond + ")"
	return scoping
}

// Residual is cond, checked of the rows the statement's other conditions
// find and searched by no index. The unary plus is outside the comparisons,
// so the columns in cond keep their affinity: `+"n" = '42'` would compare an
// integer with a text.
func (h PlanHints) Residual(cond string) string {
	if !h.sqlite {
		return cond
	}
	residual := "+(" + cond + ")"
	return residual
}

// PairTerm is term, the comparison of rel's i-th source column with its
// owner's, in a statement that reads the owner's pairs. A source column that
// holds the tenant beside others scopes the pairs, and the others find them.
//
// h is the hints over rel's source columns, as every condition on the pairs
// takes them (PairHints).
func (h PlanHints) PairTerm(rel *core.RelationSchema, i int, term string) string {
	if rel.SourceColumns[i] == rel.TenantColumn && len(rel.SourceColumns) > 1 {
		scoping := h.Scoping(term)
		return scoping
	}
	finding := h.Finding(term)
	return finding
}

// PairHints are d's hints for a statement that finds rel's pairs by their
// owners (PlanHints.Over).
func PairHints(d Dialect, rel *core.RelationSchema) PlanHints {
	hints := d.PlanHints().Over(rel.SourceTypes)
	return hints
}

// RowsByKeys is the membership of columns of table, each qualified by alias
// and typed by types, in keys (Dialect.KeyIn), for a statement that finds
// its rows by them. tenant is the column that another condition of the
// statement holds to the scope's tenant (PlanHints.Scoping, of the hints
// over types), "" for none.
func RowsByKeys(d Dialect, table, alias string, columns []string, types []core.TypeInfo, keys []core.Key, tenant string, bind func(any) string) (string, error) {
	h := d.PlanHints().Over(types)
	shared := slices.Index(columns, tenant)
	if h.Needed() && shared >= 0 && len(columns) > 1 {
		// A row value is searched by any index that leads with one of its
		// columns, the tenant's included, so the other columns find the rows
		// and the whole keys are then checked.
		rows := make([]core.Key, len(keys))
		for i, k := range keys {
			rows[i] = without(k, shared)
		}
		found, err := d.KeyIn(table, alias, without(columns, shared), without(types, shared), rows, true, bind)
		if err != nil {
			return "", err
		}
		whole, err := d.KeyIn(table, alias, columns, types, keys, true, bind)
		if err != nil {
			return "", err
		}
		byKeys := h.Finding(found) + " AND " + h.Residual(whole)
		return byKeys, nil
	}
	in, err := d.KeyIn(table, alias, columns, types, keys, true, bind)
	if err != nil || len(columns) > 1 {
		return in, err
	}
	finding := h.Finding(in)
	return finding, nil
}

// without is s less its i-th element, s unchanged.
func without[S ~[]E, E any](s S, i int) S {
	rest := slices.Concat(s[:i], s[i+1:])
	return rest
}

// residualAll is conds as one Residual condition.
func (h PlanHints) residualAll(conds []string) string {
	residual := h.Residual(strings.Join(conds, " AND "))
	return residual
}

// PlanHints is the zero PlanHints.
func (postgresDialect) PlanHints() PlanHints { return PlanHints{} }

// PlanHints is the zero PlanHints.
func (cockroachDialect) PlanHints() PlanHints { return PlanHints{} }

// PlanHints are SQLite's.
func (sqliteDialect) PlanHints() PlanHints {
	hints := PlanHints{sqlite: true}
	return hints
}
