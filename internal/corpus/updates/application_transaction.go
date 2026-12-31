//go:build integration

package updates

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/rowtag"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
)

// The cases of an application whose own statement commits with a write of
// gadgets: a route's, in the transaction the application runs it in
// (exchange.WithTransaction), and its own handler's (exchange.Conditional).

// outbox is an application that inserts a row of its own, in the table
// outbox, beside each write a route of gadgets makes.
type outbox struct {
	b    kit.SQLBackend
	db   *sql.DB
	res  *quarry.Resource[quarrytest.Gadget]
	tags exchange.Tagger[quarrytest.Gadget]
	// refuse is the error the application returns once its row is inserted.
	refuse error
	// calls is how often a transaction of the application's ran, and given
	// what each run's write gave it.
	calls int
	given []exchange.Written[quarrytest.Gadget]
}

// gadgetName is the constraint that holds a tenant's names distinct.
const gadgetName = "gadgets_tenant_name"

func newOutbox(t *testing.T, b kit.SQLBackend) *outbox {
	t.Helper()
	provider, db := kit.LoadGadgets(t, b)
	dbtest.Exec(t, db, `CREATE TABLE outbox (id TEXT PRIMARY KEY)`, `CREATE UNIQUE INDEX `+gadgetName+` ON gadgets (tenant_id, name)`)
	definition := gadgetDefinition(quarry.ClientKeys(), quarry.VersionColumn("version"), quarry.Unique(gadgetName, "tenant_id", "name"))
	res, err := definition.Bind(provider)
	require.NoError(t, err)
	digest, err := rowtag.Digest(res)
	require.NoError(t, err)
	box := &outbox{b: b, db: db, res: res, tags: digest}
	return box
}

// versioned names the outbox's rows by their version, which a write's own
// statement holds to If-Match, where a digest is compared under the row's
// lock.
func (o *outbox) versioned(t *testing.T) {
	t.Helper()
	version, err := rowtag.Version(o.res)
	require.NoError(t, err)
	o.tags = version
}

// routes are gadgets' routes, each write in transact's transaction.
func (o *outbox) routes(t *testing.T, transact exchange.TransactFunc[quarrytest.Gadget], opts ...exchange.Option) []exchange.Route {
	t.Helper()
	scopeOf := func(context.Context, exchange.Request) (quarry.Scope, error) {
		scope := quarry.Scope{Tenant: "t1"}
		return scope, nil
	}
	routes, err := exchange.Routes(o.res, scopeOf, append(opts, exchange.WithTransaction(transact))...)
	require.NoError(t, err)
	return routes
}

// transact is the application's transaction, the provider's.
func (o *outbox) transact(ctx context.Context, _ exchange.Request, write exchange.WriteFunc[quarrytest.Gadget]) error {
	err := o.res.Table().Provider().Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
		err := o.record(ctx, tx, write)
		return err
	})
	return err
}

// record runs write in tx and inserts the application's row beside it, its
// id the run's number.
func (o *outbox) record(ctx context.Context, tx *quarry.Tx, write exchange.WriteFunc[quarrytest.Gadget]) error {
	o.calls++
	written, err := write(ctx, tx)
	if err != nil {
		return err
	}
	o.given = append(o.given, written)
	err = o.b.Opener.Exec(ctx, tx, fmt.Sprintf(`INSERT INTO outbox (id) VALUES ('run %d')`, o.calls))
	if err != nil {
		return err
	}
	return o.refuse
}

// sent are the application's rows, and stored what gadgets and its tags
// hold.
func (o *outbox) sent(t *testing.T) [][]any {
	t.Helper()
	rows := o.b.TableRows(t, o.db, "outbox", "id")
	return rows
}

func (o *outbox) stored(t *testing.T) []any {
	t.Helper()
	gadgets := o.b.TableRows(t, o.db, "gadgets", "id", "tenant_id", "name", "rank", "version", "updated_at", "deleted_at")
	tags := o.b.TableRows(t, o.db, "gadget_tags", "gadget_id", "tag_id", "tenant_id")
	stored := []any{gadgets, tags}
	return stored
}

