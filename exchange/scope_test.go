//go:build unit

package exchange

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/quarryerr"
)

// scopeItem's resource serves every operation.
type scopeItem struct {
	ID        string     `json:"id"   db:"id"   quarry:"filter"`
	Name      string     `json:"name" db:"name" quarry:"filter,patch"`
	DeletedAt *time.Time `json:"-"    db:"deleted_at"`
}

func scopeItems(t *testing.T) *quarry.Resource[scopeItem] {
	t.Helper()
	items, err := quarry.New[scopeItem](onSQLite, "scope_items", quarry.DeletedColumn("deleted_at"), quarry.ClientKeys())
	require.NoError(t, err)
	return items
}

// Every route names its operation to the scope function, and a write's to the
// functions that give its options: a create and a list sent as a body are both
// a POST to one collection, and told apart by it alone.
func TestRoutes_NameTheirOperationToTheApplication(t *testing.T) {
	var scoped, patched, updated []quarry.Operation
	stop := Forbidden(nil)
	routes, err := Routes(scopeItems(t),
		func(_ context.Context, req Request) (quarry.Scope, error) {
			scoped = append(scoped, req.Operation)
			return quarry.Scope{}, nil
		},
		WithPatchOptions(func(_ context.Context, req Request) ([]quarry.PatchOption, error) {
			patched = append(patched, req.Operation)
			if req.Operation == quarry.OperationCreate {
				return nil, stop
			}
			return nil, nil
		}),
		WithUpdateOptions(func(_ context.Context, req Request) ([]quarry.UpdateOption, error) {
			updated = append(updated, req.Operation)
			return nil, stop
		}))
	require.NoError(t, err)

	bodies := map[string]string{"POST ": `{"id":"i1","name":"a"}`, "PUT {id}": `{"id":"i1","name":"a"}`, "PATCH {id}": `{"name":"a"}`, "PATCH ": `{"name":"a"}`}
	want := map[string]quarry.Operation{
		"GET ":              quarry.OperationList,
		"QUERY ":            quarry.OperationList,
		"POST query":        quarry.OperationList,
		"GET {id}":          quarry.OperationGet,
		"POST ":             quarry.OperationCreate,
		"PUT {id}":          quarry.OperationReplace,
		"PATCH {id}":        quarry.OperationUpdate,
		"PATCH ":            quarry.OperationUpdate,
		"DELETE {id}":       quarry.OperationDelete,
		"DELETE ":           quarry.OperationDelete,
		"POST {id}/restore": quarry.OperationRestore,
	}
	patches := map[quarry.Operation]bool{quarry.OperationCreate: true, quarry.OperationReplace: true, quarry.OperationUpdate: true}
	updates := map[quarry.Operation]bool{quarry.OperationReplace: true, quarry.OperationUpdate: true, quarry.OperationRestore: true}
	require.Len(t, routes, len(want))
	for _, route := range routes {
		name := route.Method + " " + route.Path
		t.Run(name, func(t *testing.T) {
			scoped, patched, updated = nil, nil, nil
			req := Request{Method: route.Method, Collection: "/scope_items", Media: "application/json", Body: strings.NewReader(bodies[name])}
			if len(route.Params) > 0 {
				req.Params = []string{"i1"}
			}
			if route.Path == "" && (route.Method == http.MethodPatch || route.Method == http.MethodDelete) {
				req.Query = map[string][]string{"id[]": {"i1"}}
			}
			// The routes that take no options reach a provider that runs no
			// statement, whose failure is not what is asked of them here.
			_, _ = route.Serve(t.Context(), req)

			op := want[name]
			assert.Equal(t, op, route.Operation)
			assert.Equal(t, []quarry.Operation{op}, scoped, "the scope function")
			if patches[op] {
				assert.Equal(t, []quarry.Operation{op}, patched, "the PatchOptionsFunc")
			}
			if updates[op] {
				assert.Equal(t, []quarry.Operation{op}, updated, "the UpdateOptionsFunc")
			}
		})
	}
}

// A scope function's refusal comes back for the application to answer first,
// and Failure answers it: its code, its status and the catalog's message, the
// cause kept from the client and still matched by the application.
func TestRoutes_AScopeFunctionRefusesARequest(t *testing.T) {
	expired := errors.New("token of user u1 expired")
	for _, tt := range []struct {
		name      string
		refusal   error
		code      quarryerr.Code
		status    int
		challenge string
	}{
		{"unauthenticated", Unauthenticated(`Bearer realm="api", error="invalid_token"`, expired), quarryerr.CodeUnauthenticated, http.StatusUnauthorized, `Bearer realm="api", error="invalid_token"`},
		{"forbidden", Forbidden(expired), quarryerr.CodeForbidden, http.StatusForbidden, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			routes, err := Routes(scopeItems(t), func(context.Context, Request) (quarry.Scope, error) { return quarry.Scope{}, tt.refusal })
			require.NoError(t, err)
			res, unanswered := serve(t, routes, http.MethodGet, "", Request{})
			assert.Zero(t, res, "the application has the first word")
			require.ErrorIs(t, unanswered, expired)
			require.ErrorIs(t, unanswered, tt.code)

			res, failure := Failure(t.Context(), unanswered)
			require.NoError(t, failure)
			want := Response{
				Status: tt.status,
				Header: ResponseHeader{WWWAuthenticate: tt.challenge},
				Body:   client.Error{Code: client.Code(tt.code), Status: tt.status, Message: tt.code.ErrorMessage()},
			}
			assert.Equal(t, want, res)
		})
	}
}

// A write's options function refuses it as a scope function would, and the
// route answers that itself, as it does a policy's refusal.
func TestRoutes_AnOptionsFunctionForbidsAWrite(t *testing.T) {
	refusal := Forbidden(nil)
	routes, err := Routes(scopeItems(t), unscoped, WithPatchOptions(func(context.Context, Request) ([]quarry.PatchOption, error) {
		return nil, refusal
	}))
	require.NoError(t, err)
	res := served(t, routes, http.MethodPost, "", Request{Media: "application/json", Body: strings.NewReader(`{"id":"i1","name":"a"}`)})
	assert.Equal(t, http.StatusForbidden, res.Status)
}
