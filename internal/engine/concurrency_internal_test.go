//go:build unit || concurrency

package engine_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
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
	items, err := quarry.New[cachedItem](compiling(t, filter.SQLiteDialect{}), "items")
	require.NoError(t, err)
	view, err := items.WithPaths()
	require.NoError(t, err)
	reg := quarry.NewSchemaRegistry()
	require.NoError(t, quarry.RegisterResourceViews(reg, items, func(ctx context.Context) (*quarry.Resource[cachedItem], error) {
		v := ctx.Value(cachedView{})
		if v == nil {
			return items, nil
		}
		return view, nil
	}))
	viewed := context.WithValue(t.Context(), cachedView{}, true)
	const requests = 16
	docs := make([]quarry.EncodedSchema, 2*requests)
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
	kept := map[bool]*engine.BuiltDocument{false: engine.CachedDocument(engine.Of(items).Core), true: engine.CachedDocument(engine.Of(view).Core)}
	require.NotNil(t, kept[false])
	require.NotNil(t, kept[true])
	require.NotSame(t, kept[false], kept[true], "a WithPaths view has a cache of its own")
	for i, doc := range docs {
		want := kept[i%2 == 1]
		assert.Same(t, &engine.DocumentJSON(want)[0], &engine.EncodedJSON(engine.EncodedSchema(doc))[0], "request %d", i)
	}
	assert.Equal(t, engine.DocumentRevision(kept[false]), engine.DocumentRevision(kept[true]), "a view of no paths has its base's document")
}

// Scans through one RowScanner from many goroutines at once each take a
// pooled state of their own: every row reads as its own driver wrote it,
// after every goroutine's scans and with each driver's buffer overwritten.
func TestRowScanner_ConcurrentScansShareNoState(t *testing.T) {
	r := quarry.MustNew[scannedDocRow](compiling(t, filter.SQLiteDialect{}), "scanned_docs")
	scanner, err := r.RowScanner()
	require.NoError(t, err)
	text := core.FormatTimestamp(time.Date(2026, time.January, 1, 3, 0, 0, 0, time.UTC))
	const goroutines, rowsEach = 8, 50
	scanned := make([][]scannedDocRow, goroutines)
	failures := make([]error, goroutines)
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			driver := newFakeDriver(handOver(g % 3))
			for i := range rowsEach {
				id := fmt.Sprintf("%d-%d", g, i)
				row := []any{id, fmt.Sprintf(`{"g":%d,"i":%d}`, g, i), fmt.Sprintf(`[%q]`, id), text}
				item, err := scanner.Scan(func(dest ...any) error {
					scanErr := driver.scan(row, dest)
					return scanErr
				})
				if err != nil {
					failures[g] = err
					return
				}
				scanned[g] = append(scanned[g], item)
			}
			driver.clobber()
		})
	}
	wg.Wait()
	for g := range goroutines {
		require.NoError(t, failures[g])
		require.Len(t, scanned[g], rowsEach)
		for i, item := range scanned[g] {
			id := fmt.Sprintf("%d-%d", g, i)
			assert.Equal(t, id, item.ID)
			assert.JSONEq(t, fmt.Sprintf(`{"g":%d,"i":%d}`, g, i), string(item.Raw))
			assert.Equal(t, []string{id}, item.Tags)
		}
	}
}
