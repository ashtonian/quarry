//go:build unit

package exchange

import (
	"context"
	"errors"
	"net/http"
	"net/textproto"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/quarryerr"
)

// The routes refuse, as they are built, a transaction function that is nil
// or writes rows of another type.
func TestRoutes_RefuseATransactionFunctionThatIsNotTheirs(t *testing.T) {
	_, err := Routes(scopeItems(t), unscoped, WithTransaction[scopeItem](nil))
	require.EqualError(t, err, "exchange: scope_items: WithTransaction: nil function")

	other := func(context.Context, Request, WriteFunc[stockItem]) error { return nil }
	_, err = Routes(scopeItems(t), unscoped, WithTransaction(other))
	require.ErrorContains(t, err, "exchange: scope_items: WithTransaction: ")
	require.ErrorContains(t, err, "writes rows of another type")
}

// A write is answered as written only once it ran: a function that returns
// nil without running it, or runs it in no transaction, fails the request.
func TestWithTransaction_AnswersNoWriteThatDidNotRun(t *testing.T) {
	tests := []struct {
		name string
		fn   TransactFunc[scopeItem]
		want string
	}{
		{"never run", func(context.Context, Request, WriteFunc[scopeItem]) error { return nil },
			"exchange: scope_items: WithTransaction: the function returned without running the write"},
		{"run in no transaction", func(ctx context.Context, _ Request, write WriteFunc[scopeItem]) error {
			_, err := write(ctx, nil)
			return err
		}, "exchange: scope_items: WithTransaction: the write was called with a nil transaction"},
		{"run in no transaction, its error dropped", func(ctx context.Context, _ Request, write WriteFunc[scopeItem]) error {
			_, _ = write(ctx, nil)
			return nil
		}, "exchange: scope_items: WithTransaction: the write was called with a nil transaction"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			routes, err := Routes(scopeItems(t), unscoped, WithTransaction(tt.fn))
			require.NoError(t, err)
			for _, route := range routes {
				if route.Method != http.MethodDelete {
					continue
				}
				req := Request{Method: http.MethodDelete, Params: []string{"i1"}}
				if route.Path == "" {
					req = Request{Method: http.MethodDelete, Query: map[string][]string{ParamIDs: {"i1"}}}
				}
				res, err := route.Serve(t.Context(), req)
				require.EqualError(t, err, tt.want)
				assert.Zero(t, res.Status)
			}
		})
	}
}

// filled is a T whose every field holds a value: a result with a field a
// conversion drops does not survive the round trip.
func filled[T any](t *testing.T) T {
	t.Helper()
	var result T
	v := reflect.ValueOf(&result).Elem()
	for i := range v.NumField() {
		field := v.Field(i)
		kind := field.Kind()
		switch kind {
		case reflect.Slice:
			field.Set(reflect.MakeSlice(field.Type(), i+1, i+1))
		case reflect.Pointer:
			field.Set(reflect.New(field.Type().Elem()))
		case reflect.Int64:
			field.SetInt(int64(i + 1))
		default:
			require.Failf(t, "a field of a new kind", "%s of %T", v.Type().Field(i).Name, result)
		}
	}
	return result
}

// The rows an application is given of a route's write, and those a handler
// answers with, are the results quarry's verbs return, every field of them.
func TestWritten_KeepsEveryFieldOfAResult(t *testing.T) {
	created := filled[quarry.CreateResult[scopeItem]](t)
	assert.Equal(t, created, typedCreate[scopeItem](untypedCreate(created)))
	updated := filled[quarry.UpdateResult[scopeItem]](t)
	assert.Equal(t, updated, typedUpdate[scopeItem](untypedUpdate(updated)))
	deleted := filled[quarry.DeleteResult[scopeItem]](t)
	assert.Equal(t, deleted, typedDelete[scopeItem](untypedDelete(deleted)))
}

// stockItem's key is two columns.
type stockItem struct {
	Warehouse string `json:"warehouse" db:"warehouse" quarry:"filter"`
	SKU       string `json:"sku"       db:"sku"       quarry:"filter"`
	Count     int64  `json:"count"     db:"count"     quarry:"filter,patch"`
}

func stockItems(t *testing.T) *quarry.Resource[stockItem] {
	t.Helper()
	stock, err := quarry.New[stockItem](onSQLite, "stock_items", quarry.PrimaryKey("warehouse", "sku"), quarry.ClientKeys())
	require.NoError(t, err)
	return stock
}

// prefers is a write's request to /stock with a Prefer field, "" for none.
func prefers(prefer string) Request {
	req := Request{Method: http.MethodPost, Collection: "/stock/"}
	if prefer != "" {
		req.Header = textproto.MIMEHeader{"Prefer": {prefer}}
	}
	return req
}

