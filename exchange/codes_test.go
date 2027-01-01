//go:build unit

package exchange

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// onSQLite is the provider the tests' resources compile for: the routes
// under test refuse their requests before any statement runs.
var onSQLite = providertest.Compile(filtersql.SQLite()) //nolint:gochecknoglobals // one provider every test's resources compile on

type codeTag struct {
	ID   int64  `json:"id"   db:"id"`
	Name string `json:"name" db:"name" quarry:"filter"`
}

type codeItem struct {
	ID       int64          `json:"id"       db:"id"       quarry:"filter,sort"`
	Owner    uuid.UUID      `json:"owner"    db:"owner"    quarry:"filter"`
	Name     string         `json:"name"     db:"name"     quarry:"filter,sort,patch" patch_ops:"replace,test,move"`
	Note     *string        `json:"note"     db:"note"     quarry:"patch" patch_ops:"replace,remove,move"`
	Status   string         `json:"status"   db:"status"   quarry:"filter,patch" enum:"active,offline"`
	Rank     int64          `json:"rank"     db:"rank"     quarry:"filter,sort,patch"`
	Location map[string]any `json:"location" db:"location" quarry:"filter" filter_ops:"near,within" geo:"jsonb"`
	Spot     map[string]any `json:"spot"     db:"spot"     quarry:"filter" filter_ops:"near" geo:"geography"`
}

func codeItems(t *testing.T) *quarry.Resource[codeItem] {
	t.Helper()
	tags, err := quarry.Define[codeTag]("tags")
	require.NoError(t, err)
	itemsDef, err := quarry.Define[codeItem]("items")
	require.NoError(t, err)
	model, err := quarry.NewModel(quarry.Related(itemsDef, "tags", quarry.ManyToMany(tags, quarry.Through("item_tags", "item_id", "tag_id"), quarry.Writable())))
	require.NoError(t, err)
	bound := quarrytest.BindModel(t, model, onSQLite)
	items := quarry.Of(bound, itemsDef)
	return items
}

// relationTestSchema is a hand-built patch schema whose relation path
// admits test, an operation no junction statement expresses.
func relationTestSchema(t *testing.T) *patch.PatchSchema {
	t.Helper()
	s, err := patch.NewPatchSchema("items", map[string]*patch.PathSchema{
		"/tags": {
			AllowedOps: []patch.PatchOp{patch.PatchOpTest},
			DataType:   core.FieldTypeArray, GoType: reflect.TypeFor[[]string](),
			Relation: &core.RelationSchema{JoinTable: "item_tags", SourceColumns: []string{"item_id"}, TargetColumns: []string{"tag_id"}},
		},
	})
	require.NoError(t, err)
	return s
}

func repeated(n int, item, sep string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = strings.ReplaceAll(item, "%d", fmt.Sprint(i))
	}
	joined := strings.Join(parts, sep)
	return joined
}

// codeRoutes are items' routes, each row tagged and a one-row write
// required to name its tag, and the schema routes of a registry holding
// items.
func codeRoutes(t *testing.T, items *quarry.Resource[codeItem]) ([]Route, []Route) {
	t.Helper()
	reg := NewSchemaRegistry()
	require.NoError(t, RegisterResource(reg, items))
	schemas, err := SchemaRoutes(reg)
	require.NoError(t, err)
	tagger := TagFunc[codeItem](func(codeItem) (string, error) { return "t", nil })
	routes, err := Routes(items, unscoped, WithTagger[codeItem](tagger), RequirePreconditions())
	require.NoError(t, err)
	return routes, schemas
}

// unscoped is a scope function that admits every request.
func unscoped(context.Context, Request) (quarry.Scope, error) {
	return quarry.Scope{}, nil
}

// served is the answer the route of method and path in routes gives req.
func served(t *testing.T, routes []Route, method, path string, req Request) Response {
	t.Helper()
	res, err := serve(t, routes, method, path, req)
	require.NoError(t, err)
	return res
}

