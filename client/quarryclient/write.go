package quarryclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/ashtonian/quarry/client"
)

// WriteOption sets a precondition of a write.
type WriteOption func(*writeOptions)

type writeOptions struct {
	ifMatch []string
}

// ErrNoETag is IfMatch given no entity-tag. A row read from routes that tag
// no rows has none (client.Row.ETag is ""), and no tag a request names
// matches such a row; IfMatch("*") asserts only that it exists.
var ErrNoETag = errors.New("resource: IfMatch names no entity-tag")

// IfMatch writes the row only while it holds the state etag names: an ETag
// a read or a write of it answered (client.Row.ETag, client.PatchAnswer.ETag),
// sent as given in If-Match, or "*" for any state of a row that exists. A
// row in another state is refused 412 (client.CodePreconditionFailed) with
// nothing written; a server that requires preconditions answers a write
// without one 428 (client.CodePreconditionRequired). Given more than once,
// the write holds while the row is in any of the states named. "" fails
// the call with ErrNoETag before anything is sent.
//
// A write of several rows (PatchMany, PatchManyOps, DeleteMany) has no one
// state an ETag could name: it holds only under "*", which a server that
// requires preconditions needs of it, and is refused 412 under an ETag.
func IfMatch(etag string) WriteOption {
	ifMatch := func(o *writeOptions) { o.ifMatch = append(o.ifMatch, etag) }
	return ifMatch
}

// preconditions are the header fields opts set.
func preconditions(opts []WriteOption) (http.Header, error) {
	var o writeOptions
	for _, opt := range opts {
		opt(&o)
	}
	header := http.Header{}
	for _, etag := range o.ifMatch {
		if etag == "" {
			return nil, ErrNoETag
		}
		header.Add("If-Match", etag)
	}
	return header, nil
}

// Get is the row key names, with what p asks of it: a GET of the row's path
// with p as its query (client.GetParams.Values). Its ETag is the row's
// entity-tag. A key the scope reaches no row with is a *client.Error
// matching client.CodeNotFound.
func (c *Client[T, C, P]) Get(ctx context.Context, key Key, p client.GetParams) (client.Row[T], error) {
	var row client.Row[T]
	err := c.collection.get(ctx, key, p, &row, &row.ETag)
	if err != nil {
		return client.Row[T]{}, err
	}
	return row, nil
}

// get is Client.Get into row, a *client.Row of the caller's row type, and
// its entity-tag into etag.
func (c *Collection) get(ctx context.Context, key Key, p client.GetParams, row any, etag *string) error {
	r, err := c.rowRequest(http.MethodGet, key, "", nil)
	if err != nil {
		err = fmt.Errorf("resource: getting a row of %s: %w", c.path, err)
		return err
	}
	r.url = withQuery(r.url, p.Values())
	header, err := c.api.call(ctx, r, row, rowShape)
	if err != nil {
		return err
	}
	*etag = header.Get("ETag")
	return nil
}

// CreateOption configures a create (Create, CreateMany).
type CreateOption func(*createOptions)

type createOptions struct {
	target     string
	resolution Resolution
}

// Resolution is what a create that names a conflict target (OnConflict)
// does with a row that conflicts on it.
type Resolution string

const (
	// Merge writes each of the row's members into the existing row whole,
	// as a replace writes it; members the row does not name keep their
	// stored values. It reports the row in client.CreateAnswer.Updated
	// when that changes it and in Existing when it does not. The server
	// serves it only beside its update operation.
	Merge Resolution = "merge"
	// Skip leaves the existing row as it stands, reporting it in
	// client.CreateAnswer.Existing.
	Skip Resolution = "skip"
)

// KeyConflict is the conflict target of the resource's key (OnConflict).
const KeyConflict = "$key"

// ErrConflictTarget is OnConflict given no target or a resolution other
// than Merge and Skip.
var ErrConflictTarget = errors.New("resource: OnConflict names a target and Merge or Skip")

// OnConflict makes a create resolve a row that conflicts on target, a
// unique constraint the schema document lists (client.Schema.Unique) or
// KeyConflict, as resolution says rather than fail: the query parameters
// on_conflict and resolution. The answer then holds, beside the rows the
// create made, the existing rows it merged into or left, and each row's
// position among the bodies (client.CreateAnswer.Indexes). A target the
// resource does not declare, and Merge on a resource that serves no update,
// is client.CodeInvalidListParam; a target that does not hold the tenant
// column client.CodeConflictTargetUnscoped, one holding a column the
// server fills client.CodeConflictTargetFilled, and one the database
// resolves no conflict on client.CodeConflictTargetUnusable. A row that
// conflicts with a row the caller's scope does not reach is
// client.CodeConflict, as for a plain create. An empty target or another resolution fails the call with
// ErrConflictTarget before anything is sent.
func OnConflict(target string, resolution Resolution) CreateOption {
	onConflict := func(o *createOptions) {
		o.target = target
		o.resolution = resolution
	}
	return onConflict
}

