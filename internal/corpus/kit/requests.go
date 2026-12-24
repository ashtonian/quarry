//go:build integration

package kit

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
)

// ServeRoute is the answer of the route of routes that serves req's method
// at path, which must answer it rather than leave it to the application.
func ServeRoute(t *testing.T, routes []exchange.Route, path string, req exchange.Request) exchange.Response {
	t.Helper()
	at := slices.IndexFunc(routes, func(r exchange.Route) bool {
		matched := r.Method == req.Method && r.Path == path
		return matched
	})
	require.GreaterOrEqual(t, at, 0, "no route %s %q", req.Method, path)
	res, err := routes[at].Serve(t.Context(), req)
	require.NoError(t, err)
	return res
}

// MustListQuery is the list query over fs and ss compiling for d.
func MustListQuery(t testing.TB, fs *filter.ResourceSchema, ss *filter.SortSchema, d filtersql.Dialect) *filtersql.ListQuery {
	t.Helper()
	lq, err := filtersql.NewListQuery(fs, ss, d)
	require.NoError(t, err)
	return lq
}

// ListAll is a list of r's first page.
func ListAll[T any](t *testing.T, r *quarry.Resource[T]) *quarry.ListRequest {
	t.Helper()
	req, err := r.Table().ParseListInput(quarry.ListInput{})
	require.NoError(t, err)
	return req
}
