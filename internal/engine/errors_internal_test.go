//go:build unit

package engine_test

import (
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

type fieldRuleTag struct {
	ID   int64  `json:"id"   db:"id"`
	Name string `json:"name" db:"name" quarry:"filter"`
}

type fieldRuleItem struct {
	ID       int64          `json:"id"       db:"id"       quarry:"filter,sort"`
	Owner    uuid.UUID      `json:"owner"    db:"owner"    quarry:"filter"`
	Name     string         `json:"name"     db:"name"     quarry:"filter,sort,patch" patch_ops:"replace,test,move"`
	Note     *string        `json:"note"     db:"note"     quarry:"patch" patch_ops:"replace,remove,move"`
	Memo     *string        `json:"memo"     db:"memo"     quarry:"patch" patch_ops:"replace"`
	Title    string         `json:"title"    db:"title"    quarry:"patch" maxlen:"3"`
	Status   string         `json:"status"   db:"status"   quarry:"filter,patch" enum:"active,offline"`
	Rank     int64          `json:"rank"     db:"rank"     quarry:"filter,sort,patch"`
	Count    int64          `json:"count,string" db:"count" quarry:"filter"`
	Active   bool           `json:"active"   db:"active"   quarry:"filter"`
	Seen     time.Time      `json:"seen"     db:"seen"     quarry:"filter"`
	Scores   []int64        `json:"scores"   db:"scores"   quarry:"filter"`
	Attrs    map[string]any `json:"attrs"    db:"attrs"    quarry:"filter,patch" paths:"size:int"`
	Location map[string]any `json:"location" db:"location" quarry:"filter" filter_ops:"near,within" geo:"jsonb"`
	Spot     map[string]any `json:"spot"     db:"spot"     quarry:"filter" filter_ops:"near" geo:"geography"`
	Derived  string         `json:"derived"  db:"-"`
}

// fieldRuleItems is a resource with a field of every kind a field code
// refuses a value of, a relation, and document members patch may write.
func fieldRuleItems(t *testing.T) *quarry.Resource[fieldRuleItem] {
	t.Helper()
	p := compiling(t, filtersql.SQLite())
	tags, err := quarry.Define[fieldRuleTag]("tags")
	require.NoError(t, err)
	itemsDef, err := quarry.Define[fieldRuleItem]("items", quarry.CustomizeSchemas(func(s quarry.Schemas) error {
		addPathErr := s.Patch.AddPath("/attrs/**", &patch.PathSchema{
			AllowedOps: []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpRemove},
			DataType:   core.FieldTypeAny, SQLColumn: "attrs",
		})
		return addPathErr
	}))
	require.NoError(t, err)
	model, err := quarry.NewModel(quarry.Related(itemsDef, "tags", quarry.ManyToMany(tags, quarry.Through("item_tags", "item_id", "tag_id"), quarry.Writable())))
	require.NoError(t, err)
	bound, err := model.Bind(p)
	require.NoError(t, err)
	items := quarry.Of(bound, itemsDef)
	return items
}

// fieldRequest is one request that raises a code about one field: the call
// site family it stands for, and the field the error must name.
type fieldRequest struct {
	site  string
	raise func(t *testing.T) error
	field string
}

// fieldRule is what a code's errors carry in details.field: the requests
// that raise it about one field, or why it is about no one field.
type fieldRule struct {
	requests []fieldRequest
	noField  string
}

// Every code is decided against quarryerr's field rule: a code raised about one
// field names it in details.field, as the request named it, at every call
// site family; a code about the request as a whole says so. A code added to
// the table fails here until it is decided.
func TestErrorFields_EveryCodeIsDecided(t *testing.T) {
	rules := fieldRules(t, fieldRuleItems(t))
	for _, code := range quarryerr.Codes() {
		t.Run(code.String(), func(t *testing.T) {
			rule, ok := rules[code]
			require.True(t, ok, "%s is undecided: name a request raising it and the field it names, or why it is about no one field", code)
			if rule.noField != "" {
				assert.Empty(t, rule.requests, "a code about no one field names no request")
				return
			}
			require.NotEmpty(t, rule.requests, "a field code names the requests that raise it")
			for _, req := range rule.requests {
				t.Run(req.site, func(t *testing.T) {
					err := req.raise(t)
					pe, ok := errors.AsType[*quarryerr.Error](err)
					require.True(t, ok, "%v is no Error", err)
					assert.Equal(t, code.String(), pe.Code, pe.Message)
					assert.Equal(t, req.field, pe.Details[quarryerr.DetailField], pe.Message)
				})
			}
		})
	}
	for code := range rules {
		assert.Contains(t, quarryerr.Codes(), code, "a rule for a code the table does not define")
	}
}

