//go:build integration

package documents

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/quarryerr"
)

// depthDoc is a row of dd_docs, one tenant's: a document a request writes
// whole or merges into, filtered by a declared member.
type depthDoc struct {
	ID       string         `json:"id"    db:"id"    quarry:"filter,sort"`
	TenantID string         `json:"-"     db:"tenant_id"`
	Attrs    map[string]any `json:"attrs" db:"attrs" quarry:"filter,patch" paths:"k:int:filter"`
}

// depthDocs is the resource of dd_docs, created on b with no index on its
// tenant column, so a list by a member scans every tenant's rows.
func depthDocs(t *testing.T, b kit.SQLBackend) *quarry.Resource[depthDoc] {
	t.Helper()
	p, db := b.Open(t)
	b.Create(t, db, kit.SQLTable{Name: "dd_docs", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id").Required(), kit.Column[string]("tenant_id").Required(), kit.Column[map[string]any]("attrs"),
	}})
	r := quarry.MustNew[depthDoc](p, "dd_docs", quarry.TenantColumn("tenant_id"))
	return r
}

// nestedAttrs is an attrs document whose member x nests arrays so that the
// document is depth levels deep, holding k.
func nestedAttrs(k string, depth int) string {
	inner := depth - 1
	attrs := `{"k":` + k + `,"x":` + strings.Repeat("[", inner) + strings.Repeat("]", inner) + `}`
	return attrs
}

// requireTooDeep requires err to be the E2074 that names the request's
// /attrs.
func requireTooDeep(t *testing.T, err error) {
	t.Helper()
	pe, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v is no Error", err)
	assert.Equal(t, quarryerr.CodeDepthExceeded.String(), pe.Code, pe.Message)
	assert.Equal(t, "/attrs", pe.Path)
}

// depthDocIDs is the ids a list of q under s reads.
func depthDocIDs(t *testing.T, r *quarry.Resource[depthDoc], q url.Values, s quarry.Scope) []string {
	t.Helper()
	req, err := r.Table().ParseList(q)
	require.NoError(t, err)
	page := kit.ListPage(t, r, req, s)
	ids := kit.SortedIDs(page.Items, func(d depthDoc) string { return d.ID })
	return ids
}

// Every write a request makes is held to the document depth
// (core.ParserConfig.MaxDocumentDepth), arrays and objects alike: a create
// body, a JSON Patch replace, a merge patch and a replace body that leave a
// document at the bound are written and filtered by their member, and one
// level past it each is refused at parse with E2074 naming the field, so
// the row holds what the last accepted write left.
func documentDepthRefusedBeforeAnyWrite(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		r := depthDocs(t, b)
		ctx := t.Context()
		s := quarry.Scope{Tenant: "a"}
		limit := core.DefaultConfig().MaxDocumentDepth
		atTheBound := nestedAttrs("1", limit)
		pastTheBound := nestedAttrs("1", limit+1)

		create, err := r.Table().ParseCreate([]byte(`{"id":"d1","attrs":` + atTheBound + `}`))
		require.NoError(t, err)
		_, err = r.Create(ctx, []*quarry.CreateRequest{create}, s)
		require.NoError(t, err)
		jsonPatch, err := r.Table().ParsePatch([]byte(`[{"op":"replace","path":"/attrs","value":` + atTheBound + `}]`))
		require.NoError(t, err)
		_, err = r.Update(ctx, jsonPatch, quarry.ByID("d1"), s)
		require.NoError(t, err)
		merge, err := r.Table().ParseMergePatch([]byte(`{"attrs":{"x":` + strings.Repeat("[", limit-1) + strings.Repeat("]", limit-1) + `}}`))
		require.NoError(t, err)
		_, err = r.Update(ctx, merge, quarry.ByID("d1"), s)
		require.NoError(t, err)
		replace, err := r.Table().ParseReplace([]byte(`{"attrs":` + atTheBound + `}`))
		require.NoError(t, err)
		_, err = r.Replace(ctx, replace, quarry.Key{"d1"}, s)
		require.NoError(t, err)
		assert.Equal(t, []string{"d1"}, depthDocIDs(t, r, url.Values{"attrs.k": {"1"}}, s), "a document at the bound is filtered by its member")
		stored, err := r.Get(ctx, nil, quarry.Key{"d1"}, s)
		require.NoError(t, err)

		_, err = r.Table().ParseCreate([]byte(`{"id":"d2","attrs":` + pastTheBound + `}`))
		requireTooDeep(t, err)
		_, err = r.Table().ParsePatch([]byte(`[{"op":"replace","path":"/attrs","value":` + pastTheBound + `}]`))
		requireTooDeep(t, err)
		_, err = r.Table().ParsePatch([]byte(`[{"op":"add","path":"/attrs","value":` + pastTheBound + `}]`))
		requireTooDeep(t, err)
		_, err = r.Table().ParseMergePatch([]byte(`{"attrs":{"x":` + strings.Repeat("[", limit) + strings.Repeat("]", limit) + `}}`))
		requireTooDeep(t, err)
		_, err = r.Table().ParseReplace([]byte(`{"attrs":` + pastTheBound + `}`))
		requireTooDeep(t, err)

		assert.Equal(t, []string{"d1"}, depthDocIDs(t, r, url.Values{}, s), "no refused create wrote a row")
		after, err := r.Get(ctx, nil, quarry.Key{"d1"}, s)
		require.NoError(t, err)
		assert.Equal(t, stored.Item, after.Item, "no refused write changed the row")
	})
}