// serve is what the route of method and path in routes returns for req.
func serve(t *testing.T, routes []Route, method, path string, req Request) (Response, error) {
	t.Helper()
	at := slices.IndexFunc(routes, func(r Route) bool {
		matched := r.Method == method && r.Path == path
		return matched
	})
	require.GreaterOrEqual(t, at, 0, "no route %s %q", method, path)
	req.Method = method
	res, err := routes[at].Serve(t.Context(), req)
	return res, err
}

// Every code in the catalog is one a request can provoke, answered with its
// code and the status the table gives it: through a route where the route
// refuses the request itself, as Problem answers the error quarry returns,
// and as Failure answers one no route answers. A code nothing raises has
// no case and fails here; a code added to the catalog fails until a
// request raises it.
func TestEveryCodeIsAnsweredWithItsStatus(t *testing.T) {
	items := codeItems(t)
	routes, schemas := codeRoutes(t, items)
	def := core.DefaultConfig()

	answer := func(err error) Response {
		res, unanswered := Problem(err)
		if unanswered != nil {
			res.Status = -1
			res.Body = client.Error{Message: fmt.Sprintf("not coded: %v", unanswered)}
		}
		return res
	}
	filterErr := func(f string) error {
		_, err := items.Table().ParseFilterWithCost(f, 1<<20)
		return err
	}
	list := func(in quarry.ListInput) error {
		_, err := items.Table().ParseListInput(in)
		return err
	}
	build := func(f string) error {
		req, err := items.Table().ParseListInput(quarry.ListInput{Filter: f})
		if err != nil {
			return err
		}
		_, err = quarryplan.List(items.Table(), req, quarry.Scope{})
		return err
	}
	jsonPatch := func(body string, opts ...quarry.PatchOption) error {
		_, err := items.Table().ParsePatch([]byte(body), opts...)
		return err
	}
	update := func(body string) error {
		parsed, err := items.Table().ParsePatch([]byte(body))
		if err != nil {
			return err
		}
		_, err = quarryplan.Update(items.Table(), parsed, quarry.ByID(int64(1)), quarry.Scope{})
		return err
	}
	policy := func(opt patch.PolicyOption) quarry.PatchOption {
		pc, err := patch.NewPatchPolicyConstraints(opt)
		require.NoError(t, err)
		policy := quarry.WithPatchConstraints(pc)
		return policy
	}
	violated := func(ce *quarryerr.ConstraintError) error {
		err := &quarryerr.StatementError{Table: "items", Statement: "INSERT INTO items …", Err: ce}
		return err
	}

	cases := map[quarryerr.Code]func() Response{
		quarryerr.CodeQueryTooExpensive: func() Response {
			_, err := items.Table().ParseFilterWithCost(`{"$or":[{"name":"a"},{"name":"b"}]}`, 1)
			res := answer(err)
			return res
		},
		quarryerr.CodeInvalidArray: func() Response {
			res := answer(filterErr(`{"name":{"$in":"a"}}`))
			return res
		},
		quarryerr.CodeInputTooLarge: func() Response {
			res := answer(filterErr(`{"name":"` + strings.Repeat("x", def.MaxInputSize) + `"}`))
			return res
		},
		quarryerr.CodeBodyTooLarge: func() Response {
			res := answer(jsonPatch(`[{"op":"replace","path":"/name","value":"` + strings.Repeat("x", def.MaxInputSize) + `"}]`))
			return res
		},
		quarryerr.CodeBodyMalformed: func() Response {
			res := answer(jsonPatch(`[{"op":"replace"`))
			return res
		},
		quarryerr.CodeOpNotAllowed: func() Response {
			res := answer(jsonPatch(`[{"op":"remove","path":"/name"}]`))
			return res
		},
		quarryerr.CodeCursorTooLarge: func() Response {
			req, err := items.Table().ParseListInput(quarry.ListInput{Sort: "name", PageSize: 1})
			require.NoError(t, err)
			plan, err := quarryplan.List(items.Table(), req, quarry.Scope{})
			require.NoError(t, err)
			long := strings.Repeat("n", 8192)
			_, err = quarryplan.Page(items, []codeItem{{ID: 1, Name: long}, {ID: 2, Name: long + "z"}}, plan)
			res := answer(err)
			return res
		},
		quarryerr.CodeTooManyOps: func() Response {
			res := answer(jsonPatch(`[` + repeated(patch.DefaultMaxOperations+1, `{"op":"replace","path":"/name","value":"v%d"}`, ",") + `]`))
			return res
		},
		quarryerr.CodeInvalidListParam: func() Response {
			query, err := ParseQuery("page_size=many")
			require.NoError(t, err)
			res := served(t, routes, "GET", "", Request{Query: query})
			return res
		},
		quarryerr.CodeTestOpSQL: func() Response {
			res := answer(update(`[{"op":"test","path":"/name","value":"x"}]`))
			return res
		},
		quarryerr.CodeOpNotSQLCompilable: func() Response {
			res := answer(update(`[{"op":"move","from":"/note","path":"/name"}]`))
			return res
		},
		quarryerr.CodeUnknownField: func() Response {
			res := answer(filterErr(`{"colour":"red"}`))
			return res
		},
		quarryerr.CodeInvalidOperator: func() Response {
			res := answer(filterErr(`{"rank":{"$like":"1%"}}`))
			return res
		},
		quarryerr.CodeValueTypeMismatch: func() Response {
			res := answer(filterErr(`{"rank":"high"}`))
			return res
		},
		quarryerr.CodeDepthExceeded: func() Response {
			f := `{"name":"a"}`
			for range def.MaxDepth + 1 {
				f = `{"$and":[` + f + `]}`
			}
			res := answer(filterErr(f))
			return res
		},
		quarryerr.CodeInvalidPatchOp: func() Response {
			res := answer(jsonPatch(`[{"op":"upsert","path":"/name","value":"x"}]`))
			return res
		},
		quarryerr.CodePatchFieldNotFound: func() Response {
			res := answer(jsonPatch(`[{"op":"replace","path":"/colour","value":"x"}]`))
			return res
		},
		quarryerr.CodePatchValueInvalid: func() Response {
			res := answer(jsonPatch(`[{"op":"replace","path":"/name","value":5}]`))
			return res
		},
		quarryerr.CodeSchemaNotFound: func() Response {
			res := served(t, schemas, "GET", "schemas/{resource}", Request{Params: []string{"gadgets"}})
			return res
		},
		quarryerr.CodeSortFieldNotAllowed: func() Response {
			res := answer(list(quarry.ListInput{Sort: "status"}))
			return res
		},
		quarryerr.CodeSortFieldLimit: func() Response {
			res := answer(list(quarry.ListInput{Sort: repeated(32, "name", ",")}))
			return res
		},
		quarryerr.CodeInvalidCursor: func() Response {
			// The cursor is opaque until the list is built under its keyset.
			req, err := items.Table().ParseListInput(quarry.ListInput{Sort: "name", Cursor: "not-a-cursor"})
			require.NoError(t, err)
			_, err = quarryplan.List(items.Table(), req, quarry.Scope{})
			res := answer(err)
			return res
		},
		quarryerr.CodeInvalidRelation: func() Response {
			res := answer(list(quarry.ListInput{Include: []string{"name"}}))
			return res
		},
		quarryerr.CodePatchPolicyForbidden: func() Response {
			res := answer(jsonPatch(`[{"op":"replace","path":"/name","value":"x"}]`, policy(patch.ForbidPaths("/name"))))
			return res
		},
		quarryerr.CodePatchPolicyValue: func() Response {
			res := answer(jsonPatch(`[{"op":"replace","path":"/name","value":"x"}]`,
				policy(patch.ConstrainValues("/name", patch.ValueConstraint{AllowedValues: []any{"y"}}))))
			return res
		},
		quarryerr.CodeInvalidJSON: func() Response {
			res := answer(filterErr(`{"name":`))
			return res
		},
		quarryerr.CodeInvalidEnumValue: func() Response {
			res := answer(filterErr(`{"status":"lost"}`))
			return res
		},
		quarryerr.CodeArrayTooLarge: func() Response {
			res := answer(filterErr(`{"name":{"$in":[` + repeated(def.MaxArraySize+1, `"v%d"`, ",") + `]}}`))
			return res
		},
		quarryerr.CodeMaxConditions: func() Response {
			res := answer(filterErr(`{"$or":[` + repeated(def.MaxConditions+1, `{"name":"v%d"}`, ",") + `]}`))
			return res
		},
		quarryerr.CodeInvalidGeoCoords: func() Response {
			res := answer(filterErr(`{"location":{"$near":{"lat":999,"lon":-74.006,"distance":"5km"}}}`))
			return res
		},
		quarryerr.CodeInvalidDistance: func() Response {
			res := answer(filterErr(`{"location":{"$near":{"lat":40.71,"lon":-74.00,"distance":"5parsecs"}}}`))
			return res
		},
		quarryerr.CodeInvalidGeoPolygon: func() Response {
			res := answer(filterErr(`{"location":{"$within":{"points":[{"lat":40.77,"lon":-73.98},{"lat":40.73,"lon":-74.02}]}}}`))
			return res
		},
		quarryerr.CodeGeoNotSupported: func() Response {
			// The items compile for SQLite, which has no geography.
			res := answer(build(`{"spot":{"$near":{"lat":40.71,"lon":-74.00,"distance":"5km"}}}`))
			return res
		},
		quarryerr.CodeInvalidUUID: func() Response {
			res := answer(filterErr(`{"owner":"not-a-uuid"}`))
			return res
		},
		quarryerr.CodeRelationVerbNotAllowed: func() Response {
			parsed, err := patch.NewParser(relationTestSchema(t), nil).Parse([]byte(`[{"op":"test","path":"/tags","value":["a"]}]`))
			require.NoError(t, err)
			_, err = patchtest.Render(parsed, filtersql.SQLite(), nil)
			res := answer(err)
			return res
		},
		quarryerr.CodeRelationValueInvalid: func() Response {
			res := answer(jsonPatch(`[{"op":"add","path":"/tags","value":[]}]`))
			return res
		},
		quarryerr.CodeRelationPatchTooLarge: func() Response {
			res := answer(jsonPatch(`[{"op":"add","path":"/tags","value":[` + repeated(patch.DefaultMaxRelationValues+1, "%d", ",") + `]}]`))
			return res
		},
		quarryerr.CodeRequiredMember: func() Response {
			res := served(t, routes, "POST", "", Request{Media: "application/json", Body: strings.NewReader(`{"name":"a"}`)})
			return res
		},
		quarryerr.CodeMemberNotWritable: func() Response {
			_, err := items.Table().ParseCreate([]byte(`{"id":1,"owner":"00000000-0000-0000-0000-000000000001"}`))
			res := answer(err)
			return res
		},
		quarryerr.CodeTooManyCreateRows: func() Response {
			_, err := items.Table().ParseCreateBatch([]byte(`[` + repeated(quarry.DefaultMaxRows+1, `{"id":%d}`, ",") + `]`))
			res := answer(err)
			return res
		},
		quarryerr.CodeDuplicateBatchRows: func() Response {
			rows, err := items.Table().ParseCreateBatch([]byte(`[{"id":1},{"id":1}]`))
			require.NoError(t, err)
			_, err = quarryplan.Create(t.Context(), items.Table(), rows, quarry.Scope{})
			res := answer(err)
			return res
		},
		quarryerr.CodeConflictTargetUnscoped: func() Response {
			// The key of a tenant-scoped resource keyed by id alone spans tenants.
			res := createOnConflict(t, `{"id":"a","code":"c"}`, quarry.TenantColumn("tenant_id"))
			return res
		},
		quarryerr.CodeConflictTargetFilled: func() Response {
			// The database fills the key, so no row's value of it is known.
			res := createOnConflict(t, `{"code":"c"}`, quarry.DatabaseKeys())
			return res
		},
		// The codes below are raised once a store has read or written, which
		// no store here runs; the corpus raises each on every provider
		// (TestCorpus/SDKWire records them). Each is the error quarry returns.
		quarryerr.CodeConflictTargetUnusable: func() Response {
			refused := quarryerr.NewError(quarryerr.CodeConflictTargetUnusable, "the database resolves no conflict on target $key: the constraint items_id, which holds it, is deferrable",
				quarryerr.WithDetail(quarryerr.DetailConstraint, "items_id"), quarryerr.WithParameter(ParamOnConflict))
			res := answer(fmt.Errorf("quarry: items: %w", refused))
			return res
		},
		quarryerr.CodeStoredValueDiffers: func() Response {
			judged := quarryerr.NewError(quarryerr.CodeStoredValueDiffers, `member "owner" is not written by a replace, and its value is not the stored one`,
				quarryerr.WithPath("/owner"), quarryerr.WithField("owner"))
			res := answer(fmt.Errorf("quarry: items: %w", judged))
			return res
		},
		quarryerr.CodeConflict: func() Response {
			res := answer(violated(&quarryerr.ConstraintError{Table: "items", Kind: quarryerr.ConstraintUnique, Key: true, Index: -1}))
			return res
		},
		quarryerr.CodeTooManyRows: func() Response {
			res := answer(fmt.Errorf("quarry: items: %w", quarry.ErrTooManyRows))
			return res
		},
		quarryerr.CodeReferenceViolated: func() Response {
			res := answer(violated(&quarryerr.ConstraintError{Table: "items", Kind: quarryerr.ConstraintReference, Constraint: "items_owner_fkey", Index: -1}))
			return res
		},
		quarryerr.CodeCheckViolated: func() Response {
			res := answer(violated(&quarryerr.ConstraintError{Table: "items", Kind: quarryerr.ConstraintCheck, Constraint: "items_rank_check", Index: -1}))
			return res
		},
		quarryerr.CodeNotNullViolated: func() Response {
			res := answer(violated(&quarryerr.ConstraintError{Table: "items", Kind: quarryerr.ConstraintNotNull, Columns: []string{"name"}, Members: []string{"name"}, Index: -1}))
			return res
		},
		quarryerr.CodeValueOutOfRange: func() Response {
			res := answer(violated(&quarryerr.ConstraintError{Table: "items", Kind: quarryerr.ConstraintRange, Columns: []string{"name"}, Members: []string{"name"}, Index: -1}))
			return res
		},
		quarryerr.CodeNotFound: func() Response {
			res := answer(fmt.Errorf("quarry: items: %w", quarry.ErrNotFound))
			return res
		},
		quarryerr.CodePreconditionFailed: func() Response {
			header := textproto.MIMEHeader{"If-Match": {`"stale"`}}
			res := served(t, routes, "POST", "", Request{Header: header, Media: "application/json", Body: strings.NewReader(`{"id":1}`)})
			return res
		},
		quarryerr.CodePreconditionRequired: func() Response {
			res := served(t, routes, "PATCH", "{id}", Request{Params: []string{"1"}, Media: "application/merge-patch+json", Body: strings.NewReader(`{"name":"n"}`)})
			return res
		},
		quarryerr.CodePreferenceRefused: func() Response {
			header := textproto.MIMEHeader{"Prefer": {"handling=strict, respond-async"}}
			res := served(t, routes, "GET", "", Request{Header: header})
			return res
		},
		quarryerr.CodeUnsupportedMediaType: func() Response {
			res := served(t, routes, "POST", "", Request{Media: "text/plain", Body: strings.NewReader(`{"id":1}`)})
			return res
		},
		quarryerr.CodeSchemaEncodingFailed: func() Response {
			res, err := schemaFailed(ResponseHeader{}, fmt.Errorf("encoding items: %w", quarryerr.CodeSchemaEncodingFailed))
			require.Error(t, err, "the failure comes back for the binding to report")
			return res
		},
		quarryerr.CodeTenantUnbound: func() Response {
			// items declares no tenancy, and the scope names a tenant.
			tenanted, err := Routes(items, func(context.Context, Request) (quarry.Scope, error) {
				scope := quarry.Scope{Tenant: "a"}
				return scope, nil
			})
			require.NoError(t, err)
			res, failure := serve(t, tenanted, "GET", "", Request{})
			require.ErrorIs(t, failure, quarry.ErrTenantUnbound, "the failure comes back for the binding to report")
			return res
		},
		quarryerr.CodeSchemaViewFailed: func() Response {
			reg := NewSchemaRegistry()
			require.NoError(t, RegisterResourceViews(reg, items, func(context.Context) (*quarry.Resource[codeItem], error) {
				err := errors.New("loading the tenant's fields")
				return nil, err
			}))
			viewed, err := SchemaRoutes(reg)
			require.NoError(t, err)
			res, failure := viewed[1].Serve(t.Context(), Request{Method: "GET"})
			require.Error(t, failure, "the view's error comes back for the binding to report")
			return res
		},
		quarryerr.CodeBodyIncomplete: func() Response {
			res, failure := Failure(t.Context(), &quarryerr.BodyReadError{Table: "items", Request: "patch", Err: io.ErrUnexpectedEOF})
			require.ErrorIs(t, failure, io.ErrUnexpectedEOF, "the failure comes back for the binding to report")
			return res
		},
		quarryerr.CodeUnauthenticated: func() Response {
			res, failure := Failure(t.Context(), Unauthenticated("Bearer", errors.New("no token")))
			require.NoError(t, failure, "the request's fault is nothing to report")
			return res
		},
		quarryerr.CodeForbidden: func() Response {
			res, failure := Failure(t.Context(), Forbidden(errors.New("a viewer deletes nothing")))
			require.NoError(t, failure, "the request's fault is nothing to report")
			return res
		},
		quarryerr.CodeRequestCanceled: func() Response {
			res, failure := Failure(cancelled(t), context.Canceled)
			require.ErrorIs(t, failure, context.Canceled, "the failure comes back for the binding to report")
			return res
		},
		quarryerr.CodeDeadlineExceeded: func() Response {
			res, failure := Failure(expired(t), context.DeadlineExceeded)
			require.ErrorIs(t, failure, context.DeadlineExceeded, "the failure comes back for the binding to report")
			return res
		},
		quarryerr.CodeTransactionAborted: func() Response {
			res, failure := Failure(t.Context(), quarry.ErrSerialization)
			require.ErrorIs(t, failure, quarry.ErrSerialization, "the failure comes back for the binding to report")
			return res
		},
		quarryerr.CodeCommitUnknown: func() Response {
			res, failure := Failure(t.Context(), quarry.ErrCommitUnknown)
			require.ErrorIs(t, failure, quarry.ErrCommitUnknown, "the failure comes back for the binding to report")
			return res
		},
		quarryerr.CodeInternal: func() Response {
			res, failure := Failure(t.Context(), errors.New("connection refused"))
			require.Error(t, failure, "the failure comes back for the binding to report")
			return res
		},
	}

	for _, code := range quarryerr.Codes() {
		t.Run(code.String(), func(t *testing.T) {
			provoke, ok := cases[code]
			require.True(t, ok, "no request raises %s", code)
			res := provoke()
			body, ok := res.Body.(client.Error)
			require.True(t, ok, "%T is no problem", res.Body)
			assert.Equal(t, client.Code(code.String()), body.Code, body.Message)
			assert.Equal(t, Status(code), res.Status, body.Message)
			assert.Equal(t, res.Status, body.Status, "the body names its status")
		})
	}
	assert.Len(t, cases, len(quarryerr.Codes()), "a case for a code the catalog does not define")
}

