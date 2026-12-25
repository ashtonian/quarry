package quarryclient

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/ashtonian/quarry/client"
)

// writeChecks holds the schema document a collection's writes are checked
// against. It is safe for concurrent use.
type writeChecks struct {
	fetch func(context.Context) (client.Schema, error)
	held  atomic.Pointer[client.Schema]
	// fetching holds a token while a fetch runs, so writes that need the
	// document at once share one; a channel, since a write waits for it no
	// longer than its context allows.
	fetching chan struct{}
}

func newWriteChecks(fetch func(context.Context) (client.Schema, error)) *writeChecks {
	c := &writeChecks{fetch: fetch, fetching: make(chan struct{}, 1)}
	return c
}

// run is check of the held document, or nil where c is nil. A refusal by a
// document held from an earlier write is given again by a document fetched
// since, whose verdict stands: none where that fetch fails.
func (c *writeChecks) run(ctx context.Context, check func(*client.Schema) error) error {
	if c == nil {
		return nil
	}
	held := c.held.Load()
	document := held
	if held == nil {
		fetched, err := c.newer(ctx, nil)
		if err != nil {
			return err
		}
		document = fetched
	}
	refused := check(document)
	if refused == nil || held == nil || !isRefusal(refused) {
		return refused
	}
	fetched, err := c.newer(ctx, held)
	ended := ctx.Err()
	if ended != nil {
		return ended
	}
	if err != nil {
		return nil
	}
	refused = check(fetched)
	return refused
}

// newer is a document fetched after stale was: the one another write has
// fetched since, or else one it fetches.
func (c *writeChecks) newer(ctx context.Context, stale *client.Schema) (*client.Schema, error) {
	select {
	case c.fetching <- struct{}{}:
	case <-ctx.Done():
		err := ctx.Err()
		return nil, err
	}
	defer func() { <-c.fetching }()
	held := c.held.Load()
	if held != stale {
		return held, nil
	}
	document, err := c.fetch(ctx)
	if err != nil {
		return nil, err
	}
	fetched := &document
	c.held.Store(fetched)
	return fetched, nil
}

// isRefusal reports a check's refusal, apart from a body it could not
// encode.
func isRefusal(err error) bool {
	_, refused := errors.AsType[*client.Error](err)
	return refused
}