// A handler outside the table answers a create as the route does: its
// status by whether every row was created, one row's Location and ETag, and
// no rows under Prefer: return=minimal.
func TestCreated(t *testing.T) {
	stock := stockItems(t)
	one := stockItem{Warehouse: "w1", SKU: "a/b", Count: 3}
	two := stockItem{Warehouse: "w2", SKU: "c"}
	indexes := &quarry.CreateIndexes{Created: []int{0}, Existing: []int{1}}
	tests := []struct {
		name     string
		prefer   string
		created  quarry.CreateResult[stockItem]
		status   int
		location string
		etag     string
		body     any
	}{
		{"one row", "", quarry.CreateResult[stockItem]{Created: []stockItem{one}}, http.StatusCreated, "/stock/w1/a%2Fb", `"tag"`,
			client.CreateAnswer[any]{Created: []any{&one}}},
		{"one row, minimal", "return=minimal", quarry.CreateResult[stockItem]{Created: []stockItem{one}}, http.StatusCreated, "/stock/w1/a%2Fb", `"tag"`, nil},
		{"several rows", "", quarry.CreateResult[stockItem]{Created: []stockItem{one, two}}, http.StatusCreated, "", "",
			client.CreateAnswer[any]{Created: []any{&one, &two}}},
		{"a row that existed", "", quarry.CreateResult[stockItem]{Created: []stockItem{one}, Existing: []stockItem{two}, Indexes: indexes}, http.StatusOK, "", "",
			client.CreateAnswer[any]{Created: []any{&one}, Updated: []any{}, Existing: []any{&two}, Indexes: &client.CreateIndexes{Created: []int{0}, Existing: []int{1}}}},
		{"no rows", "", quarry.CreateResult[stockItem]{}, http.StatusOK, "", "", client.CreateAnswer[any]{Created: []any{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Created(prefers(tt.prefer), stock, tt.created, `"tag"`)
			require.NoError(t, err)
			assert.Equal(t, tt.status, res.Status)
			assert.Equal(t, tt.location, res.Header.Location)
			assert.Equal(t, tt.etag, res.Header.ETag)
			assert.Equal(t, tt.body, res.Body)
		})
	}
}

// A handler outside the table answers an update and a delete as the routes
// do, the keys the scope reaches no row of under "failed": a key of one
// column by its text, and one of several as an item's path writes it.
func TestUpdatedAndDeleted(t *testing.T) {
	stock := stockItems(t)
	item := stockItem{Warehouse: "w1", SKU: "a", Count: 3}
	missing := []quarry.Key{{"w9", "a/b"}}
	failed := []client.Failure{{ID: "w9/a%2Fb", Code: string(client.CodeNotFound), Message: "the scope reaches no row with key w9/a%2Fb"}}
	tests := []struct {
		name    string
		prefer  string
		rows    []stockItem
		missing []quarry.Key
		status  int
		etag    string
		updated any
		deleted any
	}{
		{"one row", "", []stockItem{item}, nil, http.StatusOK, `"tag"`,
			client.PatchAnswer[any]{Updated: []any{&item}}, client.DeleteAnswer[any]{Deleted: []any{&item}}},
		{"one row, minimal", "return=minimal", []stockItem{item}, nil, http.StatusNoContent, `"tag"`, nil, nil},
		{"a missing key", "", []stockItem{item}, missing, http.StatusOK, "",
			client.PatchAnswer[any]{Updated: []any{&item}, Failed: failed}, client.DeleteAnswer[any]{Deleted: []any{&item}, Failed: failed}},
		{"a missing key, minimal", "return=minimal", []stockItem{item}, missing, http.StatusOK, "",
			batchFailures{Failed: failed}, batchFailures{Failed: failed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Updated(prefers(tt.prefer), stock, quarry.UpdateResult[stockItem]{Changed: tt.rows, Missing: tt.missing}, `"tag"`)
			require.NoError(t, err)
			assert.Equal(t, tt.status, res.Status)
			assert.Equal(t, tt.etag, res.Header.ETag)
			assert.Equal(t, tt.updated, res.Body)

			res, err = Deleted(prefers(tt.prefer), stock, quarry.DeleteResult[stockItem]{Deleted: tt.rows, Missing: tt.missing})
			require.NoError(t, err)
			assert.Equal(t, tt.status, res.Status)
			assert.Empty(t, res.Header.ETag, "a deleted row has none")
			assert.Equal(t, tt.deleted, res.Body)
		})
	}

	items := scopeItems(t)
	res, err := Deleted(prefers(""), items, quarry.DeleteResult[scopeItem]{Missing: []quarry.Key{{"a/b"}}})
	require.NoError(t, err)
	answer := res.Body.(client.DeleteAnswer[any])
	require.Len(t, answer.Failed, 1)
	assert.Equal(t, "a/b", answer.Failed[0].ID)
}

// Under handling=strict a write is refused before it runs for a preference
// no write applies, and for none it does.
func TestCheckPreferences(t *testing.T) {
	err := CheckPreferences(prefers("handling=strict, wait=1"))
	refused, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, string(quarryerr.CodePreferenceRefused), refused.Code)
	require.ErrorContains(t, err, "wait=1")
	for _, prefer := range []string{"", "wait=1", "handling=strict, return=minimal", "handling=strict, return=representation"} {
		require.NoError(t, CheckPreferences(prefers(prefer)), prefer)
	}
}
