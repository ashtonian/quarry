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

// Key names one row: a value per key column, in key order (the schema
// document's key), each written as client.ItemPath writes it, so
// Key{"w1", "a/b"} is the row below the collection at w1/a%2Fb.
type Key []any

// idsParam is the query parameter a batch patch names its rows in: the
// server application's, as quarry's TypeScript SDK and example server spell it.
const idsParam = "id[]"

// Patch applies the merge patch (RFC 7396) patch to the row key names: a
// PATCH of the row's path with patch as its JSON body, under the
// preconditions opts set (IfMatch). Its answer holds the row as the update
// left it, and its ETag. A key the scope reaches no row with is a
// *client.Error matching client.CodeNotFound.
func (c *Client[T, C, P]) Patch(ctx context.Context, key Key, patch P, opts ...WriteOption) (client.PatchAnswer[T], error) {
	var answer client.PatchAnswer[T]
	err := c.collection.patchRow(ctx, key, mergePatch(&patch), opts, &answer, &answer.ETag)
	if err != nil {
		return client.PatchAnswer[T]{}, err
	}
	return answer, nil
}

// PatchOps applies the JSON Patch (RFC 6902) document ops to the row key
// names, sent as application/json-patch+json: the operations client builds
// (client.Replace, client.Append, a client.Relation's membership
// operations), under the preconditions opts set, as Patch applies a merge
// patch. An operation's build error (client.Operation.Err) fails the call
// before anything is sent.
func (c *Client[T, C, P]) PatchOps(ctx context.Context, key Key, ops []client.Operation, opts ...WriteOption) (client.PatchAnswer[T], error) {
	var answer client.PatchAnswer[T]
	err := c.collection.patchRow(ctx, key, jsonPatch(ops), opts, &answer, &answer.ETag)
	if err != nil {
		return client.PatchAnswer[T]{}, err
	}
	return answer, nil
}

// PatchMany applies the merge patch patch to the rows ids name: a PATCH of
// the collection with an id[] parameter per id, each the one value of a key
// of one column, written as Patch writes a key value. The answer's Updated
// holds the rows the patch matched and its Failed the ids the server
// reports updated no row. The ids travel in the URL whatever
// Config.MaxURLLength says: the route has no body form for them.
//
// Under a Prefer: return=minimal that the transport of NewAPI's
// *http.Client adds, the server leaves the rows out: Updated is empty whatever the patch wrote,
// and Failed still holds the ids that updated no row.
//
// A server that requires preconditions answers a batch without one 428
// (client.CodePreconditionRequired): IfMatch("*") writes the rows whatever
// their state. To hold a row to the state you read, write it with Patch.
func (c *Client[T, C, P]) PatchMany(ctx context.Context, ids []any, patch P, opts ...WriteOption) (client.PatchAnswer[T], error) {
	var answer client.PatchAnswer[T]
	err := c.collection.patchRows(ctx, ids, mergePatch(&patch), opts, &answer, &answer.ETag)
	if err != nil {
		return client.PatchAnswer[T]{}, err
	}
	return answer, nil
}

// PatchManyOps applies the JSON Patch document ops to the rows ids name, as
// PatchMany applies a merge patch.
func (c *Client[T, C, P]) PatchManyOps(ctx context.Context, ids []any, ops []client.Operation, opts ...WriteOption) (client.PatchAnswer[T], error) {
	var answer client.PatchAnswer[T]
	err := c.collection.patchRows(ctx, ids, jsonPatch(ops), opts, &answer, &answer.ETag)
	if err != nil {
		return client.PatchAnswer[T]{}, err
	}
	return answer, nil
}

// patchBody is a patch's body, its media type and its check against a schema
// document, or the error encoding it.
type patchBody struct {
	data        []byte
	contentType string
	check       func(*client.Schema) error
	err         error
}

