package exchange

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
)

// Tagger names a row's state: the ETag a route sends for it, compared with
// If-Match and If-None-Match byte for byte. exchange looks inside a tag
// only for the ending a get adds to name related rows (Tag).
// quarry/exchange/rowtag holds two (Digest, Version); an application that
// already versions or tags its rows returns its own, so the tags its
// clients and caches hold stay valid.
type Tagger[T any] interface {
	// Reads are the get options a row is read with for Tag to name it:
	// what Tag reads beside the row's columns, such as relations' keys
	// (quarry.IncludeKeys). None reads the columns alone, and Tag is then
	// called on a write's own rows too, with no read.
	Reads() []quarry.GetOption
	// Tag names row's state: text an entity-tag holds (no quotes, spaces
	// or control characters), the same for every read of one state and
	// another for another state. A read that does not hold what Tag needs,
	// as a relation cut at its cap, is ErrNoTag.
	//
	// Tag need not name related rows a request includes or expands: a get
	// whose body carries them adds a digest of them to the tag, as
	// ";related=" and 22 characters of base64url, and a write is held to
	// what comes before it. A tag of Tag's own that ends so is an error.
	Tag(row quarry.Row[T]) (string, error)
}

// Expecter is a Tagger whose tag stands for one value of the row's own
// columns, as rowtag.Version's stands for a version. The routes hold a
// one-row update, replace or delete under an If-Match of one tag to that value
// with the write's own statement (quarry.Expect), where any other tagger has
// them read and lock the row first. The answers are the same.
type Expecter interface {
	// Expected is what a row holds when Tag names it tag, and nothing else
	// that Tag names otherwise. It is false for text Tag gives no row, which
	// the routes compare with the row's tag as they do any other tagger's.
	Expected(tag string) (quarry.Expectation, bool)
}

// ErrNoTag is a read that does not hold all its tagger reads (a relation
// cut at its cap): the row has no tag, so its answers send no ETag, and
// If-Match holds for it only as "*".
var ErrNoTag = errors.New("the read does not hold the row's whole state")

// TagFunc is a Tagger that names a row by its columns alone.
type TagFunc[T any] func(item T) (string, error)

// Reads reads the row alone.
func (f TagFunc[T]) Reads() []quarry.GetOption { return nil }

// Tag is f of the row's item.
func (f TagFunc[T]) Tag(row quarry.Row[T]) (string, error) {
	tag, err := f(row.Item)
	return tag, err
}

// The routes, Tag and Conditional run without the row type, so that only
// the conversion of a Tagger and of a write's resource is compiled for each
// row type an application serves.

// rowTagger is a Tagger without its row type (untypedTagger): the rows it
// names are quarry.Row[any] whose Item is a *T.
type rowTagger struct {
	// rowType is the Tagger's T, and source the Tagger's own type, which
	// Routes names when T is not its resource's.
	rowType reflect.Type
	source  reflect.Type
	reads   func() []quarry.GetOption
	tag     func(row quarry.Row[any]) (string, error)
	// expecter is the Tagger as an Expecter, nil for one that is none.
	expecter Expecter
}

// untypedTagger is tagger without its row type; nil for a nil tagger.
func untypedTagger[T any](tagger Tagger[T]) *rowTagger {
	if tagger == nil {
		return nil
	}
	tag := func(row quarry.Row[any]) (string, error) {
		item := row.Item.(*T)
		typed := quarry.Row[T]{
			Item: *item, Relations: row.Relations, Truncated: row.Truncated,
			PathRelations: row.PathRelations, PathTruncated: row.PathTruncated, Expanded: row.Expanded,
		}
		named, err := tagger.Tag(typed)
		return named, err
	}
	expecter, _ := tagger.(Expecter)
	untyped := &rowTagger{rowType: reflect.TypeFor[T](), source: reflect.TypeOf(tagger), reads: tagger.Reads, tag: tag, expecter: expecter}
	return untyped
}