// serve is what the route of routes at path answers req, or leaves to the
// application.
func (o *outbox) serve(t *testing.T, routes []exchange.Route, path string, req exchange.Request) (exchange.Response, error) {
	t.Helper()
	for _, route := range routes {
		if route.Method == req.Method && route.Path == path {
			res, err := route.Serve(t.Context(), req)
			return res, err
		}
	}
	require.Failf(t, "no route", "%s %q", req.Method, path)
	return exchange.Response{}, nil
}

// routeWrite is a write of gadgets' routes, and what the application is
// given of it.
type routeWrite struct {
	name      string
	operation quarry.Operation
	method    string
	path      string
	params    []string
	query     url.Values
	body      string
	// tagged sends If-Match naming g1's tag.
	tagged bool
	// status answers it under Prefer: return=representation.
	status int
	// rows are the ids of the rows the application is given, by the part of
	// the result that holds them, and missing its missing keys.
	rows    map[string][]string
	missing []quarry.Key
}

// request is the write's request under Prefer: return=prefer.
func (w routeWrite) request(etag, prefer string) exchange.Request {
	header := textproto.MIMEHeader{"Prefer": {"return=" + prefer}}
	if w.tagged {
		header["If-Match"] = []string{etag}
	}
	req := exchange.Request{Method: w.method, Collection: "/gadgets", Params: w.params, Query: w.query, Header: header}
	if w.body != "" {
		req.Media, req.Body = "application/json", strings.NewReader(w.body)
	}
	if w.method == http.MethodPatch {
		req.Media = "application/merge-patch+json"
	}
	return req
}

// routeWrites are the writes a route table makes: one row and a batch, each
// verb, with a precondition and with a conflict target.
func routeWrites() []routeWrite {
	batch := url.Values{exchange.ParamIDs: {"g1", "g2", "zz"}}
	conflict := func(resolution string) url.Values {
		query := url.Values{exchange.ParamOnConflict: {gadgetName}, exchange.ParamResolution: {resolution}}
		return query
	}
	missing := []quarry.Key{{"zz"}}
	writes := []routeWrite{
		{name: "create", operation: quarry.OperationCreate, method: http.MethodPost, body: `{"id":"g9","name":"nine","rank":1}`,
			status: http.StatusCreated, rows: map[string][]string{"created": {"g9"}}},
		{name: "create of several", operation: quarry.OperationCreate, method: http.MethodPost, body: `[{"id":"g8","name":"eight","rank":1},{"id":"g9","name":"nine","rank":1}]`,
			status: http.StatusCreated, rows: map[string][]string{"created": {"g8", "g9"}}},
		{name: "create merging on conflict", operation: quarry.OperationCreate, method: http.MethodPost, query: conflict(exchange.ResolutionMerge), body: `{"id":"g1","name":"one","rank":5}`,
			status: http.StatusOK, rows: map[string][]string{"merged": {"g1"}}},
		{name: "create skipping on conflict", operation: quarry.OperationCreate, method: http.MethodPost, query: conflict(exchange.ResolutionSkip), body: `{"id":"g1","name":"one","rank":5}`,
			status: http.StatusOK, rows: map[string][]string{"existing": {"g1"}}},
		{name: "replace", operation: quarry.OperationReplace, method: http.MethodPut, path: "{id}", params: []string{"g1"}, body: `{"id":"g1","name":"put","rank":2,"tags":[]}`,
			status: http.StatusOK, rows: map[string][]string{"changed": {"g1"}}},
		{name: "patch", operation: quarry.OperationUpdate, method: http.MethodPatch, path: "{id}", params: []string{"g1"}, body: `{"name":"patched","tags":["blue"]}`,
			status: http.StatusOK, rows: map[string][]string{"changed": {"g1"}}},
		{name: "patch of nothing", operation: quarry.OperationUpdate, method: http.MethodPatch, path: "{id}", params: []string{"g1"}, body: `{}`,
			status: http.StatusOK, rows: map[string][]string{"unchanged": {"g1"}}},
		{name: "patch under If-Match", operation: quarry.OperationUpdate, method: http.MethodPatch, path: "{id}", params: []string{"g1"}, body: `{"name":"held"}`, tagged: true,
			status: http.StatusOK, rows: map[string][]string{"changed": {"g1"}}},
		{name: "delete", operation: quarry.OperationDelete, method: http.MethodDelete, path: "{id}", params: []string{"g1"},
			status: http.StatusOK, rows: map[string][]string{"deleted": {"g1"}}},
		{name: "delete under If-Match", operation: quarry.OperationDelete, method: http.MethodDelete, path: "{id}", params: []string{"g1"}, tagged: true,
			status: http.StatusOK, rows: map[string][]string{"deleted": {"g1"}}},
		{name: "restore", operation: quarry.OperationRestore, method: http.MethodPost, path: "{id}/restore", params: []string{"g3"},
			status: http.StatusOK, rows: map[string][]string{"changed": {"g3"}}},
		{name: "batch patch", operation: quarry.OperationUpdate, method: http.MethodPatch, query: batch, body: `{"rank":9}`,
			status: http.StatusOK, rows: map[string][]string{"changed": {"g1", "g2"}}, missing: missing},
		{name: "batch delete", operation: quarry.OperationDelete, method: http.MethodDelete, query: batch,
			status: http.StatusOK, rows: map[string][]string{"deleted": {"g1", "g2"}}, missing: missing},
	}
	return writes
}