// createQuery is the query string opts name; nil for none.
func createQuery(opts []CreateOption) (url.Values, error) {
	var o createOptions
	for _, opt := range opts {
		opt(&o)
	}
	if len(opts) == 0 {
		return nil, nil
	}
	if o.target == "" || (o.resolution != Merge && o.resolution != Skip) {
		return nil, ErrConflictTarget
	}
	query := url.Values{"on_conflict": {o.target}, "resolution": {string(o.resolution)}}
	return query, nil
}

// Create writes the row body describes: a POST of the collection with body
// as its JSON. The body must encode as one object, checked before any
// request is sent. The answer holds the row as the create wrote it, its ETag
// and its Location. A key or a unique value another row holds is a
// *client.Error matching client.CodeConflict, its details naming a declared
// constraint, unless OnConflict resolves it: the answer then holds the row
// in Updated or Existing, its ETag, and no Location.
func (c *Client[T, C, P]) Create(ctx context.Context, body C, opts ...CreateOption) (client.CreateAnswer[T], error) {
	var answer client.CreateAnswer[T]
	err := c.collection.create(ctx, &body, false, opts, &answer, &answer.ETag, &answer.Location)
	if err != nil {
		return client.CreateAnswer[T]{}, err
	}
	return answer, nil
}

// CreateMany writes the rows bodies describe, all or none: a POST of the
// collection with bodies as a JSON array. The answer holds the rows in
// bodies' order. A one-row batch can carry that row's ETag and, for a
// newly created row, Location. A batch past the server's
// MaxRows is client.CodeTooManyCreateRows, and one whose rows share a key or
// a unique value, OnConflict's target among them,
// client.CodeDuplicateBatchRows; a refused row is named by the error's
// Index.
func (c *Client[T, C, P]) CreateMany(ctx context.Context, bodies []C, opts ...CreateOption) (client.CreateAnswer[T], error) {
	if len(bodies) == 0 {
		err := fmt.Errorf("resource: creating in %s: a batch create names at least one row", c.collection.path)
		return client.CreateAnswer[T]{}, err
	}
	var answer client.CreateAnswer[T]
	err := c.collection.create(ctx, bodies, true, opts, &answer, &answer.ETag, &answer.Location)
	if err != nil {
		return client.CreateAnswer[T]{}, err
	}
	return answer, nil
}

// create posts sent, a pointer to a single object or a batch, under opts, and reads the answer into answer, a *client.CreateAnswer of the
// caller's row type, its entity-tag into etag and its Location into
// location.
func (c *Collection) create(ctx context.Context, sent any, batch bool, opts []CreateOption, answer any, etag, location *string) error {
	data, err := json.Marshal(sent)
	if err != nil {
		err = fmt.Errorf("resource: creating in %s: encoding the body: %w", c.path, err)
		return err
	}
	if !batch && data[0] != '{' {
		err = fmt.Errorf("resource: creating in %s: Create requires one JSON object, use CreateMany for a batch", c.path)
		return err
	}
	query, err := createQuery(opts)
	if err != nil {
		err = fmt.Errorf("resource: creating in %s: %w", c.path, err)
		return err
	}
	err = c.checks.run(ctx, func(schema *client.Schema) error {
		refused := schema.CheckCreate(json.RawMessage(data))
		return refused
	})
	if err != nil {
		err = fmt.Errorf("resource: creating in %s: %w", c.path, err)
		return err
	}
	answerShape := createShape
	if query != nil {
		answerShape = upsertShape
	}
	r := request{method: http.MethodPost, url: withQuery(c.url, query), body: data, contentType: jsonMediaType}
	header, err := c.api.call(ctx, r, answer, answerShape)
	if err != nil {
		return err
	}
	*etag = header.Get("ETag")
	*location = header.Get("Location")
	return nil
}

// Replace writes row whole over the row key names: a PUT of the row's path
// with row as its JSON, the row as a get answers it. A writable member row
// leaves out is reset to its default; a member the replace does not write
// (the key, a create-only or server member) holds the stored value or is
// client.CodeStoredValueDiffers. The answer holds the row as the replace
// left it, and its ETag.
func (c *Client[T, C, P]) Replace(ctx context.Context, key Key, row T, opts ...WriteOption) (client.PatchAnswer[T], error) {
	var answer client.PatchAnswer[T]
	err := c.collection.replace(ctx, key, &row, opts, &answer, &answer.ETag)
	if err != nil {
		return client.PatchAnswer[T]{}, err
	}
	return answer, nil
}

