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
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryplan"
)

// onSQLite is the provider the tests' resources compile for: the routes
// under test refuse their requests before any statement runs.
var onSQLite = providertest.Compile(filter.SQLiteDialect{}) //nolint:gochecknoglobals // one provider every test's resources compile on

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
		_, err := items.ParseFilterWithCost(f, 1<<20)
		return err
	}
	list := func(in quarry.ListInput) error {
		_, err := items.ParseListInput(in)
		return err
	}
	build := func(f string) error {
		req, err := items.ParseListInput(quarry.ListInput{Filter: f})
		if err != nil {
			return err
		}
		_, err = quarryplan.List(items, req, quarry.Scope{})
		return err
	}
	jsonPatch := func(body string, opts ...quarry.PatchOption) error {
		_, err := items.ParsePatch([]byte(body), opts...)
		return err
	}
	update := func(body string) error {
		parsed, err := items.ParsePatch([]byte(body))
		if err != nil {
			return err
		}
		_, err = quarryplan.Update(items, parsed, quarry.ByID(int64(1)), quarry.Scope{})
		return err
	}
	policy := func(opt patch.PolicyOption) quarry.PatchOption {
		pc, err := patch.NewPatchPolicyConstraints(opt)
		require.NoError(t, err)
		policy := quarry.WithPatchConstraints(pc)
		return policy
	}
	violated := func(ce *core.ConstraintError) error {
		err := &core.StatementError{Table: "items", Statement: "INSERT INTO items …", Err: ce}
		return err
	}

	cases := map[core.Code]func() Response{
		filter.ECodeQueryTooExpensive: func() Response {
			_, err := items.ParseFilterWithCost(`{"$or":[{"name":"a"},{"name":"b"}]}`, 1)
			res := answer(err)
			return res
		},
		filter.ECodeInvalidArray: func() Response {
			res := answer(filterErr(`{"name":{"$in":"a"}}`))
			return res
		},
		filter.ECodeInputTooLarge: func() Response {
			res := answer(filterErr(`{"name":"` + strings.Repeat("x", def.MaxInputSize) + `"}`))
			return res
		},
		core.CodeOpNotAllowed: func() Response {
			res := answer(jsonPatch(`[{"op":"remove","path":"/name"}]`))
			return res
		},
		filter.ECodeCursorTooLarge: func() Response {
			req, err := items.ParseListInput(quarry.ListInput{Sort: "name", PageSize: 1})
			require.NoError(t, err)
			plan, err := quarryplan.List(items, req, quarry.Scope{})
			require.NoError(t, err)
			long := strings.Repeat("n", 8192)
			_, err = quarryplan.Page(items, []codeItem{{ID: 1, Name: long}, {ID: 2, Name: long + "z"}}, plan)
			res := answer(err)
			return res
		},
		core.CodeTooManyOps: func() Response {
			res := answer(jsonPatch(`[` + repeated(patch.DefaultMaxOperations+1, `{"op":"replace","path":"/name","value":"v%d"}`, ",") + `]`))
			return res
		},
		filter.ECodeInvalidListParam: func() Response {
			query, err := ParseQuery("page_size=many")
			require.NoError(t, err)
			res := served(t, routes, "GET", "", Request{Query: query})
			return res
		},
		core.CodeTestOpSQL: func() Response {
			res := answer(update(`[{"op":"test","path":"/name","value":"x"}]`))
			return res
		},
		core.CodeOpNotSQLCompilable: func() Response {
			res := answer(update(`[{"op":"move","from":"/note","path":"/name"}]`))
			return res
		},
		filter.ECodeUnknownField: func() Response {
			res := answer(filterErr(`{"colour":"red"}`))
			return res
		},
		filter.ECodeInvalidOperator: func() Response {
			res := answer(filterErr(`{"rank":{"$like":"1%"}}`))
			return res
		},
		filter.ECodeValueTypeMismatch: func() Response {
			res := answer(filterErr(`{"rank":"high"}`))
			return res
		},
		filter.ECodeDepthExceeded: func() Response {
			f := `{"name":"a"}`
			for range def.MaxDepth + 1 {
				f = `{"$and":[` + f + `]}`
			}
			res := answer(filterErr(f))
			return res
		},
		core.CodeInvalidPatchOp: func() Response {
			res := answer(jsonPatch(`[{"op":"upsert","path":"/name","value":"x"}]`))
			return res
		},
		core.CodePatchFieldNotFound: func() Response {
			res := answer(jsonPatch(`[{"op":"replace","path":"/colour","value":"x"}]`))
			return res
		},
		core.CodePatchValueInvalid: func() Response {
			res := answer(jsonPatch(`[{"op":"replace","path":"/name","value":5}]`))
			return res
		},
		core.CodeSchemaNotFound: func() Response {
			res := served(t, schemas, "GET", "schemas/{resource}", Request{Params: []string{"gadgets"}})
			return res
		},
		filter.ECodeSortFieldNotAllowed: func() Response {
			res := answer(list(quarry.ListInput{Sort: "status"}))
			return res
		},
		filter.ECodeSortFieldLimit: func() Response {
			res := answer(list(quarry.ListInput{Sort: repeated(32, "name", ",")}))
			return res
		},
		filter.ECodeInvalidCursor: func() Response {
			// The cursor is opaque until the list is built under its keyset.
			req, err := items.ParseListInput(quarry.ListInput{Sort: "name", Cursor: "not-a-cursor"})
			require.NoError(t, err)
			_, err = quarryplan.List(items, req, quarry.Scope{})
			res := answer(err)
			return res
		},
		filter.ECodeInvalidRelation: func() Response {
			res := answer(list(quarry.ListInput{Include: []string{"name"}}))
			return res
		},
		core.CodePatchPolicyForbidden: func() Response {
			res := answer(jsonPatch(`[{"op":"replace","path":"/name","value":"x"}]`, policy(patch.ForbidPaths("/name"))))
			return res
		},
		core.CodePatchPolicyValue: func() Response {
			res := answer(jsonPatch(`[{"op":"replace","path":"/name","value":"x"}]`,
				policy(patch.ConstrainValues("/name", patch.ValueConstraint{AllowedValues: []any{"y"}}))))
			return res
		},
		filter.ECodeInvalidJSON: func() Response {
			res := answer(filterErr(`{"name":`))
			return res
		},
		filter.ECodeInvalidEnumValue: func() Response {
			res := answer(filterErr(`{"status":"lost"}`))
			return res
		},
		filter.ECodeArrayTooLarge: func() Response {
			res := answer(filterErr(`{"name":{"$in":[` + repeated(def.MaxArraySize+1, `"v%d"`, ",") + `]}}`))
			return res
		},
		filter.ECodeMaxConditions: func() Response {
			res := answer(filterErr(`{"$or":[` + repeated(def.MaxConditions+1, `{"name":"v%d"}`, ",") + `]}`))
			return res
		},
		filter.ECodeInvalidGeoCoords: func() Response {
			res := answer(filterErr(`{"location":{"$near":{"lat":999,"lon":-74.006,"distance":"5km"}}}`))
			return res
		},
		filter.ECodeInvalidDistance: func() Response {
			res := answer(filterErr(`{"location":{"$near":{"lat":40.71,"lon":-74.00,"distance":"5parsecs"}}}`))
			return res
		},
		filter.ECodeInvalidGeoPolygon: func() Response {
			res := answer(filterErr(`{"location":{"$within":{"points":[{"lat":40.77,"lon":-73.98},{"lat":40.73,"lon":-74.02}]}}}`))
			return res
		},
		filter.ECodeGeoNotSupported: func() Response {
			// The items compile for SQLite, which has no geography.
			res := answer(build(`{"spot":{"$near":{"lat":40.71,"lon":-74.00,"distance":"5km"}}}`))
			return res
		},
		filter.ECodeInvalidUUID: func() Response {
			res := answer(filterErr(`{"owner":"not-a-uuid"}`))
			return res
		},
		core.CodeRelationVerbNotAllowed: func() Response {
			parsed, err := patch.NewParser(relationTestSchema(t), nil).Parse([]byte(`[{"op":"test","path":"/tags","value":["a"]}]`))
			require.NoError(t, err)
			_, err = patch.BuildPatchSQL(parsed, filter.SQLiteDialect{})
			res := answer(err)
			return res
		},
		core.CodeRelationValueInvalid: func() Response {
			res := answer(jsonPatch(`[{"op":"add","path":"/tags","value":[]}]`))
			return res
		},
		core.CodeRelationPatchTooLarge: func() Response {
			res := answer(jsonPatch(`[{"op":"add","path":"/tags","value":[` + repeated(patch.DefaultMaxRelationValues+1, "%d", ",") + `]}]`))
			return res
		},
		core.CodeRequiredMember: func() Response {
			res := served(t, routes, "POST", "", Request{Media: "application/json", Body: strings.NewReader(`{"name":"a"}`)})
			return res
		},
		core.CodeMemberNotWritable: func() Response {
			_, err := items.ParseCreate([]byte(`{"id":1,"owner":"00000000-0000-0000-0000-000000000001"}`))
			res := answer(err)
			return res
		},
		core.CodeTooManyCreateRows: func() Response {
			_, err := items.ParseCreateBatch([]byte(`[` + repeated(quarry.DefaultMaxRows+1, `{"id":%d}`, ",") + `]`))
			res := answer(err)
			return res
		},
		core.CodeDuplicateBatchRows: func() Response {
			rows, err := items.ParseCreateBatch([]byte(`[{"id":1},{"id":1}]`))
			require.NoError(t, err)
			_, err = quarryplan.Create(t.Context(), items, rows, quarry.Scope{})
			res := answer(err)
			return res
		},
		core.CodeConflictTargetUnscoped: func() Response {
			// The key of a tenant-scoped resource keyed by id alone spans tenants.
			res := createOnConflict(t, `{"id":"a","code":"c"}`, quarry.TenantColumn("tenant_id"))
			return res
		},
		core.CodeConflictTargetFilled: func() Response {
			// The database fills the key, so no row's value of it is known.
			res := createOnConflict(t, `{"code":"c"}`, quarry.DatabaseKeys())
			return res
		},
		// The codes below are raised once a store has read or written, which
		// no store here runs; the corpus raises each on every provider
		// (TestCorpus/SDKWire records them). Each is the error quarry returns.
		core.CodeStoredValueDiffers: func() Response {
			judged := core.NewError(core.CodeStoredValueDiffers, `member "owner" is not written by a replace, and its value is not the stored one`,
				core.WithPath("/owner"), core.WithField("owner"))
			res := answer(fmt.Errorf("quarry: items: %w", judged))
			return res
		},
		core.CodeConflict: func() Response {
			res := answer(violated(&core.ConstraintError{Table: "items", Kind: core.ConstraintUnique, Key: true, Index: -1}))
			return res
		},
		core.CodeTooManyRows: func() Response {
			res := answer(fmt.Errorf("quarry: items: %w", quarry.ErrTooManyRows))
			return res
		},
		core.CodeReferenceViolated: func() Response {
			res := answer(violated(&core.ConstraintError{Table: "items", Kind: core.ConstraintReference, Constraint: "items_owner_fkey", Index: -1}))
			return res
		},
		core.CodeCheckViolated: func() Response {
			res := answer(violated(&core.ConstraintError{Table: "items", Kind: core.ConstraintCheck, Constraint: "items_rank_check", Index: -1}))
			return res
		},
		core.CodeNotNullViolated: func() Response {
			res := answer(violated(&core.ConstraintError{Table: "items", Kind: core.ConstraintNotNull, Columns: []string{"name"}, Member: "name", Index: -1}))
			return res
		},
		core.CodeNotFound: func() Response {
			res := answer(fmt.Errorf("quarry: items: %w", quarry.ErrNotFound))
			return res
		},
		core.CodePreconditionFailed: func() Response {
			header := textproto.MIMEHeader{"If-Match": {`"stale"`}}
			res := served(t, routes, "POST", "", Request{Header: header, Media: "application/json", Body: strings.NewReader(`{"id":1}`)})
			return res
		},
		core.CodePreconditionRequired: func() Response {
			res := served(t, routes, "PATCH", "{id}", Request{Params: []string{"1"}, Media: "application/merge-patch+json", Body: strings.NewReader(`{"name":"n"}`)})
			return res
		},
		core.CodePreferenceRefused: func() Response {
			header := textproto.MIMEHeader{"Prefer": {"handling=strict, respond-async"}}
			res := served(t, routes, "GET", "", Request{Header: header})
			return res
		},
		core.CodeUnsupportedMediaType: func() Response {
			res := served(t, routes, "POST", "", Request{Media: "text/plain", Body: strings.NewReader(`{"id":1}`)})
			return res
		},
		core.CodeSchemaEncodingFailed: func() Response {
			res, err := schemaFailed(ResponseHeader{}, fmt.Errorf("encoding items: %w", core.CodeSchemaEncodingFailed))
			require.Error(t, err, "the failure comes back for the binding to report")
			return res
		},
		core.CodeTenantUnbound: func() Response {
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
		core.CodeSchemaViewFailed: func() Response {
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
		core.CodeBodyIncomplete: func() Response {
			res, failure := Failure(t.Context(), &core.BodyReadError{Table: "items", Request: "patch", Err: io.ErrUnexpectedEOF})
			require.ErrorIs(t, failure, io.ErrUnexpectedEOF, "the failure comes back for the binding to report")
			return res
		},
		core.CodeRequestCanceled: func() Response {
			res, failure := Failure(cancelled(t), context.Canceled)
			require.ErrorIs(t, failure, context.Canceled, "the failure comes back for the binding to report")
			return res
		},
		core.CodeDeadlineExceeded: func() Response {
			res, failure := Failure(expired(t), context.DeadlineExceeded)
			require.ErrorIs(t, failure, context.DeadlineExceeded, "the failure comes back for the binding to report")
			return res
		},
		core.CodeTransactionAborted: func() Response {
			res, failure := Failure(t.Context(), quarry.ErrSerialization)
			require.ErrorIs(t, failure, quarry.ErrSerialization, "the failure comes back for the binding to report")
			return res
		},
		core.CodeCommitUnknown: func() Response {
			res, failure := Failure(t.Context(), quarry.ErrCommitUnknown)
			require.ErrorIs(t, failure, quarry.ErrCommitUnknown, "the failure comes back for the binding to report")
			return res
		},
		core.CodeInternal: func() Response {
			res, failure := Failure(t.Context(), errors.New("connection refused"))
			require.Error(t, failure, "the failure comes back for the binding to report")
			return res
		},
	}

	for _, code := range core.Codes() {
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
	assert.Len(t, cases, len(core.Codes()), "a case for a code the catalog does not define")
}

// The catalog is the grammars' codes and those of the verbs, schema
// discovery, the protocol and the failures no request is to blame for,
// and none lists a code outside it.
func TestCodes_TheGrammarsListTheCatalog(t *testing.T) {
	catalog := core.Codes()
	assert.True(t, slices.IsSorted(catalog))
	discovery := []core.Code{core.CodeSchemaNotFound, core.CodeSchemaEncodingFailed, core.CodeSchemaViewFailed}
	create := []core.Code{
		core.CodeRequiredMember, core.CodeMemberNotWritable, core.CodeTooManyCreateRows, core.CodeDuplicateBatchRows,
		core.CodeConflictTargetUnscoped, core.CodeConflictTargetFilled,
	}
	replace := []core.Code{core.CodeStoredValueDiffers}
	bodies := []core.Code{core.CodeUnsupportedMediaType}
	store := []core.Code{
		core.CodeConflict, core.CodeTooManyRows, core.CodeReferenceViolated, core.CodeCheckViolated, core.CodeNotNullViolated,
		core.CodeNotFound, core.CodeTenantUnbound,
	}
	protocol := []core.Code{core.CodePreconditionFailed, core.CodePreconditionRequired, core.CodePreferenceRefused}
	failures := []core.Code{
		core.CodeBodyIncomplete, core.CodeRequestCanceled, core.CodeDeadlineExceeded, core.CodeTransactionAborted,
		core.CodeCommitUnknown, core.CodeInternal,
	}
	listed := slices.Concat(filter.Codes(), patch.Codes(), discovery, create, replace, bodies, store, protocol, failures)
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
