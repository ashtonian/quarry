// Package sqlplan compiles quarry's composed requests (internal/backend) to
// SQL for a dialect: a list's page, fragment, count, facet and include
// statements; an update's Current, Conflict, Lock and Owner, then its
// relation statements and rereads once its owners' keys are known; an update
// batch's chunks; an insert's chunks; and a delete's Lock and Owner. Each
// statement is compiled here and nowhere else: the SQL executor
// (internal/sqlexec) runs what it compiles, and quarryplan's SQL builders
// (quarryplan.List, quarryplan.Facets, quarryplan.IncludeQueries,
// quarryplan.Update, quarryplan.UpdateBatch) return it. It reads a resource
// through its descriptor (backend.Resource) and its SQL text
// (backend.SQLResource), and imports none of the engine, the root package
// and the executor. Every entry point compiles for the dialect the request's
// catalog types (backend.ListRequest.Catalog, filtersql.Dialect.WithCatalog),
// and refuses a request whose resource's tables that dialect cannot type
// (Typed), so whoever compiles a request binds its parameters as its
// database takes them in every execution mode.
package sqlplan

import (
	"fmt"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
)

// Statement is one parameterized SQL statement.
type Statement struct {
	SQL  string
	Args []any
}

// Typed is untyped typed by catalog (filtersql.Dialect.WithCatalog): the
// dialect every statement over res compiles for, or, when it cannot type a
// table res's statements name (filtersql.Dialect.Typed), its refusal, which
// wraps core.ErrCatalogUnchecked. A request's catalog is its check's, read
// before it compiles, so only a SQL builder called before
// quarry.Provider.Check is refused; PostgreSQL's and SQLite's dialects type
// every table.
func Typed(untyped filtersql.Dialect, catalog core.Catalog, res *backend.Resource) (filtersql.Dialect, error) {
	d := untyped.WithCatalog(catalog)
	err := d.Typed(res.Tables())
	if err != nil {
		refused := fmt.Errorf("quarry: %s: %w", res.Table, err)
		return nil, refused
	}
	return d, nil
}

// keyOrder is the ORDER BY list that reads res's key columns in their
// types' one order (filtersql.KeyOrder), as the engine compares keys.
func keyOrder(d filtersql.Dialect, res *backend.Resource) string {
	order := make([]string, len(res.Key))
	for i, column := range res.Key {
		order[i] = filtersql.KeyOrder(d, d.QuoteIdent(res.Table)+"."+d.QuoteIdent(column), res.KeyTypes[i])
	}
	joined := strings.Join(order, ", ")
	return joined
}