// replace is Client.Replace of row, a pointer to one, into answer, a
// *client.PatchAnswer of the caller's row type, and its entity-tag into etag.
func (c *Collection) replace(ctx context.Context, key Key, row any, opts []WriteOption, answer any, etag *string) error {
	data, err := json.Marshal(row)
	if err != nil {
		err = fmt.Errorf("resource: replacing a row of %s: encoding the row: %w", c.path, err)
		return err
	}
	r, err := c.rowRequest(http.MethodPut, key, "", opts)
	if err != nil {
		err = fmt.Errorf("resource: replacing a row of %s: %w", c.path, err)
		return err
	}
	err = c.checks.run(ctx, func(schema *client.Schema) error {
		refused := schema.CheckReplace(json.RawMessage(data))
		return refused
	})
	if err != nil {
		err = fmt.Errorf("resource: replacing a row of %s: %w", c.path, err)
		return err
	}
	r.body = data
	r.contentType = jsonMediaType
	err = c.patch(ctx, r, answer, etag)
	return err
}

// Delete deletes the row key names: a DELETE of the row's path. The answer
// holds the row as it was deleted; a resource with a deleted column keeps
// it, soft-deleted, for Restore.
func (c *Client[T, C, P]) Delete(ctx context.Context, key Key, opts ...WriteOption) (client.DeleteAnswer[T], error) {
	var answer client.DeleteAnswer[T]
	err := c.collection.deleteRow(ctx, key, opts, &answer)
	if err != nil {
		return client.DeleteAnswer[T]{}, err
	}
	return answer, nil
}

// deleteRow is Client.Delete into answer, a *client.DeleteAnswer of the
// caller's row type.
func (c *Collection) deleteRow(ctx context.Context, key Key, opts []WriteOption, answer any) error {
	r, err := c.rowRequest(http.MethodDelete, key, "", opts)
	if err != nil {
		err = fmt.Errorf("resource: deleting a row of %s: %w", c.path, err)
		return err
	}
	_, err = c.api.call(ctx, r, answer, deleteShape)
	return err
}

// DeleteMany deletes the rows ids name: a DELETE of the collection with an
// id[] parameter per id, written as PatchMany writes them. The answer's
// Deleted holds the rows deleted and its Failed the ids the server reports
// reached no row. Prefer: return=minimal leaves the rows out of it as it
// does of PatchMany's. opts are as PatchMany takes them.
func (c *Client[T, C, P]) DeleteMany(ctx context.Context, ids []any, opts ...WriteOption) (client.DeleteAnswer[T], error) {
	var answer client.DeleteAnswer[T]
	err := c.collection.deleteRows(ctx, ids, opts, &answer)
	if err != nil {
		return client.DeleteAnswer[T]{}, err
	}
	return answer, nil
}

// deleteRows is Client.DeleteMany into answer, as deleteRow is Delete.
func (c *Collection) deleteRows(ctx context.Context, ids []any, opts []WriteOption, answer any) error {
	r, err := c.rowsRequest(http.MethodDelete, ids, opts)
	if err != nil {
		err = fmt.Errorf("resource: deleting rows of %s: %w", c.path, err)
		return err
	}
	_, err = c.api.call(ctx, r, answer, deleteManyShape)
	return err
}

// Restore brings back the soft-deleted row key names: a POST of the row's
// path and /restore. The answer holds the row as restored, and its ETag. It
// takes no precondition: no response carries a deleted row's tag, so no tag
// a client holds names its state.
func (c *Client[T, C, P]) Restore(ctx context.Context, key Key) (client.PatchAnswer[T], error) {
	var answer client.PatchAnswer[T]
	err := c.collection.restore(ctx, key, &answer, &answer.ETag)
	if err != nil {
		return client.PatchAnswer[T]{}, err
	}
	return answer, nil
}

// restore is Client.Restore into answer, as replace is Replace.
func (c *Collection) restore(ctx context.Context, key Key, answer any, etag *string) error {
	r, err := c.rowRequest(http.MethodPost, key, "restore", nil)
	if err != nil {
		err = fmt.Errorf("resource: restoring a row of %s: %w", c.path, err)
		return err
	}
	err = c.patch(ctx, r, answer, etag)
	return err
}

// rowRequest is a request of method to the row key names, or to below below
// it, under the preconditions opts set.
func (c *Collection) rowRequest(method string, key Key, below string, opts []WriteOption) (request, error) {
	item, err := client.ItemPath(key...)
	if err != nil {
		return request{}, err
	}
	header, err := preconditions(opts)
	if err != nil {
		return request{}, err
	}
	r := request{method: method, url: joinURL(c.url, item, below), header: header}
	return r, nil
}

// rowsRequest is a request of method to the rows ids name, under the
// preconditions opts set.
func (c *Collection) rowsRequest(method string, ids []any, opts []WriteOption) (request, error) {
	q, err := idsQuery(ids)
	if err != nil {
		return request{}, err
	}
	header, err := preconditions(opts)
	if err != nil {
		return request{}, err
	}
	r := request{method: method, url: withQuery(c.url, q), header: header, batch: true}
	return r, nil
}