// requireGiven requires written to be what the application is given of w:
// its operation, its scope, and its rows by the part that holds them.
func (w routeWrite) requireGiven(t *testing.T, written exchange.Written[quarrytest.Gadget]) {
	t.Helper()
	assert.Equal(t, w.operation, written.Operation)
	assert.Equal(t, quarry.Scope{Tenant: "t1"}, written.Scope)
	parts := map[string][]quarrytest.Gadget{
		"created": written.Create.Created, "merged": written.Create.Updated, "existing": written.Create.Existing,
		"changed": written.Update.Changed, "unchanged": written.Update.Unchanged, "deleted": written.Delete.Deleted,
	}
	rows := make(map[string][]string)
	for part, items := range parts {
		if len(items) > 0 {
			rows[part] = kit.SortedIDs(items, func(g quarrytest.Gadget) string { return g.ID })
		}
	}
	assert.Equal(t, w.rows, rows)
	missing := slices.Concat(written.Update.Missing, written.Delete.Missing)
	assert.Equal(t, w.missing, missing)
}

// applicationsRowCommitsWithTheWrite: every write a route makes runs in the
// transaction the application begins, which commits a row of the
// application's own with it: under a tagger and without one, held to
// If-Match, of a batch and on a conflict. Before the commit the application
// is given the operation, the scope and the rows, whatever Prefer asks the
// answer to hold, and its error leaves neither its row nor the write: it is
// answered with its problem when quarry codes it, and is the application's
// own to answer otherwise.
func applicationsRowCommitsWithTheWrite(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, tagger := range []string{"none", "digest", "version"} {
			for _, write := range routeWrites() {
				if write.tagged && tagger == "none" {
					continue
				}
				t.Run(fmt.Sprintf("%s, tagger %s", write.name, tagger), func(t *testing.T) {
					box := newOutbox(t, b)
					if tagger == "version" {
						box.versioned(t)
					}
					var opts []exchange.Option
					if tagger != "none" {
						opts = append(opts, exchange.WithTagger(box.tags))
					}
					routes := box.routes(t, box.transact, opts...)
					etag, err := exchange.Tag(t.Context(), box.res, quarry.Scope{Tenant: "t1"}, box.tags, gadget(t, box.res, "g1"))
					require.NoError(t, err)
					before := box.stored(t)

					box.refuse = errors.New("the outbox is closed")
					res, err := box.serve(t, routes, write.path, write.request(etag, "minimal"))
					require.ErrorIs(t, err, box.refuse, "an error of the application's own is its to answer: %+v", res)
					box.refuse = quarryerr.NewError(quarryerr.CodeForbidden, "")
					res, err = box.serve(t, routes, write.path, write.request(etag, "minimal"))
					require.NoError(t, err)
					kit.RequireProblem(t, res, http.StatusForbidden, quarryerr.CodeForbidden)
					assert.Empty(t, box.sent(t), "the refused writes sent nothing")
					assert.Equal(t, before, box.stored(t), "the refused writes wrote nothing")

					box.refuse = nil
					res, err = box.serve(t, routes, write.path, write.request(etag, "representation"))
					require.NoError(t, err)
					assert.Equal(t, write.status, res.Status, "%#v", res.Body)
					assert.Equal(t, [][]any{{"run 3"}}, box.sent(t), "the application's row commits with the write")
					_, kept := write.rows["existing"]
					_, unchanged := write.rows["unchanged"]
					if !kept && !unchanged {
						assert.NotEqual(t, before, box.stored(t))
					}
					require.Len(t, box.given, 3)
					for _, written := range box.given {
						write.requireGiven(t, written)
					}
				})
			}
		}

		t.Run("a request refused before it writes", func(t *testing.T) {
			box := newOutbox(t, b)
			routes := box.routes(t, box.transact)
			nameless := exchange.Request{Method: http.MethodPost, Media: "application/json", Body: strings.NewReader(`{"id":"g9","name":7}`)}
			res, err := box.serve(t, routes, "", nameless)
			require.NoError(t, err)
			assert.GreaterOrEqual(t, res.Status, http.StatusBadRequest)
			assert.Zero(t, box.calls, "the application is not called")
		})
	})
}