// A tenant's write cannot store a document deeper than SQLite's JSON
// functions read, 1,000 levels, so another tenant's lists by a member and
// by $contains, and its merges, keep working on a table whose plan scans
// every tenant's rows.
func documentDepthLeavesOtherTenantsLists(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		r := depthDocs(t, b)
		ctx := t.Context()
		tenantA, tenantB := quarry.Scope{Tenant: "a"}, quarry.Scope{Tenant: "b"}
		for _, row := range []struct {
			body  string
			scope quarry.Scope
		}{
			{`{"id":"a1","attrs":{"k":1}}`, tenantA},
			{`{"id":"b1","attrs":{"k":2}}`, tenantB},
		} {
			create, err := r.Table().ParseCreate([]byte(row.body))
			require.NoError(t, err)
			_, err = r.Create(ctx, []*quarry.CreateRequest{create}, row.scope)
			require.NoError(t, err)
		}

		unreadable := nestedAttrs("1", 1002)
		_, err := r.Table().ParseCreate([]byte(`{"id":"a2","attrs":` + unreadable + `}`))
		requireTooDeep(t, err)
		_, err = r.Table().ParsePatch([]byte(`[{"op":"replace","path":"/attrs","value":` + unreadable + `}]`))
		requireTooDeep(t, err)
		_, err = r.Table().ParseMergePatch([]byte(`{"attrs":{"x":` + strings.Repeat("[", 1001) + strings.Repeat("]", 1001) + `}}`))
		requireTooDeep(t, err)

		assert.Equal(t, []string{"b1"}, depthDocIDs(t, r, url.Values{"attrs.k": {"2"}}, tenantB))
		assert.Equal(t, []string{"b1"}, depthDocIDs(t, r, url.Values{filter.ParamFilter: {`{"attrs":{"$contains":{"k":2}}}`}}, tenantB))
		assert.Empty(t, depthDocIDs(t, r, url.Values{"attrs.k": {"2"}}, tenantA))
		merge, err := r.Table().ParseMergePatch([]byte(`{"attrs":{"k":3}}`))
		require.NoError(t, err)
		res, err := r.Update(ctx, merge, quarry.ByID("b1"), tenantB)
		require.NoError(t, err)
		assert.Len(t, res.Changed, 1, "a later merge reads the stored document")
	})
}