// Status's rule, class by class: every code of the catalog is in one, so a
// code added to it is classed before it is answered.
func TestStatus_HoldsEveryCodeToTheRule(t *testing.T) {
	classed := map[quarryerr.Code]int{}
	for _, class := range []struct {
		name   string
		status int
		codes  []quarryerr.Code
	}{
		{"a body not received whole or not parsing in its media type", http.StatusBadRequest, []quarryerr.Code{
			quarryerr.CodeBodyIncomplete, quarryerr.CodeBodyMalformed,
		}},
		{"a value that is no UUID, coordinate, distance or polygon, or a geo operator the database has none of", http.StatusBadRequest, []quarryerr.Code{
			quarryerr.CodeInvalidUUID, quarryerr.CodeInvalidGeoCoords, quarryerr.CodeInvalidDistance, quarryerr.CodeInvalidGeoPolygon, quarryerr.CodeGeoNotSupported,
		}},
		{"a preference refused under handling=strict", http.StatusBadRequest, []quarryerr.Code{quarryerr.CodePreferenceRefused}},
		{"no credential, or one that does not verify", http.StatusUnauthorized, []quarryerr.Code{quarryerr.CodeUnauthenticated}},
		{"a request its principal may not make", http.StatusForbidden, []quarryerr.Code{quarryerr.CodeForbidden}},
		{"nothing there by that name", http.StatusNotFound, []quarryerr.Code{quarryerr.CodeSchemaNotFound, quarryerr.CodeNotFound}},
		{"a write the stored rows refuse", http.StatusConflict, []quarryerr.Code{
			quarryerr.CodeStoredValueDiffers, quarryerr.CodeConflict, quarryerr.CodeReferenceViolated,
		}},
		{"a precondition that fails", http.StatusPreconditionFailed, []quarryerr.Code{quarryerr.CodePreconditionFailed}},
		{"a body over its limit", http.StatusRequestEntityTooLarge, []quarryerr.Code{quarryerr.CodeBodyTooLarge}},
		{"a body in a media type the route does not read", http.StatusUnsupportedMediaType, []quarryerr.Code{quarryerr.CodeUnsupportedMediaType}},
		{"a required precondition missing", http.StatusPreconditionRequired, []quarryerr.Code{quarryerr.CodePreconditionRequired}},
		{"a request that was read and is refused", http.StatusUnprocessableEntity, []quarryerr.Code{
			quarryerr.CodeQueryTooExpensive, quarryerr.CodeInvalidArray, quarryerr.CodeInputTooLarge, quarryerr.CodeOpNotAllowed,
			quarryerr.CodeCursorTooLarge, quarryerr.CodeTooManyOps, quarryerr.CodeInvalidListParam, quarryerr.CodeTestOpSQL,
			quarryerr.CodeOpNotSQLCompilable, quarryerr.CodeUnknownField, quarryerr.CodeInvalidOperator, quarryerr.CodeValueTypeMismatch,
			quarryerr.CodeDepthExceeded, quarryerr.CodeInvalidPatchOp, quarryerr.CodePatchFieldNotFound, quarryerr.CodePatchValueInvalid,
			quarryerr.CodeSortFieldNotAllowed, quarryerr.CodeSortFieldLimit, quarryerr.CodeInvalidCursor, quarryerr.CodeInvalidRelation,
			quarryerr.CodePatchPolicyForbidden, quarryerr.CodePatchPolicyValue, quarryerr.CodeInvalidJSON, quarryerr.CodeInvalidEnumValue,
			quarryerr.CodeArrayTooLarge, quarryerr.CodeMaxConditions, quarryerr.CodeRequiredMember, quarryerr.CodeMemberNotWritable,
			quarryerr.CodeTooManyCreateRows, quarryerr.CodeDuplicateBatchRows, quarryerr.CodeTooManyRows, quarryerr.CodeCheckViolated,
			quarryerr.CodeConflictTargetUnscoped, quarryerr.CodeConflictTargetFilled, quarryerr.CodeConflictTargetUnusable,
			quarryerr.CodeRelationVerbNotAllowed, quarryerr.CodeRelationValueInvalid, quarryerr.CodeRelationPatchTooLarge, quarryerr.CodeNotNullViolated,
			quarryerr.CodeValueOutOfRange,
		}},
		{"the server's failure", http.StatusInternalServerError, []quarryerr.Code{
			quarryerr.CodeSchemaEncodingFailed, quarryerr.CodeSchemaViewFailed, quarryerr.CodeTenantUnbound, quarryerr.CodeCommitUnknown, quarryerr.CodeInternal,
		}},
		{"a client that stopped waiting", 499, []quarryerr.Code{quarryerr.CodeRequestCanceled}},
		{"a transaction to send again", http.StatusServiceUnavailable, []quarryerr.Code{quarryerr.CodeTransactionAborted}},
		{"a deadline that passed", http.StatusGatewayTimeout, []quarryerr.Code{quarryerr.CodeDeadlineExceeded}},
	} {
		for _, code := range class.codes {
			assert.NotContains(t, classed, code, "%s: %s is in another class too", class.name, code)
			classed[code] = class.status
			assert.Equal(t, class.status, Status(code), "%s: %s", class.name, code)
		}
	}
	for _, code := range quarryerr.Codes() {
		assert.Contains(t, classed, code, "a code the rule does not class")
	}
}