// expected is what a row must hold for p to hold for it, when a write can be
// held to that alone: p is an If-Match of one strong tag that names a value of
// the row's columns (Expecter).
func (t *rowTagger) expected(p preconditions) (quarry.Expectation, bool) {
	if t == nil || t.expecter == nil || p.hasNoneMatch || p.match.any || len(p.match.tags) != 1 {
		return quarry.Expectation{}, false
	}
	named := p.match.tags[0]
	if named.weak {
		return quarry.Expectation{}, false
	}
	expectation, ok := t.expecter.Expected(strings.Trim(named.tag, `"`))
	return expectation, ok
}

// named is the entity-tag of row as t names it.
func (t *rowTagger) named(row quarry.Row[any]) (string, error) {
	tag, err := t.tag(row)
	if err != nil {
		err = fmt.Errorf("exchange: tagging a row: %w", err)
		return "", err
	}
	etag, err := entityTag(tag)
	if err != nil {
		err = fmt.Errorf("exchange: tagging a row: %w", err)
		return "", err
	}
	return etag, nil
}

// rowOf is got, a get's row, as the row a get answers and a tagger names.
func rowOf(got engine.GotRow) quarry.Row[any] {
	row := quarry.Row[any]{
		Item: got.Item, Relations: got.Relations, Truncated: got.Truncated,
		PathRelations: got.PathRelations, PathTruncated: got.PathTruncated, Expanded: got.Expanded,
	}
	return row
}

// Tag is the ETag of item, a row in on scope wrote, as tagger names its
// state: tagger's tag of item itself when it reads the columns alone, and
// otherwise of the row read again on in, under scope, with what it reads;
// "" when the read does not hold the row's whole state (ErrNoTag).
// Call it in the write's transaction (Conditional), so the tag names the
// state the write left, whatever commits after. It is "" without a tagger, or
// when in reaches no row of item's key.
//
// An error is tagger's, or the read's. Return it from the write, and
// Conditional undoes the write: a row tagger cannot name is not stored.
func Tag[T any](ctx context.Context, in *quarry.Resource[T], scope quarry.Scope, tagger Tagger[T], item T) (string, error) {
	if tagger == nil {
		return "", nil
	}
	etag, err := tagRow(ctx, engine.Of(in.Table()), scope, untypedTagger(tagger), &item)
	return etag, err
}

// tagRow is Tag of item, a *T in wrote under scope.
func tagRow(ctx context.Context, in *engine.Resource, scope quarry.Scope, tagger *rowTagger, item any) (string, error) {
	if tagger == nil {
		return "", nil
	}
	reads := tagger.reads()
	if len(reads) == 0 {
		tag, err := tagger.named(quarry.Row[any]{Item: item})
		if errors.Is(err, ErrNoTag) {
			return "", nil
		}
		return tag, err
	}
	key, err := in.Key(item)
	if err != nil {
		return "", err
	}
	got, err := in.Core.GetOne(ctx, nil, key, engine.Scope(scope), reads, false)
	if errors.Is(err, quarry.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	row := rowOf(got)
	tag, err := tagger.named(row)
	if errors.Is(err, ErrNoTag) {
		return "", nil
	}
	return tag, err
}

// compare holds the row of key, read on in under scope with a lock, to p
// for a request of method: the row must exist, and p hold for its tag.
func compare(ctx context.Context, in *engine.Resource, key quarry.Key, scope quarry.Scope, tagger *rowTagger, method string, p preconditions) error {
	opts := []quarry.GetOption{quarry.ForUpdate()}
	if tagger != nil {
		opts = append(opts, tagger.reads()...)
	}
	got, err := in.Core.GetOne(ctx, nil, key, engine.Scope(scope), opts, false)
	if err != nil {
		return err
	}
	etag := ""
	if tagger != nil {
		row := rowOf(got)
		etag, err = tagger.named(row)
	}
	if errors.Is(err, ErrNoTag) {
		etag, err = "", nil
	}
	if err != nil {
		return err
	}
	verdict := p.evaluate(method, etag)
	if verdict != proceed {
		err = preconditionFailed()
		return err
	}
	return nil
}
