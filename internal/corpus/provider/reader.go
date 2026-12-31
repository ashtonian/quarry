//go:build integration

package provider

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// readerItem is the executor contract's row (quarrytest.ExecItem), its name
// facetable.
type readerItem struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	Name      string     `json:"name"       db:"name"       quarry:"filter,facet,patch"`
	Version   int64      `json:"version"    db:"version"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
	Tags      []string   `json:"tags"       db:"-"          quarry:"filter,include,patch" relation:"exec_tags,item_id,tag_id,id,tenant_id" indexed:"true"`
}

// readerServesReadsOutsideATransaction: on a provider opened with a reader
// handle that refuses every write (kit.Variant.Reader), a list, its includes
// and total, facets, a get and a one-snapshot list outside a transaction
// run on the reader, every stage of theirs, a pool's acquire included,
// reported as the reader's; a read that asks for the writer (Primary),
// facets among them, a read in a transaction, and every write run on the
// writer, and the writes succeed, which on the reader they would not.
func readerServesReadsOutsideATransaction(t *testing.T, engine kit.Engine) {
	recorder := &kit.StageRecorder{}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		exec, _ := kit.OpenExec(t, b)
		ctx := t.Context()
		r := quarry.MustNew[readerItem](exec.Table().Provider(), "exec_items", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
		require.NoError(t, r.Table().Provider().Check(ctx))
		scope := kit.ExecScope()
		recorder.Take(t)
		on := func(t *testing.T, reader bool, what string) {
			t.Helper()
			stages := recorder.Take(t)
			require.NotEmpty(t, stages, what)
			for _, stage := range stages {
				assert.Equal(t, reader, stage.Reader, "%s: stage %q", what, stage.Statement())
			}
		}

		listing, err := r.Table().ParseList(url.Values{filter.ParamIncludeTotal: {"exact"}, filter.ParamInclude: {"tags"}, filter.ParamSort: {"id"}})
		require.NoError(t, err)
		page, err := r.List(ctx, listing, scope)
		require.NoError(t, err)
		require.NotEmpty(t, page.Items)
		on(t, true, "a list")

		facets, err := r.Table().ParseFacets(url.Values{filter.ParamFacets: {"name"}})
		require.NoError(t, err)
		_, err = r.Table().Facets(ctx, facets, scope)
		require.NoError(t, err)
		on(t, true, "facets")

		key := quarry.Key{page.Items[0].ID}
		_, err = r.Get(ctx, nil, key, scope)
		require.NoError(t, err)
		on(t, true, "a get")

		_, err = r.List(ctx, listing, scope, quarry.OneSnapshot())
		require.NoError(t, err)
		on(t, true, "a one-snapshot list")

		_, err = r.List(ctx, listing, scope, quarry.Primary())
		require.NoError(t, err)
		on(t, false, "a list on the writer")

		_, err = r.Table().Facets(ctx, facets, scope, quarry.Primary())
		require.NoError(t, err)
		on(t, false, "facets on the writer")

		q := r.Query()
		primary := quarry.Primary()
		snapshot := quarry.OneSnapshot()
		_, err = q.Page(ctx, scope, primary, snapshot)
		require.NoError(t, err)
		on(t, false, "typed page on the writer")
		type nameOnly struct {
			Name string `json:"name"`
		}
		projected := q.Into[nameOnly]()
		_, err = projected.Page(ctx, scope, primary, snapshot)
		require.NoError(t, err)
		on(t, false, "projected page on the writer")
		field := client.FacetField[readerItem, string]("name")
		_, err = q.Facet(ctx, scope, field, primary)
		require.NoError(t, err)
		on(t, false, "typed facets on the writer")

		rename, err := r.Table().ParseMergePatch([]byte(`{"name":"renamed"}`))
		require.NoError(t, err)
		_, err = r.Update(ctx, rename, quarry.ByKey(key), scope)
		require.NoError(t, err, "an update runs on the writer")
		on(t, false, "an update")

		row, err := r.Get(ctx, nil, key, scope, quarry.Primary())
		require.NoError(t, err)
		assert.Equal(t, "renamed", row.Item.Name, "the writer serves the caller's own last write")
		on(t, false, "a get on the writer")

		counted, err := r.Table().Facets(ctx, facets, scope, quarry.Primary())
		require.NoError(t, err)
		assert.Contains(t, counted["name"], filter.FacetBucket{Key: "renamed", Count: 1}, "the writer counts the caller's own last write")
		on(t, false, "facets on the writer after a write")

		err = r.Table().Provider().Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
			in, err := r.In(tx)
			if err != nil {
				return err
			}
			_, err = in.List(ctx, listing, scope)
			if err != nil {
				return err
			}
			_, err = in.Get(ctx, nil, key, scope, quarry.ForUpdate())
			return err
		})
		require.NoError(t, err)
		on(t, false, "reads in a transaction")

		open, err := r.Table().ParseFilterMap(map[string]any{"id": key[0]})
		require.NoError(t, err)
		renamed, err := r.Table().ParseMergePatch([]byte(`{"name":"walked"}`))
		require.NoError(t, err)
		for _, err := range r.Groups().Update(ctx, renamed, quarry.ByFilter(open), scope) {
			require.NoError(t, err)
		}
		on(t, false, "a walk's groups, their keys included")

		_, err = r.Delete(ctx, quarry.ByKey(key), scope)
		require.NoError(t, err, "a delete runs on the writer")
		on(t, false, "a delete")
	}, kit.Observing(recorder), kit.Reading())
}