func fieldRules(t *testing.T, items *quarry.Resource[fieldRuleItem]) map[quarryerr.Code]fieldRule {
	t.Helper()
	def := core.DefaultConfig()
	repeated := func(n int, item string) string {
		repeated := strings.TrimSuffix(strings.Repeat(item+",", n), ",")
		return repeated
	}
	filterDoc := func(f string) func(*testing.T) error {
		filterDoc := func(*testing.T) error {
			_, err := items.Table().ParseFilterWithCost(f, 1<<20)
			return err
		}
		return filterDoc
	}
	list := func(in quarry.ListInput) func(*testing.T) error {
		fn := func(*testing.T) error {
			_, err := items.Table().ParseListInput(in)
			return err
		}
		return fn
	}
	query := func(q url.Values) func(*testing.T) error {
		query := func(*testing.T) error {
			_, err := items.Table().ParseList(q)
			return err
		}
		return query
	}
	build := func(f string) func(*testing.T) error {
		fn := func(t *testing.T) error {
			req, err := items.Table().ParseListInput(quarry.ListInput{Filter: f})
			require.NoError(t, err)
			_, err = engine.Of(items.Table()).BuildList((*engine.ListRequest)(req), engine.Scope{})
			return err
		}
		return fn
	}
	jsonPatch := func(body string, opts ...quarry.PatchOption) func(*testing.T) error {
		jsonPatch := func(*testing.T) error {
			_, err := items.Table().ParsePatch([]byte(body), opts...)
			return err
		}
		return jsonPatch
	}
	merge := func(body string) func(*testing.T) error {
		merge := func(*testing.T) error {
			_, err := items.Table().ParseMergePatch([]byte(body))
			return err
		}
		return merge
	}
	create := func(body string) func(*testing.T) error {
		create := func(*testing.T) error {
			_, err := items.Table().ParseCreate([]byte(body))
			return err
		}
		return create
	}
	replace := func(body string) func(*testing.T) error {
		replace := func(*testing.T) error {
			_, err := items.Table().ParseReplace([]byte(body))
			return err
		}
		return replace
	}
	// judged replaces stored with body, judging the members body holds
	// to it as Replace does under the row's lock.
	judged := func(body string, stored fieldRuleItem) func(*testing.T) error {
		judged := func(t *testing.T) error {
			req, err := items.Table().ParseReplace([]byte(body))
			require.NoError(t, err)
			core := engine.Of(items.Table()).Core
			held, err := core.HeldMembers((*engine.ReplaceRequest)(req), engine.Key{stored.ID})
			require.NoError(t, err)
			err = core.JudgeHeld(held, engine.RowsOf([]fieldRuleItem{stored}))
			return err
		}
		return judged
	}
	createBatch := func(body string) func(*testing.T) error {
		createBatch := func(*testing.T) error {
			_, err := items.Table().ParseCreateBatch([]byte(body))
			return err
		}
		return createBatch
	}
	parsed := func(t *testing.T, body string) *patch.ParsedPatch {
		t.Helper()
		p, err := items.Table().ParsePatch([]byte(body))
		require.NoError(t, err)
		return p
	}
	update := func(body string) func(*testing.T) error {
		fn := func(t *testing.T) error {
			_, err := engine.Of(items.Table()).BuildUpdate(parsed(t, body), quarry.ByID(int64(1)), engine.Scope{})
			return err
		}
		return fn
	}
	apply := func(body string) func(*testing.T) error {
		fn := func(*testing.T) error {
			_, err := items.ApplyPatch([]byte(body), fieldRuleItem{Name: "a", Attrs: map[string]any{}})
			return err
		}
		return fn
	}
	policy := func(t *testing.T, opt patch.PolicyOption) quarry.PatchOption {
		pc, err := patch.NewPatchPolicyConstraints(opt)
		require.NoError(t, err)
		policy := quarry.WithPatchConstraints(pc)
		return policy
	}
	deepDoc := strings.Repeat(`{"a":`, def.MaxDepth+1) + "1" + strings.Repeat("}", def.MaxDepth+1)
	distinctKeys := func(n int) string {
		keys := make([]string, n)
		for i := range keys {
			keys[i] = strconv.Itoa(i)
		}
		distinctKeys := strings.Join(keys, ",")
		return distinctKeys
	}

	rules := map[quarryerr.Code]fieldRule{
		quarryerr.CodeQueryTooExpensive: {noField: "a budget the whole filter spends"},
		quarryerr.CodeInvalidArray: {requests: []fieldRequest{
			{"set operand", filterDoc(`{"name":{"$in":"a"}}`), "name"},
		}},
		quarryerr.CodeInputTooLarge: {noField: "the filter's size"},
		quarryerr.CodeOpNotAllowed: {requests: []fieldRequest{
			{"JSON Patch", jsonPatch(`[{"op":"remove","path":"/name"}]`), "name"},
			{"merge patch", merge(`{"memo":null}`), "memo"},
			{"JSON Patch null", jsonPatch(`[{"op":"replace","path":"/memo","value":null}]`), "memo"},
			{"replace", judged(`{"name":"a","title":"t","status":"active","rank":1,"memo":null}`, fieldRuleItem{Memo: new("kept")}), "memo"},
		}},
		quarryerr.CodeCursorTooLarge:   {noField: "a page boundary's cursor, which every sort key writes"},
		quarryerr.CodeTooManyOps:       {noField: "the patch's operation count"},
		quarryerr.CodeInvalidListParam: {noField: "a list parameter, which details.parameter names"},
		quarryerr.CodeTestOpSQL: {requests: []fieldRequest{
			{"compiled test", update(`[{"op":"test","path":"/name","value":"x"}]`), "name"},
		}},
		quarryerr.CodeOpNotSQLCompilable: {requests: []fieldRequest{
			{"compiled move", update(`[{"op":"move","from":"/note","path":"/name"}]`), "name"},
			{"batch member", func(t *testing.T) error {
				rows := []engine.RowUpdate{{Key: quarry.Key{int64(1)}, Patch: parsed(t, `[{"op":"remove","path":"/attrs/old"}]`)}}
				_, err := engine.Of(items.Table()).BuildUpdateBatch(rows, engine.Scope{})
				return err
			}, "attrs"},
		}},
		quarryerr.CodeUnknownField: {requests: []fieldRequest{
			{"filter", filterDoc(`{"colour":"red"}`), "colour"},
			{"flat filter", query(url.Values{"colour": {"red"}}), "colour"},
			{"include", list(quarry.ListInput{Include: []string{"nope"}}), "nope"},
			{"facet", list(quarry.ListInput{Facets: []string{"nope"}}), "nope"},
			{"field mask", list(quarry.ListInput{Fields: []string{"nmae"}}), "nmae"},
		}},
		quarryerr.CodeInvalidOperator: {requests: []fieldRequest{
			{"operator not allowed", filterDoc(`{"rank":{"$like":"1%"}}`), "rank"},
			{"unknown operator", filterDoc(`{"rank":{"$nope":1}}`), "rank"},
			{"equality not allowed", filterDoc(`{"location":"here"}`), "location"},
			{"relation predicate", filterDoc(`{"tags":{"$some":{"name":{"$near":{}}}}}`), "name"},
			{"repeated flat filter", query(url.Values{"rank_gte": {"1", "2"}}), "rank"},
		}},
		quarryerr.CodeValueTypeMismatch: {requests: []fieldRequest{
			{"integer", filterDoc(`{"rank":"high"}`), "rank"},
			{"timestamp", filterDoc(`{"seen":"yesterday"}`), "seen"},
			{"pattern", filterDoc(`{"name":{"$like":"a\\"}}`), "name"},
			{"document", filterDoc(`{"attrs":null}`), "attrs"},
			{"document path", filterDoc(`{"attrs.size":"big"}`), "attrs.size"},
			{"array element", filterDoc(`{"scores":{"$contains":["x"]}}`), "scores"},
			{"quoted wire form", filterDoc(`{"count":5}`), "count"},
			{"null test", filterDoc(`{"scores":{"$null":"yes"}}`), "scores"},
			{"flat boolean", query(url.Values{"active": {"maybe"}}), "active"},
		}},
		quarryerr.CodeDepthExceeded: {requests: []fieldRequest{
			{"document depth", filterDoc(`{"attrs":` + deepDoc + `}`), "attrs"},
			{"patch pointer", jsonPatch(`[{"op":"replace","path":"/attrs` + strings.Repeat("/a", def.MaxDepth) + `","value":1}]`), "attrs"},
		}},
		quarryerr.CodeInvalidPatchOp: {requests: []fieldRequest{
			{"value required", jsonPatch(`[{"op":"replace","path":"/name"}]`), "name"},
			{"from required", jsonPatch(`[{"op":"move","path":"/name"}]`), "name"},
		}},
		quarryerr.CodePatchFieldNotFound: {requests: []fieldRequest{
			{"JSON Patch", jsonPatch(`[{"op":"replace","path":"/colour","value":"x"}]`), "colour"},
			{"merge patch", merge(`{"colour":"x"}`), "colour"},
		}},
		quarryerr.CodePatchValueInvalid: {requests: []fieldRequest{
			{"type", jsonPatch(`[{"op":"replace","path":"/name","value":5}]`), "name"},
			{"null", jsonPatch(`[{"op":"replace","path":"/rank","value":null}]`), "rank"},
			{"enum", jsonPatch(`[{"op":"replace","path":"/status","value":"lost"}]`), "status"},
			{"bound", jsonPatch(`[{"op":"replace","path":"/title","value":"long"}]`), "title"},
			{"relation value", jsonPatch(`[{"op":"replace","path":"/tags","value":"x"}]`), "tags"},
			{"merge patch", merge(`{"name":5}`), "name"},
			{"applied test", apply(`[{"op":"test","path":"/name","value":"b"}]`), "name"},
			{"applied member", apply(`[{"op":"remove","path":"/attrs/missing"}]`), "attrs"},
			{"stored member", func(t *testing.T) error {
				plan, err := engine.Of(items.Table()).BuildUpdate(parsed(t, `[{"op":"replace","path":"/attrs/color","value":"red"}]`), quarry.ByID(int64(1)), engine.Scope{})
				require.NoError(t, err)
				err = engine.CompiledUpdate(plan).ConflictError(0)
				return err
			}, "attrs"},
		}},
		quarryerr.CodeSchemaNotFound: {noField: "a resource lookup"},
		quarryerr.CodeSortFieldNotAllowed: {requests: []fieldRequest{
			{"not sortable", list(quarry.ListInput{Sort: "status"}), "status"},
			{"named twice", list(quarry.ListInput{Sort: "name,-name"}), "name"},
		}},
		quarryerr.CodeSortFieldLimit:  {noField: "the sort's key count"},
		quarryerr.CodeInvalidCursor:   {noField: "the cursor, an opaque token of every sort key"},
		quarryerr.CodeInvalidRelation: {requests: []fieldRequest{{"include", list(quarry.ListInput{Include: []string{"name"}}), "name"}}},
		quarryerr.CodePatchPolicyForbidden: {requests: []fieldRequest{
			{"forbidden path", func(t *testing.T) error {
				err := jsonPatch(`[{"op":"replace","path":"/name","value":"x"}]`, policy(t, patch.ForbidPaths("/name")))(t)
				return err
			}, "name"},
		}},
		quarryerr.CodePatchPolicyValue: {requests: []fieldRequest{
			{"value constraint", func(t *testing.T) error {
				constrain := patch.ConstrainValues("/name", patch.ValueConstraint{AllowedValues: []any{"y"}})
				err := jsonPatch(`[{"op":"replace","path":"/name","value":"x"}]`, policy(t, constrain))(t)
				return err
			}, "name"},
		}},
		quarryerr.CodeInvalidJSON: {requests: []fieldRequest{
			{"relation predicate", filterDoc(`{"tags":{"$some":"x"}}`), "tags"},
			{"element condition", filterDoc(`{"scores":{"$some":{"$or":5}}}`), "scores"},
		}},
		quarryerr.CodeInvalidEnumValue: {requests: []fieldRequest{{"enum", filterDoc(`{"status":"lost"}`), "status"}}},
		quarryerr.CodeArrayTooLarge: {requests: []fieldRequest{
			{"set operand", filterDoc(`{"name":{"$in":[` + repeated(def.MaxArraySize+1, `"v"`) + `]}}`), "name"},
		}},
		quarryerr.CodeMaxConditions: {noField: "the filter's condition count"},
		quarryerr.CodeInvalidGeoCoords: {requests: []fieldRequest{
			{"point", filterDoc(`{"location":{"$near":{"lat":999,"lon":-74.006,"distance":"5km"}}}`), "location"},
		}},
		quarryerr.CodeInvalidDistance: {requests: []fieldRequest{
			{"distance", filterDoc(`{"location":{"$near":{"lat":40.71,"lon":-74.00,"distance":"5parsecs"}}}`), "location"},
		}},
		quarryerr.CodeInvalidGeoPolygon: {requests: []fieldRequest{
			{"polygon", filterDoc(`{"location":{"$within":{"points":[{"lat":40.77,"lon":-73.98},{"lat":40.73,"lon":-74.02}]}}}`), "location"},
		}},
		quarryerr.CodeGeoNotSupported: {requests: []fieldRequest{
			{"dialect", build(`{"spot":{"$near":{"lat":40.71,"lon":-74.00,"distance":"5km"}}}`), "spot"},
		}},
		quarryerr.CodeInvalidUUID: {requests: []fieldRequest{{"uuid", filterDoc(`{"owner":"not-a-uuid"}`), "owner"}}},
		quarryerr.CodeRelationVerbNotAllowed: {requests: []fieldRequest{
			{"compiled relation test", func(t *testing.T) error {
				schema, err := patch.NewPatchSchema("items", map[string]*patch.PathSchema{
					"/tags": {
						AllowedOps: []patch.PatchOp{patch.PatchOpTest},
						DataType:   core.FieldTypeArray, GoType: reflect.TypeFor[[]string](),
						Relation: &core.RelationSchema{JoinTable: "item_tags", SourceColumns: []string{"item_id"}, TargetColumns: []string{"tag_id"}},
					},
				})
				require.NoError(t, err)
				p, err := patch.NewParser(schema, nil).Parse([]byte(`[{"op":"test","path":"/tags","value":["a"]}]`))
				require.NoError(t, err)
				_, err = patchtest.Render(p, filtersql.SQLite(), nil)
				return err
			}, "tags"},
		}},
		quarryerr.CodeRelationValueInvalid: {requests: []fieldRequest{
			{"empty add", jsonPatch(`[{"op":"add","path":"/tags","value":[]}]`), "tags"},
		}},
		quarryerr.CodeRelationPatchTooLarge: {requests: []fieldRequest{
			{"keys", jsonPatch(`[{"op":"add","path":"/tags","value":[` + distinctKeys(patch.DefaultMaxRelationValues+1) + `]}]`), "tags"},
		}},
		quarryerr.CodeSchemaEncodingFailed: {noField: "a schema document the server could not encode"},
		quarryerr.CodeSchemaViewFailed:     {noField: "a view function the server could not run"},
		quarryerr.CodeTenantUnbound:        {noField: "a scope the server built for a resource that declares no tenancy"},
		quarryerr.CodeUnsupportedMediaType: {noField: "a request body's media type, which no field holds"},
		quarryerr.CodeBodyIncomplete:       {noField: "a request body the server did not receive whole"},
		quarryerr.CodeRequestCanceled:      {noField: "a request cancelled before it finished"},
		quarryerr.CodeDeadlineExceeded:     {noField: "a request past its deadline"},
		quarryerr.CodeTransactionAborted:   {noField: "a transaction the database aborted"},
		quarryerr.CodeCommitUnknown:        {noField: "a commit whose outcome is unknown"},
		quarryerr.CodeInternal:             {noField: "a failure of the server no request is to blame for"},
		quarryerr.CodeUnauthenticated:      {noField: "who sent the request"},
		quarryerr.CodeForbidden:            {noField: "what the request's principal may do"},
		quarryerr.CodeRequiredMember: {requests: []fieldRequest{
			{"create", create(`{"name":"a"}`), "id"},
			{"batch row", createBatch(`[{"id":1},{"name":"a"}]`), "id"},
			{"replace", replace(`{"title":"t","status":"active","rank":1,"memo":null}`), "name"},
		}},
		quarryerr.CodeMemberNotWritable: {requests: []fieldRequest{
			{"create", create(`{"id":1,"owner":"00000000-0000-0000-0000-000000000001"}`), "owner"},
			{"batch row", createBatch(`[{"id":1},{"id":2,"count":"3"}]`), "count"},
			{"replace", replace(`{"derived":"x"}`), "derived"},
		}},
		quarryerr.CodeStoredValueDiffers: {requests: []fieldRequest{
			{"replace", judged(`{"name":"a","title":"t","status":"active","rank":1,"memo":null,"owner":"00000000-0000-0000-0000-000000000002"}`,
				fieldRuleItem{Owner: uuid.MustParse("00000000-0000-0000-0000-000000000001")}), "owner"},
		}},
		quarryerr.CodeTooManyCreateRows:  {noField: "the batch's row count"},
		quarryerr.CodeDuplicateBatchRows: {noField: "two rows of the batch, which details.rows names, sharing a key or every column of a unique constraint"},
		quarryerr.CodeConflict:           {noField: "the key or a unique constraint, which details.key or details.constraint names"},
		quarryerr.CodeTooManyRows:        {noField: "the rows the request reaches"},
		quarryerr.CodeReferenceViolated:  {noField: "a foreign key, which the answer leaves unnamed"},
		quarryerr.CodeCheckViolated:      {noField: "a check constraint, which the answer leaves unnamed"},
		quarryerr.CodeNotNullViolated: {requests: []fieldRequest{
			{"a write the database refuses", func(t *testing.T) error {
				violated := &quarryerr.ConstraintError{Table: "items", Kind: quarryerr.ConstraintNotNull, Columns: []string{"note"}, Members: []string{"note"}, Index: -1}
				coded, ok := exchange.Coded(violated)
				require.True(t, ok)
				return coded
			}, "note"},
		}},
		quarryerr.CodeValueOutOfRange: {requests: []fieldRequest{
			{"a write whose value its column cannot hold", func(t *testing.T) error {
				violated := &quarryerr.ConstraintError{Table: "items", Kind: quarryerr.ConstraintRange, Columns: []string{"note"}, Members: []string{"note"}, Index: -1}
				coded, ok := exchange.Coded(violated)
				require.True(t, ok)
				return coded
			}, "note"},
		}},
		quarryerr.CodeNotFound:               {noField: "the row's key"},
		quarryerr.CodePreconditionFailed:     {noField: "the row's state, which If-Match names"},
		quarryerr.CodePreconditionRequired:   {noField: "a header, which details.header names"},
		quarryerr.CodeBodyTooLarge:           {noField: "the body's size"},
		quarryerr.CodeBodyMalformed:          {noField: "the body's text"},
		quarryerr.CodePreferenceRefused:      {noField: "the request's preferences, which details.tokens names"},
		quarryerr.CodeConflictTargetUnscoped: {noField: "the conflict target, which details.constraint names, or the key"},
		quarryerr.CodeConflictTargetFilled:   {noField: "the conflict target, which details.constraint names, or the key"},
		quarryerr.CodeConflictTargetUnusable: {noField: "the conflict target's constraint, which details.constraint names"},
	}
	return rules
}