// mergePatch is the body of the merge patch patch, a pointer to a client's P.
func mergePatch(patch any) patchBody {
	data, err := json.Marshal(patch)
	if err != nil {
		err = fmt.Errorf("encoding the merge patch: %w", err)
	}
	check := func(schema *client.Schema) error {
		refused := schema.CheckMergePatch(json.RawMessage(data))
		return refused
	}
	body := patchBody{data: data, contentType: jsonMediaType, check: check, err: err}
	return body
}

// jsonPatch is the body of the JSON Patch document of ops: [] for none,
// which the server reads as a patch that changes nothing.
func jsonPatch(ops []client.Operation) patchBody {
	if ops == nil {
		ops = []client.Operation{}
	}
	data, err := json.Marshal(ops)
	if err != nil {
		err = fmt.Errorf("encoding the JSON Patch document: %w", err)
	}
	check := func(schema *client.Schema) error {
		refused := schema.CheckJSONPatch(ops)
		return refused
	}
	body := patchBody{data: data, contentType: jsonPatchMediaType, check: check, err: err}
	return body
}

// patchRow patches the row key names with body under opts into answer, a
// *client.PatchAnswer of the caller's row type, and its entity-tag into
// etag.
func (c *Collection) patchRow(ctx context.Context, key Key, body patchBody, opts []WriteOption, answer any, etag *string) error {
	if body.err != nil {
		err := fmt.Errorf("resource: patching %s: %w", c.path, body.err)
		return err
	}
	r, err := c.rowRequest(http.MethodPatch, key, "", opts)
	if err != nil {
		err = fmt.Errorf("resource: patching %s: %w", c.path, err)
		return err
	}
	err = c.checks.run(ctx, body.check)
	if err != nil {
		err = fmt.Errorf("resource: patching %s: %w", c.path, err)
		return err
	}
	r.body = body.data
	r.contentType = body.contentType
	err = c.patch(ctx, r, answer, etag)
	return err
}

// patchRows patches the rows ids name with body, as patchRow patches one.
func (c *Collection) patchRows(ctx context.Context, ids []any, body patchBody, opts []WriteOption, answer any, etag *string) error {
	if body.err != nil {
		err := fmt.Errorf("resource: patching %s: %w", c.path, body.err)
		return err
	}
	r, err := c.rowsRequest(http.MethodPatch, ids, opts)
	if err != nil {
		err = fmt.Errorf("resource: patching %s: %w", c.path, err)
		return err
	}
	err = c.checks.run(ctx, body.check)
	if err != nil {
		err = fmt.Errorf("resource: patching %s: %w", c.path, err)
		return err
	}
	r.body = body.data
	r.contentType = body.contentType
	err = c.patch(ctx, r, answer, etag)
	return err
}

// idsQuery is the query naming the rows of a batch: an id[] parameter per
// id, each the one value of a key of one column. A batch of no ids is
// refused, since its request would address the collection itself.
func idsQuery(ids []any) (url.Values, error) {
	if len(ids) == 0 {
		err := errors.New("a batch names at least one id; one of none would address the collection itself")
		return nil, err
	}
	texts := make([]string, len(ids))
	for i, id := range ids {
		text, err := idText(id)
		if err != nil {
			err = fmt.Errorf("id %d: %w", i, err)
			return nil, err
		}
		texts[i] = text
	}
	q := url.Values{idsParam: texts}
	return q, nil
}

// idText is a batch id's text: the key text client.ItemPath writes, which
// it escapes as one path segment and refuses where no segment carries it.
func idText(id any) (string, error) {
	segment, err := client.ItemPath(id)
	if err != nil {
		return "", err
	}
	text, err := url.PathUnescape(segment)
	if err != nil {
		err = errors.Join(client.ErrKeyValue, err)
		return "", err
	}
	return text, nil
}

// patch sends r, a write that leaves its rows in place, and reads its
// answer into answer and the ETag a one-row write's answer sends into etag.
func (c *Collection) patch(ctx context.Context, r request, answer any, etag *string) error {
	shape := patchShape
	if r.batch {
		shape = patchManyShape
	}
	header, err := c.api.call(ctx, r, answer, shape)
	if err != nil {
		return err
	}
	*etag = header.Get("ETag")
	return nil
}