// routesWriteInTheDriversTransaction: the application may begin its
// driver's own transaction and wrap it, and commits it itself.
func routesWriteInTheDriversTransaction(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		box := newOutbox(t, b)
		transact := func(ctx context.Context, _ exchange.Request, write exchange.WriteFunc[quarrytest.Gadget]) (err error) {
			conn, err := box.db.Conn(ctx)
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, conn.Close()) }()
			err = b.Opener.CallerTx(ctx, conn, func(tx *quarry.Tx, _ func(string) ([]string, error)) error {
				recordErr := box.record(ctx, tx, write)
				if recordErr != nil {
					return recordErr
				}
				commitErr := tx.Commit(ctx)
				return commitErr
			})
			return err
		}
		routes := box.routes(t, transact, exchange.WithTagger(box.tags))
		etag, err := exchange.Tag(t.Context(), box.res, quarry.Scope{Tenant: "t1"}, box.tags, gadget(t, box.res, "g1"))
		require.NoError(t, err)

		box.refuse = errors.New("the outbox is closed")
		_, err = box.serve(t, routes, "{id}", patchRequest(etag, `{"name":"refused"}`))
		require.ErrorIs(t, err, box.refuse)
		assert.Empty(t, box.sent(t))
		assert.Equal(t, "one", gadget(t, box.res, "g1").Name)

		box.refuse = nil
		res, err := box.serve(t, routes, "{id}", patchRequest(etag, `{"name":"renamed"}`))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, res.Status, "%#v", res.Body)
		assert.Equal(t, [][]any{{"run 2"}}, box.sent(t))
		assert.Equal(t, "renamed", gadget(t, box.res, "g1").Name)
	})
}

// patchRequest is a merge patch of g1 under If-Match naming etag.
func patchRequest(etag, body string) exchange.Request {
	req := exchange.Request{
		Method: http.MethodPatch, Params: []string{"g1"}, Header: textproto.MIMEHeader{"If-Match": {etag}},
		Media: "application/merge-patch+json", Body: strings.NewReader(body),
	}
	return req
}