// The catalog is the grammars' codes and those of the verbs, schema
// discovery, the protocol, a scope function's refusals and the failures no
// request is to blame for,
// and none lists a code outside it.
func TestCodes_TheGrammarsListTheCatalog(t *testing.T) {
	catalog := quarryerr.Codes()
	assert.True(t, slices.IsSorted(catalog))
	discovery := []quarryerr.Code{quarryerr.CodeSchemaNotFound, quarryerr.CodeSchemaEncodingFailed, quarryerr.CodeSchemaViewFailed}
	create := []quarryerr.Code{
		quarryerr.CodeRequiredMember, quarryerr.CodeMemberNotWritable, quarryerr.CodeTooManyCreateRows, quarryerr.CodeDuplicateBatchRows,
		quarryerr.CodeConflictTargetUnscoped, quarryerr.CodeConflictTargetFilled, quarryerr.CodeConflictTargetUnusable,
	}
	replace := []quarryerr.Code{quarryerr.CodeStoredValueDiffers}
	bodies := []quarryerr.Code{quarryerr.CodeUnsupportedMediaType}
	store := []quarryerr.Code{
		quarryerr.CodeConflict, quarryerr.CodeTooManyRows, quarryerr.CodeReferenceViolated, quarryerr.CodeCheckViolated, quarryerr.CodeNotNullViolated, quarryerr.CodeValueOutOfRange,
		quarryerr.CodeNotFound, quarryerr.CodeTenantUnbound,
	}
	protocol := []quarryerr.Code{quarryerr.CodePreconditionFailed, quarryerr.CodePreconditionRequired, quarryerr.CodePreferenceRefused}
	failures := []quarryerr.Code{
		quarryerr.CodeBodyIncomplete, quarryerr.CodeRequestCanceled, quarryerr.CodeDeadlineExceeded, quarryerr.CodeTransactionAborted,
		quarryerr.CodeCommitUnknown, quarryerr.CodeInternal,
	}
	scope := []quarryerr.Code{quarryerr.CodeUnauthenticated, quarryerr.CodeForbidden}
	listed := slices.Concat(filter.Codes(), patch.Codes(), discovery, create, replace, bodies, store, protocol, failures, scope)
	for _, code := range listed {
		assert.Contains(t, catalog, code, "listed and not in the catalog")
	}
	for _, code := range catalog {
		assert.Contains(t, listed, code, "in the catalog and listed by nothing")
	}
}

// createOnConflict is the answer of the create route of conflict_items,
// declared with opts and served in tenant t1's scope, to body under
// on_conflict=$key and resolution=skip.
func createOnConflict(t *testing.T, body string, opts ...quarry.Option) Response {
	t.Helper()
	items, err := quarry.New[conflictItem](onSQLite, "conflict_items", opts...)
	require.NoError(t, err)
	routes, err := Routes(items, func(context.Context, Request) (quarry.Scope, error) {
		scope := quarry.Scope{Tenant: "t1"}
		return scope, nil
	})
	require.NoError(t, err)
	query := url.Values{"on_conflict": {quarry.KeyConflict}, "resolution": {"skip"}}
	req := Request{Collection: "/conflict_items", Query: query, Media: "application/json", Body: strings.NewReader(body)}
	res := served(t, routes, http.MethodPost, "", req)
	return res
}
