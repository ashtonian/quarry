//go:build unit || concurrency

package engine_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
)

type cachedItem struct {
	ID   string `json:"id"   db:"id"`
	Name string `json:"name" db:"name" quarry:"filter,sort"`
}

type cachedView struct{}

// Concurrent first requests for a resource's document, and for a view's,
// build each once: every request is answered the encoding its cache keeps,
// and the two agree on the revision.
func TestEncodedSchema_ConcurrentFirstRequestsBuildOnce(t *testing.T) {
	items, err := quarry.New[cachedItem](compiling(t, filtersql.SQLite()), "items")
	require.NoError(t, err)
	view, err := items.WithPaths()
	require.NoError(t, err)
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResourceViews(reg, items, func(ctx context.Context) (*quarry.Resource[cachedItem], error) {
		v := ctx.Value(cachedView{})
		if v == nil {
			return items, nil
		}
		return view, nil
	}))
	viewed := context.WithValue(t.Context(), cachedView{}, true)
	const requests = 16
	docs := make([]exchange.EncodedSchema, 2*requests)
	errs := make([]error, 2*requests)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 2 * requests {
		ctx := t.Context()
		if i%2 == 1 {
			ctx = viewed
		}
		wg.Go(func() {
			<-start
			docs[i], errs[i] = reg.EncodedSchemaForContext(ctx, "items")
		})
	}
	close(start)
	wg.Wait()
	require.NoError(t, errors.Join(errs...))

	// Each build encodes the document anew, so a request answered by a
	// build other than the one its cache kept holds other JSON.
	kept := map[bool]*engine.BuiltDocument{false: engine.CachedDocument(engine.Of(items.Table()).Core), true: engine.CachedDocument(engine.Of(view.Table()).Core)}
	require.NotNil(t, kept[false])
	require.NotNil(t, kept[true])
	require.NotSame(t, kept[false], kept[true], "a WithPaths view has a cache of its own")
	for i, doc := range docs {
		want := kept[i%2 == 1]
		assert.Same(t, &engine.DocumentJSON(want)[0], &engine.EncodedJSON(engine.EncodedSchema(doc))[0], "request %d", i)
	}
	assert.Equal(t, engine.DocumentRevision(kept[false]), engine.DocumentRevision(kept[true]), "a view of no paths has its base's document")
}