// routesAnswerWithTheWritesError: a write that fails in the application's
// transaction is answered with its error though the application, which
// commits what it wrote itself, returns none; the write itself kept nothing.
func routesAnswerWithTheWritesError(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		box := newOutbox(t, b)
		errUntagged := errors.New("the row has no name to tag")
		tags := exchange.TagFunc[quarrytest.Gadget](func(g quarrytest.Gadget) (string, error) {
			if g.Name == "untaggable" {
				return "", errUntagged
			}
			return g.Name, nil
		})
		transact := func(ctx context.Context, _ exchange.Request, write exchange.WriteFunc[quarrytest.Gadget]) error {
			err := box.res.Table().Provider().Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
				_, writeErr := write(ctx, tx)
				require.Error(t, writeErr)
				err := b.Opener.Exec(ctx, tx, `INSERT INTO outbox (id) VALUES ('failed')`)
				return err
			})
			return err
		}
		routes := box.routes(t, transact, exchange.WithTagger[quarrytest.Gadget](tags))
		before := box.stored(t)
		for _, untaggable := range []struct {
			path string
			req  exchange.Request
		}{
			{"{id}", patchRequest("*", `{"name":"untaggable","tags":["blue"]}`)},
			{"", exchange.Request{Method: http.MethodPost, Media: "application/json", Body: strings.NewReader(`{"id":"g9","name":"untaggable","rank":1}`)}},
		} {
			_, err := box.serve(t, routes, untaggable.path, untaggable.req)
			require.ErrorIs(t, err, errUntagged)
			assert.Equal(t, before, box.stored(t), "a write whose row has no tag is undone")
			assert.Equal(t, [][]any{{"failed"}}, box.sent(t), "what the application wrote beside it is not")
			dbtest.Exec(t, box.db, `DELETE FROM outbox`)
		}
		res, err := box.serve(t, routes, "{id}", patchRequest(`"stale"`, `{"name":"refused"}`))
		require.NoError(t, err)
		kit.RequireProblem(t, res, http.StatusPreconditionFailed, quarryerr.CodePreconditionFailed)
		taken := exchange.Request{Method: http.MethodPost, Media: "application/json", Body: strings.NewReader(`{"id":"g1","name":"taken","rank":1}`)}
		dbtest.Exec(t, box.db, `DELETE FROM outbox`)
		res, err = box.serve(t, routes, "", taken)
		require.NoError(t, err)
		assert.Equal(t, http.StatusConflict, res.Status, "%#v", res.Body)
		assert.Equal(t, [][]any{{"failed"}}, box.sent(t))
		assert.Equal(t, before, box.stored(t))

		box.versioned(t)
		dbtest.Exec(t, box.db, `DELETE FROM outbox`)
		versioned := box.routes(t, transact, exchange.WithTagger(box.tags))
		res, err = box.serve(t, versioned, "{id}", patchRequest(`"99"`, `{"name":"refused","tags":["blue"]}`))
		require.NoError(t, err)
		kit.RequireProblem(t, res, http.StatusPreconditionFailed, quarryerr.CodePreconditionFailed)
		assert.Equal(t, [][]any{{"failed"}}, box.sent(t))
		assert.Equal(t, before, box.stored(t))
	})
}

// aborts is a statement of the application's own that fails as one of a
// transaction the database aborts for a concurrent one (40001).
const aborts = `DO $$ BEGIN RAISE EXCEPTION 'aborted' USING ERRCODE = '40001'; END $$`

// applicationIsCalledForEachAttempt: where the provider runs a transaction
// again, one the database aborts at the application's own statement runs
// again from the application's start, which is given the rows of each
// attempt, and only the last attempt's are committed. On a provider that
// runs it once, PostgreSQL's by default, the route's error is
// quarry.ErrSerialization, which Failure answers 503 E2128.
func applicationIsCalledForEachAttempt(t *testing.T, engine kit.Engine) {
	abortingOnce := func(box *outbox) exchange.TransactFunc[quarrytest.Gadget] {
		transact := func(ctx context.Context, _ exchange.Request, write exchange.WriteFunc[quarrytest.Gadget]) error {
			err := box.res.Table().Provider().Transact(ctx, func(ctx context.Context, tx *quarry.Tx) error {
				err := box.record(ctx, tx, write)
				if err != nil || box.calls > 1 {
					return err
				}
				err = box.b.Opener.Exec(ctx, tx, aborts)
				return err
			})
			return err
		}
		return transact
	}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, tagging := range []bool{true, false} {
			t.Run(fmt.Sprintf("tagger %t", tagging), func(t *testing.T) {
				box := newOutbox(t, b)
				var opts []exchange.Option
				if tagging {
					opts = append(opts, exchange.WithTagger(box.tags))
				}
				routes := box.routes(t, abortingOnce(box), opts...)
				res, err := box.serve(t, routes, "{id}", patchRequest("*", `{"name":"renamed"}`))
				require.NoError(t, err)
				assert.Equal(t, http.StatusOK, res.Status, "%#v", res.Body)
				assert.Equal(t, 2, box.calls)
				require.Len(t, box.given, 2)
				for _, written := range box.given {
					require.Len(t, written.Update.Changed, 1)
					assert.Equal(t, "renamed", written.Update.Changed[0].Name)
				}
				assert.Equal(t, [][]any{{"run 2"}}, box.sent(t), "the last attempt's row alone")
				assert.Equal(t, "renamed", gadget(t, box.res, "g1").Name)
			})
		}
	}, kit.Retries())
	if engine.Kind != kit.Postgres {
		return
	}
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		t.Run("a provider that runs it once", func(t *testing.T) {
			box := newOutbox(t, b)
			routes := box.routes(t, abortingOnce(box))
			_, err := box.serve(t, routes, "{id}", patchRequest("*", `{"name":"renamed"}`))
			require.ErrorIs(t, err, quarry.ErrSerialization)
			res, _ := exchange.Failure(t.Context(), err)
			kit.RequireProblem(t, res, http.StatusServiceUnavailable, quarryerr.CodeTransactionAborted)
			assert.Equal(t, 1, box.calls)
			assert.Empty(t, box.sent(t))
			assert.Equal(t, "one", gadget(t, box.res, "g1").Name)
		})
	})
}

// conditionalCommitsTheHandlersStatement: a handler outside the route table
// writes with exchange.Conditional, inserts a row of its own in the write's
// transaction, and answers with exchange.Updated as the route does. The
// handler's error keeps neither.
func conditionalCommitsTheHandlersStatement(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		box := newOutbox(t, b)
		t1 := quarry.Scope{Tenant: "t1"}
		type renamed struct {
			result quarry.UpdateResult[quarrytest.Gadget]
			etag   string
		}
		handle := func(req exchange.Request, name string, refuse error) (exchange.Response, error) {
			rename := gadgetPatch(t, box.res, `{"name":"`+name+`"}`)
			written, err := exchange.Conditional(t.Context(), box.res, quarry.Key{"g1"}, t1, req, box.tags,
				func(ctx context.Context, tx *quarry.Tx, in *quarry.Resource[quarrytest.Gadget]) (renamed, error) {
					result, err := in.Update(ctx, rename, quarry.ByID("g1"), t1)
					if err != nil {
						return renamed{}, err
					}
					err = b.Opener.Exec(ctx, tx, `INSERT INTO outbox (id) VALUES ('`+name+`')`)
					if err != nil {
						return renamed{}, err
					}
					etag, err := exchange.Tag(ctx, in, t1, box.tags, result.Changed[0])
					if err != nil {
						return renamed{}, err
					}
					written := renamed{result: result, etag: etag}
					return written, refuse
				})
			if err != nil {
				return exchange.Response{}, err
			}
			res, err := exchange.Updated(req, box.res, written.result, written.etag)
			return res, err
		}
		tag := func() string {
			etag, err := exchange.Tag(t.Context(), box.res, t1, box.tags, gadget(t, box.res, "g1"))
			require.NoError(t, err)
			return etag
		}

		errStop := errors.New("stop")
		_, err := handle(ifMatch(tag()), "refused", errStop)
		require.ErrorIs(t, err, errStop)
		_, err = handle(ifMatch(`"stale"`), "stale", nil)
		require.ErrorIs(t, err, exchange.ErrPrecondition)
		strict := exchange.Request{Method: http.MethodPatch, Header: textproto.MIMEHeader{"Prefer": {"handling=strict, wait=1"}}}
		_, err = handle(strict, "strict", nil)
		problem, err := exchange.Problem(err)
		require.NoError(t, err)
		kit.RequireProblem(t, problem, http.StatusBadRequest, quarryerr.CodePreferenceRefused)
		assert.Empty(t, box.sent(t))
		assert.Equal(t, "one", gadget(t, box.res, "g1").Name)

		res, err := handle(ifMatch(tag()), "first", nil)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, res.Status)
		assert.Equal(t, tag(), res.Header.ETag)
		answer := res.Body.(client.PatchAnswer[any])
		require.Len(t, answer.Updated, 1)
		assert.Equal(t, "first", answer.Updated[0].(*quarrytest.Gadget).Name)

		minimal := exchange.Request{Method: http.MethodPatch, Header: textproto.MIMEHeader{"Prefer": {"return=minimal"}}}
		res, err = handle(minimal, "second", nil)
		require.NoError(t, err)
		assert.Equal(t, http.StatusNoContent, res.Status)
		assert.Equal(t, tag(), res.Header.ETag)
		assert.Nil(t, res.Body)
		assert.ElementsMatch(t, [][]any{{"first"}, {"second"}}, box.sent(t))
	})
}
