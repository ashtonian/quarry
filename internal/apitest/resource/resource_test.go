//go:build unit

package resource_test

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"reflect"
	"slices"
	"testing"
	"time"
	"uuid"

	googleuuid "github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtermem"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

func TestNew_RefusesBadDeclarations(t *testing.T) {
	for name, build := range map[string]func() error{
		"table": func() error { _, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets; DROP"); return err },
		"key column": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.PrimaryKey("uuid"))
			return err
		},
		"tenant column": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.TenantColumn("org_id"))
			return err
		},
		"deleted column": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.DeletedColumn("removed_at"))
			return err
		},
		"zero page": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.PageSize(0, 10))
			return err
		},
		"max below def": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.PageSize(20, 10))
			return err
		},
		"negative estimate threshold": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.EstimateThreshold(-1))
			return err
		},
		"a total's bound of 0": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.TotalsUpTo(0))
			return err
		},
		"a negative total's bound": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.TotalsUpTo(-1))
			return err
		},
		"an aggregation bound of 0": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.MaxAggregatedRows(0))
			return err
		},
		"an aggregation bound with no row past it": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.MaxAggregatedRows(math.MaxInt64))
			return err
		},
		"relation column": func() error {
			_, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.PrimaryKey("tags"))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) { assert.Error(t, build()) })
	}
	assert.Panics(t, func() { quarry.MustNew[fixture.Widget](fixture.OnSQLite, "widgets", quarry.PrimaryKey("nope")) })
}

type hiddenStampA struct {
	Stamp string `json:"-"`
}

type hiddenStampB struct {
	Stamp string `json:"-"`
}

// Fields the field-name tag hides keep their columns, so two of them on one
// column are refused as any two fields are, at one depth or two.
func TestNew_RefusesHiddenFieldsSharingAColumn(t *testing.T) {
	type oneDepth struct {
		hiddenStampA
		hiddenStampB
		ID string `json:"id" db:"id"`
	}
	type twoDepths struct {
		hiddenStampA
		ID    string `json:"id" db:"id"`
		Stamp string `json:"-"`
	}
	_, err := quarry.New[oneDepth](fixture.OnSQLite, "stamps")
	require.ErrorContains(t, err, `fields Stamp and Stamp are both column "stamp"`)
	_, err = quarry.New[twoDepths](fixture.OnSQLite, "stamps")
	require.ErrorContains(t, err, `fields Stamp and Stamp are both column "stamp"`)
}

// A column beginning with the prefix of the columns quarry's statements
// compute is refused in any case, naming the field and the column: an
// expansion names those columns beside the table's.
func TestNew_RefusesTheComputedColumnPrefix(t *testing.T) {
	type lower struct {
		ID   string `json:"id"   db:"id"`
		Rank int    `json:"rank" db:"quarry__rank"`
	}
	type mixed struct {
		ID   string `json:"id"   db:"id"`
		More bool   `json:"more" db:"Quarry__More"`
	}
	_, err := quarry.New[lower](fixture.OnSQLite, "ranked")
	require.EqualError(t, err, `quarry: ranked: field Rank: column "quarry__rank" begins with "quarry__", which names the columns quarry's statements compute`)
	_, err = quarry.New[mixed](fixture.OnSQLite, "ranked")
	require.ErrorContains(t, err, `field More: column "Quarry__More" begins with "quarry__"`)
}

func TestNew_RefusesMisspeltTagKeys(t *testing.T) {
	type row struct {
		ID   string `json:"id" db:"id"`
		Name string `json:"name" db:"name" quarry:"filter" filter_op:"eq"`
	}
	_, err := quarry.New[row](fixture.OnSQLite, "rows")
	require.ErrorContains(t, err, `field Name of resource_test.row has tag key "filter_op"; did you mean "filter_ops"?`)
	_, err = quarry.New[row](fixture.OnSQLite, "rows", quarry.ParserOptions(core.WithGeneratorOptions(core.WithForeignTagKeys("filter_op"))))
	require.NoError(t, err)
}

type taggedBase struct {
	N string `json:"n" db:"n" quarry:"patch"`
}

type taggedMember struct {
	Role string `json:"role" quarry:"server"`
}

type opsMember struct {
	Role string `json:"role" patch_ops:"replace"`
}

// New refuses a tag where quarry would pass over it, naming the field and
// the tag: a server tag it passed over would leave the field to clients.
func TestNew_RefusesTagsThatDoNothing(t *testing.T) {
	type serverEmbedded struct {
		ID         string `json:"id" db:"id"`
		taggedBase `quarry:"server"`
	}
	type excludedEmbedded struct {
		ID         string `json:"id" db:"id"`
		taggedBase `quarry:"-"`
	}
	type unknownEmbedded struct {
		ID         string `json:"id" db:"id"`
		taggedBase `quarry:"nonsense"`
	}
	type serverMember struct {
		ID   string       `json:"id" db:"id"`
		Meta taggedMember `json:"meta" db:"meta" quarry:"patch"`
	}
	type memberOps struct {
		ID   string               `json:"id" db:"id"`
		Meta map[string]opsMember `json:"meta" db:"meta" quarry:"patch"`
	}
	type hidden struct {
		ID     string `json:"id" db:"id"`
		Secret string `json:"-" db:"secret" quarry:"filter,sort,patch"`
	}
	type unexported struct {
		ID     string `json:"id" db:"id"`
		secret string `quarry:"filter,sort,patch"`
	}
	type noFilterOps struct {
		ID   string `json:"id" db:"id"`
		Name string `json:"name" db:"name" quarry:"filter" filter_ops:","`
	}
	type noPatchOps struct {
		ID   string `json:"id" db:"id"`
		Name string `json:"name" db:"name" quarry:"patch" patch_ops:","`
	}
	type unknownStorage struct {
		ID   string `json:"id" db:"id"`
		Name string `json:"name" db:"name" quarry:"patch" storage:"enmu"`
	}
	type unknownGeo struct {
		ID string         `json:"id" db:"id"`
		At map[string]any `json:"at" db:"at" quarry:"patch" geo:"geografy"`
	}
	type includedScalar struct {
		ID   string `json:"id" db:"id"`
		Name string `json:"name" db:"name" quarry:"filter,include"`
	}
	type relationOps struct {
		ID   string   `json:"id" db:"id"`
		Tags []string `json:"tags" db:"-" quarry:"patch" patch_ops:"replace" relation:"row_tags,row_id,tag_id"`
	}
	_ = unexported{secret: ""}
	for _, tt := range []struct {
		build func() error
		want  []string
	}{
		{newOf[serverEmbedded], []string{"field taggedBase of ", `has quarry:"server", which quarry does not read on an embedded struct: tag the fields it promotes`}},
		{newOf[excludedEmbedded], []string{"field taggedBase of ", `has quarry:"-"`}},
		{newOf[unknownEmbedded], []string{"field taggedBase of ", `has quarry:"nonsense"`}},
		{newOf[serverMember], []string{"field Meta: field Role of ", `has quarry:"server", which quarry does not read on a document's member: it reads it on a row's field or a hidden field`, "patch.ForbidPaths"}},
		{newOf[memberOps], []string{"field Meta: field Role of ", `has tag key "patch_ops"`, "patch.ForbidPaths"}},
		{newOf[hidden], []string{"field Secret of ", `has quarry:"filter", which quarry does not read on a hidden field`, `quarry:"sort"`, `quarry:"patch"`}},
		{newOf[unexported], []string{"field secret of ", `has quarry:"filter", which quarry does not read on an unexported field`, `quarry:"sort"`, `quarry:"patch"`}},
		{newOf[noFilterOps], []string{"field Name: ", `filter_ops:"," names no operation`}},
		{newOf[noPatchOps], []string{"field Name: ", `patch_ops:"," names no operation`}},
		{newOf[unknownStorage], []string{"field Name: ", `storage "enmu"`}},
		{newOf[unknownGeo], []string{"field At: ", "geo", `"geografy"`}},
		{newOf[includedScalar], []string{"field Name: ", `quarry:"include" reads the keys of a relation`}},
		{newOf[relationOps], []string{"field Tags: ", "patch_ops on a relation is not read"}},
	} {
		err := tt.build()
		for _, want := range tt.want {
			require.ErrorContains(t, err, want)
		}
	}
}

func newOf[T any]() error {
	_, err := quarry.New[T](fixture.OnSQLite, "rows")
	return err
}

func TestResource_DeclaresItsIdentity(t *testing.T) {
	r := fixture.Widgets(t)
	assert.Equal(t, "widgets", r.Table().Name())
	assert.Equal(t, []string{"id"}, r.Table().PrimaryKeyColumns())
	assert.Equal(t, "tenant_id", r.Table().TenantColumnName())
	assert.Equal(t, "deleted_at", r.Table().DeletedColumnName())
	assert.Equal(t, []string{`"widgets"."id"`, `"widgets"."tenant_id"`, `"widgets"."name"`, `"widgets"."rank"`, `"widgets"."deleted_at"`}, quarryplan.Columns(r.Table()))
	for _, item := range []any{fixture.Widget{ID: "w9"}, &fixture.Widget{ID: "w9"}} {
		key, err := r.Table().Key(item)
		require.NoError(t, err)
		assert.Equal(t, quarry.Key{"w9"}, key)
	}
	sys := r.Table().FilterSchema().SystemFields
	assert.Equal(t, core.FieldTypeTimestamp, sys["deleted_at"].DataType, "system fields are typed from T")
	assert.Equal(t, `"widgets"."tenant_id"`, filtersql.FieldExpr(filtersql.Postgres(filtersql.PostgresConfig{}), sys["tenant_id"]))
}

// A plan carries the table it was built for: another resource's keyset and
// includes name columns this one does not have.
func TestResource_RefusesAnotherResourcesPlan(t *testing.T) {
	r := fixture.Widgets(t)
	other, err := quarry.New[fixture.Widget](fixture.OnSQLite, "other_widgets", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)
	plan, err := quarryplan.List(other.Table(), nil, quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)

	_, err = quarryplan.Page(r, nil, plan)
	require.ErrorContains(t, err, `list plan built for "other_widgets"`)
	_, err = quarryplan.PagePointers(r, nil, plan)
	require.Error(t, err)
	_, err = quarryplan.IncludeQueries(r.Table(), plan, []quarry.Key{{"w1"}})
	require.Error(t, err)
	_, err = quarryplan.Page(r, nil, nil)
	require.ErrorContains(t, err, "nil list plan")
}

func TestResource_ParsingSchemas(t *testing.T) {
	tp, err := quarry.New[fixture.TestDevice](fixture.OnPostgres, "test_devices")
	if err != nil {
		t.Fatal(err)
	}
	filterSchema := tp.Table().FilterSchema()
	if filterSchema == nil {
		t.Error("expected filter schema")
	}
	patchSchema := tp.Table().PatchSchema()
	if patchSchema == nil {
		t.Error("expected patch schema")
	}
	sortSchema := tp.Table().SortSchema()
	if sortSchema == nil {
		t.Error("expected sort schema")
	}
}

func TestResource_Conventions(t *testing.T) {
	type Item struct {
		ID   string `bson:"id"   quarry:"filter" filter_ops:"eq" sql:"item_id"`
		Name string `bson:"name" quarry:"filter,patch" filter_ops:"eq" patch_ops:"replace" sql:"item_name"`
	}

	tp, err := quarry.New[Item](fixture.OnPostgres, "item", quarry.PrimaryKey("item_id"), quarry.ParserOptions(core.WithGeneratorOptions(
		core.WithFieldNameTag("bson"),
		core.WithColumnTag("sql"),
	)))
	if err != nil {
		t.Fatal(err)
	}

	filterSchema := tp.Table().FilterSchema()
	if filterSchema.Name != "item" {
		t.Errorf("expected table 'item', got %q", tp.Table().FilterSchema().Name)
	}
	id := tp.Table().FilterSchema().Fields["id"]
	if id.Table != "item" || id.Column != "item_id" || id.Expr != "" {
		t.Errorf("expected item.item_id, got %q.%q (expr %q)", id.Table, id.Column, id.Expr)
	}
	pathSchema := fixture.PathOf(tp.Table().PatchSchema(), "/name")
	if pathSchema.SQLColumn != "item_name" {
		t.Errorf("expected item_name, got %q", fixture.PathOf(tp.Table().PatchSchema(), "/name").SQLColumn)
	}
}

// A server type that embeds its wire type is the same resource as the type
// written flat.

type deviceFlat struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch,search"`
	Rank     int64  `json:"rank"      db:"rank"      quarry:"filter,sort,patch"`
	Hash     string `json:"-"         db:"hash"      quarry:"server"`
}

type DeviceWire struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch,search"`
	Rank     int64  `json:"rank"      db:"rank"      quarry:"filter,sort,patch"`
}

type deviceEmbedded struct {
	DeviceWire
	Hash string `json:"-" db:"hash" quarry:"server"`
}

type DeviceMiddle struct{ DeviceWire }

type deviceTwoDeep struct {
	DeviceMiddle
	Hash string `json:"-" db:"hash" quarry:"server"`
}

type devicePointer struct {
	*DeviceWire
	Hash string `json:"-" db:"hash" quarry:"server"`
}

type deviceWire struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch,search"`
	Rank     int64  `json:"rank"      db:"rank"      quarry:"filter,sort,patch"`
}

type deviceUnexported struct {
	deviceWire
	Hash string `json:"-" db:"hash" quarry:"server"`
}

// resourceView is everything a resource derives from its type.
type resourceView struct {
	Columns    []string
	Filter     map[string]string // name -> SQL expression and operators
	Sort       map[string]string
	Search     []string
	Patch      map[string]string
	Server     map[string]string
	EndCursor  string
	Key        any
	Patched    map[string]any // the patched row's fields, by column
	FilterSQL  string
	FilterArgs []any
}

func viewOf[T any](t *testing.T, row func(id, name string, rank int64, hash string) T) resourceView {
	t.Helper()
	r, err := quarry.New[T](fixture.OnPostgres, "devices", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)
	columns := quarryplan.Columns(r.Table())
	v := resourceView{Columns: columns, Filter: map[string]string{}, Sort: map[string]string{}, Patch: map[string]string{}, Server: map[string]string{}}
	for name, f := range r.Table().FilterSchema().Fields {
		v.Filter[name] = filtersql.FieldExpr(filtersql.Postgres(filtersql.PostgresConfig{}), f) + " " + string(f.DataType)
	}
	for name, f := range r.Table().SortSchema().Fields {
		v.Sort[name] = f.Table + " " + f.Column + " " + f.Expr
	}
	for _, f := range r.Table().SearchSchema().Fields {
		v.Search = append(v.Search, f.Name+" "+f.Table+" "+f.Column+" "+f.Expr)
	}
	for path, p := range r.Table().PatchSchema().Paths() {
		v.Patch[path] = p.SQLColumn
	}
	for path, p := range r.Table().ServerPatchSchema().Paths() {
		v.Server[path] = p.SQLColumn
	}

	req, err := r.Table().ParseList(url.Values{"name": {"pump"}, "sort": {"-rank,name"}, "page_size": {"2"}})
	require.NoError(t, err, "a promoted field is filterable and sortable")
	plan, err := quarryplan.List(r.Table(), req, quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)
	v.FilterSQL, v.FilterArgs = plan.Page.SQL, plan.Page.Args
	rows := []T{row("a", "pump", 3, "x"), row("b", "pump", 2, "y"), row("c", "pump", 1, "z")}
	page, err := quarryplan.Page(r, rows, plan)
	require.NoError(t, err)
	v.EndCursor = string(page.PageInfo.EndCursor)
	v.Key, err = r.Table().Key(rows[0])
	require.NoError(t, err)

	patch, err := r.Table().ParseMergePatch([]byte(`{"name":"valve","rank":9}`))
	require.NoError(t, err)
	patched, err := r.ApplyValidatedPatch(patch, rows[0])
	require.NoError(t, err)
	server, err := r.Table().ParseServerMergePatch([]byte(`{"hash":"rotated"}`))
	require.NoError(t, err)
	patched, err = r.ApplyValidatedPatch(server, patched)
	require.NoError(t, err)
	v.Patched = map[string]any{}
	for _, col := range []string{"id", "name", "rank", "hash"} {
		got, err := filter.CursorValueByTag(patched, "db", col)
		require.NoError(t, err)
		v.Patched[col] = got
	}
	slices.Sort(v.Search)
	return v
}

func TestEmbeddedWireType_IsTheFlatResource(t *testing.T) {
	want := viewOf(t, func(id, name string, rank int64, hash string) deviceFlat {
		row := deviceFlat{ID: id, TenantID: "t1", Name: name, Rank: rank, Hash: hash}
		return row
	})
	assert.NotEmpty(t, want.Filter["name"])
	for name, got := range map[string]resourceView{
		"depth 1": viewOf(t, func(id, name string, rank int64, hash string) deviceEmbedded {
			row := deviceEmbedded{DeviceWire{ID: id, TenantID: "t1", Name: name, Rank: rank}, hash}
			return row
		}),
		"depth 2": viewOf(t, func(id, name string, rank int64, hash string) deviceTwoDeep {
			row := deviceTwoDeep{DeviceMiddle{DeviceWire{ID: id, TenantID: "t1", Name: name, Rank: rank}}, hash}
			return row
		}),
		"pointer embed": viewOf(t, func(id, name string, rank int64, hash string) devicePointer {
			row := devicePointer{&DeviceWire{ID: id, TenantID: "t1", Name: name, Rank: rank}, hash}
			return row
		}),
		"unexported embedded type": viewOf(t, func(id, name string, rank int64, hash string) deviceUnexported {
			row := deviceUnexported{deviceWire{ID: id, TenantID: "t1", Name: name, Rank: rank}, hash}
			return row
		}),
	} {
		t.Run(name, func(t *testing.T) { assert.Equal(t, want, got) })
	}
}

// A patch through a nil embedded pointer allocates it, as encoding/json does
// when decoding; the caller's value is untouched.
func TestEmbeddedWireType_PatchAllocatesANilEmbed(t *testing.T) {
	r, err := quarry.New[devicePointer](fixture.OnPostgres, "devices")
	require.NoError(t, err)
	patch, err := r.Table().ParseMergePatch([]byte(`{"name":"valve"}`))
	require.NoError(t, err)
	original := devicePointer{Hash: "h"}
	got, err := r.ApplyValidatedPatch(patch, original)
	require.NoError(t, err)
	require.NotNil(t, got.DeviceWire)
	assert.Equal(t, "valve", got.Name)
	assert.Nil(t, original.DeviceWire)
	_, err = r.Table().Key(original)
	require.ErrorContains(t, err, "nil pointer", "a key under a nil embed is not there")
	assert.Equal(t, reflect.TypeFor[devicePointer](), reflect.TypeOf(got))
}

type enumSettings struct {
	Mode  string   `json:"mode"  quarry:"filter" enum:"a,b"`
	Kinds []string `json:"kinds" quarry:"filter" enum:"x,y"`
}

type enumAccount struct {
	ID       string       `json:"id"       db:"id"       quarry:"filter,sort"`
	Terms    string       `json:"terms"    db:"terms"    quarry:"filter" enum:"'net 30, eom',' padded',due"`
	Settings enumSettings `json:"settings" db:"settings" quarry:"filter"`
}

// A value holding a comma or edge spaces is declared in quotes and
// round-trips through the tag, request validation and the schema document;
// a struct member's enum holds on its path as a column's does.
func TestEnum_ValuesRoundTrip(t *testing.T) {
	accounts := quarry.MustNew[enumAccount](fixture.OnSQLite, "enum_accounts")
	for _, ok := range []string{`{"terms":"net 30, eom"}`, `{"terms":" padded"}`, `{"terms":"due"}`, `{"settings.mode":"a"}`, `{"settings.kinds":{"$contains":["y"]}}`} {
		_, err := accounts.Table().ParseFilter(ok)
		require.NoError(t, err, ok)
	}
	for _, bad := range []string{`{"terms":"net 30"}`, `{"terms":"padded"}`, `{"settings.mode":"zzz"}`, `{"settings.kinds":{"$contains":["z"]}}`} {
		_, err := accounts.Table().ParseFilter(bad)
		pe, ok := errors.AsType[*quarryerr.Error](err)
		require.True(t, ok, "%s: %v", bad, err)
		assert.Equal(t, quarryerr.CodeInvalidEnumValue.String(), pe.Code, bad)
	}

	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, accounts))
	doc := reg.SchemaFor("enum_accounts")
	require.NotNil(t, doc)
	assert.Equal(t, []string{"net 30, eom", " padded", "due"}, doc.Filter.Fields["terms"].EnumValues)
	assert.Equal(t, []string{"a", "b"}, doc.Filter.Fields["settings.mode"].EnumValues)
}

// An enum is text: on a field whose values are not strings it would never
// be checked, so generation fails, naming the field.
func TestEnum_OnlyStringsAndArraysOfStrings(t *testing.T) {
	type intEnum struct {
		ID   string `json:"id"   db:"id"   quarry:"filter"`
		Rank int    `json:"rank" db:"rank" quarry:"filter" enum:"1,2"`
	}
	type unfilteredIntEnum struct {
		ID   string `json:"id"   db:"id"   quarry:"filter"`
		Rank int    `json:"rank" db:"rank" enum:"1,2"`
	}
	type intMember struct {
		Level int `json:"level" quarry:"filter" enum:"1,2"`
	}
	type memberEnum struct {
		ID       string    `json:"id"       db:"id"       quarry:"filter"`
		Settings intMember `json:"settings" db:"settings" quarry:"filter"`
	}
	type badQuote struct {
		ID   string `json:"id"   db:"id"   quarry:"filter"`
		Mode string `json:"mode" db:"mode" quarry:"filter" enum:"'a"`
	}
	for name, tc := range map[string]struct {
		build func() error
		want  string
	}{
		"an int field":         {func() error { _, err := quarry.New[intEnum](fixture.OnSQLite, "t"); return err }, "field Rank: enum on a int field"},
		"an unfiltered int":    {func() error { _, err := quarry.New[unfilteredIntEnum](fixture.OnSQLite, "t"); return err }, "field Rank: enum on a int field"},
		"an int member":        {func() error { _, err := quarry.New[memberEnum](fixture.OnSQLite, "t"); return err }, "field Settings: path level: enum on a int field"},
		"an unterminated tick": {func() error { _, err := quarry.New[badQuote](fixture.OnSQLite, "t"); return err }, `field Mode: enum:"'a": value 1: unterminated quote`},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorContains(t, tc.build(), tc.want)
		})
	}
}

type ownedDoc struct {
	Kind string `json:"kind"`
}

type ownedRow struct {
	ID   string   `json:"id"   db:"id"`
	Name string   `json:"name" db:"name" quarry:"filter,patch" enum:"a,b"`
	Code string   `json:"code" db:"code" quarry:"patch" maxlen:"2"`
	Doc  ownedDoc `json:"doc"  db:"doc"`
}

// describedWalk is what a walk tells its readers, read through the
// accessors.
type describedWalk struct {
	Names  []string
	Routes [][]int
	Enums  [][]string
	MaxLen []int
}

func describeWalk(walk *core.StructFields) describedWalk {
	var d describedWalk
	for f := range walk.Fields() {
		bounds := f.Bounds()
		maxLen := -1
		if bounds.MaxLen != nil {
			maxLen = *bounds.MaxLen
		}
		d.Names = append(d.Names, f.External())
		d.Routes = append(d.Routes, f.Route())
		d.Enums = append(d.Enums, f.Enum())
		d.MaxLen = append(d.MaxLen, maxLen)
	}
	return d
}

// scribble changes everything a walk hands its caller.
func scribble(walk *core.StructFields) {
	fields := slices.Collect(walk.Fields())
	for _, f := range fields {
		route := f.Route()
		route[0] = 99
		enum := f.Enum()
		for i := range enum {
			enum[i] = "z"
		}
		bounds := f.Bounds()
		if bounds.MaxLen != nil {
			*bounds.MaxLen = 99
		}
	}
	slices.Reverse(fields)
	clear(fields)
}

// The walks are shared by every generator, resource and stored document of
// a type; what one caller does with what a walk returns reaches none of them.
func TestFieldMetadata_CallerChangesReachNoOtherReader(t *testing.T) {
	rowType := reflect.TypeFor[ownedRow]()
	walk, err := core.StructFieldsOf(rowType, core.JSONTagKey, core.DefaultColumnTagKey)
	require.NoError(t, err)
	want := describeWalk(walk)
	require.Equal(t, describedWalk{
		Names:  []string{"id", "name", "code", "doc"},
		Routes: [][]int{{0}, {1}, {2}, {3}},
		Enums:  [][]string{nil, {"a", "b"}, nil, nil},
		MaxLen: []int{-1, -1, 2, -1},
	}, want)

	scribble(walk)
	generated, err := core.NewSchemaGenerator().StructFields(rowType)
	require.NoError(t, err)
	scribble(generated)
	docWalk, err := core.JSONFieldsOf(reflect.TypeFor[ownedDoc]())
	require.NoError(t, err)
	scribble(docWalk)

	t.Run("another generator", func(t *testing.T) {
		other, err := core.NewSchemaGenerator(core.WithSortMaxFields(1)).StructFields(rowType)
		require.NoError(t, err)
		assert.Equal(t, want, describeWalk(other))
		doc, err := core.JSONFieldsOf(reflect.TypeFor[*ownedDoc]())
		require.NoError(t, err)
		kind, ok := doc.External("kind")
		require.True(t, ok)
		assert.Equal(t, []int{0}, kind.Route())
	})

	r := quarry.MustNew[ownedRow](fixture.OnPostgres, "owned", quarry.ColumnType("doc", core.SQLJSONB))
	t.Run("a later resource", func(t *testing.T) {
		_, err := r.Table().ParseFilter(`{"name":"a"}`)
		require.NoError(t, err)
		_, err = r.Table().ParseFilter(`{"name":"z"}`)
		require.Error(t, err, "the enum still refuses z")
		assert.Equal(t, []string{"a", "b"}, r.Table().FilterSchema().Fields["name"].EnumValues)

		_, err = r.Table().ParsePatch([]byte(`[{"op":"replace","path":"/code","value":"abc"}]`))
		require.Error(t, err, "maxlen 2 still refuses three characters")
		got, err := r.ApplyPatch([]byte(`[{"op":"replace","path":"/name","value":"b"},{"op":"replace","path":"/code","value":"xy"}]`), ownedRow{ID: "1", Name: "a"})
		require.NoError(t, err)
		assert.Equal(t, ownedRow{ID: "1", Name: "b", Code: "xy"}, got)
	})

	t.Run("stored-document validation", func(t *testing.T) {
		scanner, err := quarryplan.NewRowScanner(r)
		require.NoError(t, err)
		_, err = scanner.Scan(fixture.ScanStrings(`{"Kind":"x"}`))
		require.ErrorContains(t, err, `JSON member "/Kind" is noncanonical`)
		row, err := scanner.Scan(fixture.ScanStrings(`{"kind":"x"}`))
		require.NoError(t, err)
		assert.Equal(t, ownedRow{ID: "v", Name: "v", Code: "v", Doc: ownedDoc{Kind: "x"}}, row)
	})
}

// scanOnly scans a NULL but has no Value: whatever a write stores for it,
// it is not the NULL a live row needs.
type scanOnly struct{ at time.Time }

func (s *scanOnly) Scan(src any) error {
	s.at, _ = src.(time.Time)
	return nil
}

// markedNull's zero value writes the zero time, and only a NULL scan marks
// it NULL: a row written from its zero value is deleted.
type markedNull struct {
	at   time.Time
	null bool
}

func (m *markedNull) Scan(src any) error {
	m.null = src == nil
	m.at, _ = src.(time.Time)
	return nil
}

func (m markedNull) Value() (driver.Value, error) {
	if m.null {
		return nil, nil
	}
	return m.at, nil
}

// Each declaration below compiles statements no row can be served by, or
// that move a row out of its tenant; New refuses it, naming the
// column or field.
func TestNew_RefusesIdentityDeclarations(t *testing.T) {
	type patchedKey struct {
		ID   string `json:"id"   db:"id"   quarry:"filter,patch"`
		Name string `json:"name" db:"name" quarry:"patch"`
	}
	type patchedTenant struct {
		ID       string `json:"id"        db:"id"`
		TenantID string `json:"tenant_id" db:"tenant_id" quarry:"filter,patch"`
	}
	type serverKey struct {
		ID   string `json:"id"   db:"id"   quarry:"server"`
		Name string `json:"name" db:"name" quarry:"patch"`
	}
	type softDeleted struct {
		ID        string          `json:"id"         db:"id"`
		TenantID  string          `json:"tenant_id"  db:"tenant_id"`
		Deleted   bool            `json:"deleted"    db:"deleted"`
		N         int             `json:"n"          db:"n"`
		DeletedAt *time.Time      `json:"deleted_at" db:"deleted_at"`
		Ref       googleuuid.UUID `json:"ref"        db:"ref"`
		Amount    decimal.Decimal `json:"amount"     db:"amount"`
		Scanned   scanOnly        `json:"scanned"    db:"scanned"`
		Marked    markedNull      `json:"marked"     db:"marked"`
		Note      *string         `json:"note"       db:"note"`
	}
	type createdKey struct {
		ID   string `json:"id"   db:"id"   quarry:"create"`
		Name string `json:"name" db:"name" quarry:"patch"`
	}
	type patchedDeleted struct {
		ID        string     `json:"id"         db:"id"`
		DeletedAt *time.Time `json:"deleted_at" db:"deleted_at" quarry:"patch"`
	}
	for _, tc := range []struct {
		name  string
		build func() error
		want  string
	}{
		{"a patched key", func() error { _, err := quarry.New[patchedKey](fixture.OnPostgres, "docs"); return err },
			`quarry: docs: key column "id" is tagged patch: its key source writes it`},
		{"a patched tenant column", func() error {
			_, err := quarry.New[patchedTenant](fixture.OnPostgres, "docs", quarry.TenantColumn("tenant_id"))
			return err
		}, `quarry: docs: tenant column "tenant_id" is tagged patch: Scope.Tenant writes it`},
		{"a server-patched key", func() error { _, err := quarry.New[serverKey](fixture.OnPostgres, "docs"); return err },
			`quarry: docs: key column "id" is tagged server: its key source writes it`},
		{"a key a create writes", func() error { _, err := quarry.New[createdKey](fixture.OnPostgres, "docs"); return err },
			`quarry: docs: key column "id" is tagged create: its key source writes it`},
		{"a patched deleted column", func() error {
			_, err := quarry.New[patchedDeleted](fixture.OnPostgres, "docs", quarry.DeletedColumn("deleted_at"))
			return err
		}, `quarry: docs: deleted column "deleted_at" is tagged patch: quarry writes it`},
		{"the key as the deleted column", func() error {
			_, err := quarry.New[softDeleted](fixture.OnPostgres, "odds", quarry.DeletedColumn("id"))
			return err
		}, `quarry: odds: deleted column "id" is a key column`},
		{"the tenant column as the deleted column", func() error {
			_, err := quarry.New[softDeleted](fixture.OnPostgres, "odds", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("tenant_id"))
			return err
		}, `quarry: odds: deleted column "tenant_id" is the tenant column`},
		{"a bool deleted column", func() error {
			_, err := quarry.New[softDeleted](fixture.OnPostgres, "odds", quarry.DeletedColumn("deleted"))
			return err
		}, `quarry: odds: deleted column "deleted" is bool, which cannot hold NULL`},
		{"an int deleted column", func() error {
			_, err := quarry.New[softDeleted](fixture.OnPostgres, "odds", quarry.DeletedColumn("n"))
			return err
		}, `quarry: odds: deleted column "n" is int, which cannot hold NULL`},
		// Each is an sql.Scanner that never holds NULL: the UUID scans NULL
		// as the nil UUID it writes back, and the decimal refuses it.
		{"a UUID deleted column", func() error {
			_, err := quarry.New[softDeleted](fixture.OnPostgres, "odds", quarry.DeletedColumn("ref"))
			return err
		}, `quarry: odds: deleted column "ref" is uuid.UUID, which cannot hold NULL`},
		{"a decimal deleted column", func() error {
			_, err := quarry.New[softDeleted](fixture.OnPostgres, "odds", quarry.DeletedColumn("amount"))
			return err
		}, `quarry: odds: deleted column "amount" is decimal.Decimal, which cannot hold NULL`},
		{"a Scanner that writes nothing", func() error {
			_, err := quarry.New[softDeleted](fixture.OnPostgres, "odds", quarry.DeletedColumn("scanned"))
			return err
		}, `quarry: odds: deleted column "scanned" is resource_test.scanOnly, which cannot hold NULL`},
		{"a Scanner whose zero value writes a value", func() error {
			_, err := quarry.New[softDeleted](fixture.OnPostgres, "odds", quarry.DeletedColumn("marked"))
			return err
		}, `quarry: odds: deleted column "marked" is resource_test.markedNull, which cannot hold NULL`},
		{"a nullable deleted column that is no timestamp", func() error {
			_, err := quarry.New[softDeleted](fixture.OnPostgres, "odds", quarry.DeletedColumn("note"))
			return err
		}, `quarry: odds: deleted column "note" is *string, not a timestamp: a delete stamps it`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.ErrorContains(t, tc.build(), tc.want)
		})
	}
}

func TestNew_AcceptsWhatARowCanBeServedBy(t *testing.T) {
	type nullable struct {
		ID        string              `json:"id"         db:"id"`
		TenantID  string              `json:"tenant_id"  db:"tenant_id" quarry:"filter"`
		At        *time.Time          `json:"at"         db:"at"`
		NullTime  sql.NullTime        `json:"null_time"  db:"null_time"`
		Generic   sql.Null[time.Time] `json:"generic"    db:"generic"`
		Slug      string              `json:"slug"       db:"slug" quarry:"filter,server"`
		DeletedAt *time.Time          `json:"deleted_at" db:"deleted_at"`
	}
	for _, deleted := range []string{"at", "null_time", "generic"} {
		_, err := quarry.New[nullable](fixture.OnPostgres, "rows", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn(deleted))
		require.NoError(t, err, deleted)
	}

	type tenantKeyed struct {
		TenantID string `json:"tenant_id" db:"tenant_id" quarry:"filter"`
		Name     string `json:"name"      db:"name"      quarry:"patch"`
	}
	_, err := quarry.New[tenantKeyed](fixture.OnPostgres, "tenants", quarry.PrimaryKey("tenant_id"), quarry.TenantColumn("tenant_id"))
	require.NoError(t, err, "a resource whose tenant column is its key")

	// A pointer or a nullable wrapper is the type it holds, for a key or a
	// tenant column too.
	type pointerKeys struct {
		ID       *int64  `json:"id"        db:"id"`
		TenantID *string `json:"tenant_id" db:"tenant_id" quarry:"filter"`
	}
	_, err = quarry.New[pointerKeys](fixture.OnPostgres, "pointed", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err, "a pointer key and tenant column")
	type wrappedKeys struct {
		ID       sql.NullInt64  `json:"id"        db:"id"`
		TenantID sql.NullString `json:"tenant_id" db:"tenant_id" quarry:"filter"`
	}
	_, err = quarry.New[wrappedKeys](fixture.OnPostgres, "wrapped", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err, "a wrapper key and tenant column")

	r, err := quarry.New[nullable](fixture.OnPostgres, "rows", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"))
	require.NoError(t, err)
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, r))
	doc := reg.SchemaFor("rows")
	require.NotNil(t, doc.Patch)
	assert.NotContains(t, doc.Patch.Paths, "/slug", "a server field is never a request patch path")
	_, err = r.Table().ParseServerMergePatch([]byte(`{"slug":"rotated"}`))
	assert.NoError(t, err, "the server writes a server field")
}

// A soft-delete column of a nullable wrapper holds the wrapper's value: its
// system field is a timestamp, and Evaluate admits a row under the floor
// while its sql.NullTime is NULL, as SQL's IS NULL does.
func TestDeletedColumn_AWrapperRowIsLiveWhileNull(t *testing.T) {
	type note struct {
		ID        string       `json:"id"         db:"id"`
		DeletedAt sql.NullTime `json:"deleted_at" db:"deleted_at"`
	}
	r, err := quarry.New[note](fixture.OnPostgres, "notes", quarry.DeletedColumn("deleted_at"))
	require.NoError(t, err)
	schema := r.Table().FilterSchema()
	assert.Equal(t, core.FieldTypeTimestamp, schema.SystemFields["deleted_at"].DataType)
	floor, err := filter.ApplyPolicyConstraints(schema, nil, filter.ComposeConstraints(filter.RepositoryScope{DeleteColumn: r.Table().DeletedColumnName()}, nil, nil))
	require.NoError(t, err)
	for _, tt := range []struct {
		name      string
		deletedAt sql.NullTime
		want      filtermem.Truth
	}{
		{"live", sql.NullTime{}, filtermem.True},
		{"deleted", sql.NullTime{Time: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Valid: true}, filtermem.False},
	} {
		t.Run(tt.name, func(t *testing.T) {
			truth, err := filtermem.Evaluate(floor.Root, filtermem.ColumnRow(func(column filter.ColumnRef) (any, bool) {
				ok := column == filter.ColumnRef{Table: "notes", Column: "deleted_at"}
				return tt.deletedAt, ok
			}))
			require.NoError(t, err)
			assert.Equal(t, tt.want, truth)
		})
	}
}

// Both update builders hold a write to the key or the tenant column to one
// rule: a patch never names one (New refuses the path), and a stamp or a
// counter that does is refused by both alike.
func TestUpdateBuilders_RefuseIdentityWritesAlike(t *testing.T) {
	type versioned struct {
		ID       int64  `json:"id"        db:"id"        quarry:"filter"`
		TenantID string `json:"tenant_id" db:"tenant_id"`
		Name     string `json:"name"      db:"name"      quarry:"patch"`
		Version  int64  `json:"version"   db:"version"   quarry:"server"`
	}
	r, err := quarry.New[versioned](fixture.OnPostgres, "versioned", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)
	scope := quarry.Scope{Tenant: "t1"}
	for _, tc := range []struct {
		name   string
		body   string
		server bool
		opts   []quarry.UpdateOption
		refuse string
	}{
		{"a column", `{"name":"n"}`, false, nil, ""},
		{"a counter", `{"name":"n"}`, false, []quarry.UpdateOption{quarry.Increment("version")}, ""},
		{"a server column", `{"version":7}`, true, nil, ""},
		{"a counter on the key", `{"name":"n"}`, false, []quarry.UpdateOption{quarry.Increment("id")}, "cannot change identity column id"},
		{"a stamp on the tenant column", `{"name":"n"}`, false, []quarry.UpdateOption{quarry.StampSQL("tenant_id", "'t2'")}, "cannot change identity column tenant_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := r.Table().ParseMergePatch([]byte(tc.body))
			if tc.server {
				parsed, err = r.Table().ParseServerMergePatch([]byte(tc.body))
			}
			require.NoError(t, err)
			_, single := quarryplan.Update(r.Table(), parsed, quarry.ByID(int64(1)), scope, tc.opts...)
			_, batch := quarryplan.UpdateBatch(r.Table(), []quarry.RowUpdate{{Key: quarry.Key{int64(1)}, Patch: parsed}}, scope, tc.opts...)
			if tc.refuse == "" {
				assert.NoError(t, single)
				assert.NoError(t, batch)
				return
			}
			require.ErrorContains(t, single, "versioned: update "+tc.refuse)
			assert.ErrorContains(t, batch, "versioned: update batch "+tc.refuse)
		})
	}
}

// Two resources over one table: the wide one serves secret, the narrow one
// withholds its column (ReadColumns).
type wideUser struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch"`
	Secret   string `json:"secret"    db:"secret"    quarry:"filter,sort,patch"`
}

type narrowUser struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter,sort,patch"`
	Secret   string `json:"-"         db:"secret"`
}

func ownershipResources(t *testing.T, opts ...quarry.Option) (*quarry.Resource[wideUser], *quarry.Resource[narrowUser]) {
	t.Helper()
	wide, err := quarry.New[wideUser](fixture.OnPostgres, "users", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)
	narrow, err := quarry.New[narrowUser](fixture.OnPostgres, "users", append([]quarry.Option{
		quarry.TenantColumn("tenant_id"), quarry.ReadColumns("id", "tenant_id", "name"),
	}, opts...)...)
	require.NoError(t, err)
	return wide, narrow
}

func secretQuery() url.Values {
	query := url.Values{filter.ParamFilter: {`{"secret":"x"}`}, filter.ParamSort: {"secret"}}
	return query
}

// A resource compiles only the list requests it parsed: another resource's
// over the same table would reach a column it withholds.
func TestPlanList_RefusesARequestItDidNotParse(t *testing.T) {
	wide, narrow := ownershipResources(t)
	scope := quarry.Scope{Tenant: "t1"}

	_, err := narrow.Table().ParseList(secretQuery())
	require.ErrorContains(t, err, "E2071", "the narrow resource has no secret field")

	wideReq, err := wide.Table().ParseList(secretQuery())
	require.NoError(t, err)
	_, err = quarryplan.List(narrow.Table(), wideReq, scope)
	require.ErrorIs(t, err, quarry.ErrForeign)
	require.ErrorContains(t, err, "quarry: users: list request")

	_, err = quarryplan.List(narrow.Table(), &quarry.ListRequest{}, scope)
	require.ErrorIs(t, err, quarry.ErrForeign, "a hand-built request")

	own, err := narrow.Table().ParseList(url.Values{filter.ParamFilter: {`{"name":"a"}`}})
	require.NoError(t, err)
	plan, err := quarryplan.List(narrow.Table(), own, scope)
	require.NoError(t, err)
	assert.NotContains(t, plan.Page.SQL, "secret")
	_, err = quarryplan.List(narrow.Table(), nil, scope)
	require.NoError(t, err, "a nil request is a first page")
}

// A WithPaths view and its base each compile only their own list requests
// and filters; they share patch schemas, so each accepts the other's patches.
func TestWithPaths_ViewAndBaseKeepTheirOwnRequests(t *testing.T) {
	_, base := ownershipResources(t)
	view, err := base.WithPaths()
	require.NoError(t, err)
	scope := quarry.Scope{Tenant: "t1"}
	q := url.Values{filter.ParamFilter: {`{"name":"a"}`}}

	baseReq, err := base.Table().ParseList(q)
	require.NoError(t, err)
	viewReq, err := view.Table().ParseList(q)
	require.NoError(t, err)
	_, err = quarryplan.List(view.Table(), viewReq, scope)
	require.NoError(t, err)
	_, err = quarryplan.List(view.Table(), baseReq, scope)
	require.ErrorIs(t, err, quarry.ErrForeign)
	_, err = quarryplan.List(base.Table(), viewReq, scope)
	require.ErrorIs(t, err, quarry.ErrForeign)

	baseFilter, err := base.Table().ParseFilterMap(map[string]any{"name": "a"})
	require.NoError(t, err)
	p, err := base.Table().ParseMergePatch([]byte(`{"name":"b"}`))
	require.NoError(t, err)
	_, err = quarryplan.Update(view.Table(), p, quarry.ByFilter(baseFilter), scope)
	require.ErrorIs(t, err, quarry.ErrForeign)
	_, err = quarryplan.Update(view.Table(), p, quarry.ByID("u1"), scope)
	require.NoError(t, err, "the view shares its base's patch schema")
}

// tenantedDoc is a tenant's document, whose attributes a view declares paths
// into.
type tenantedDoc struct {
	ID       string          `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string          `json:"tenant_id" db:"tenant_id"`
	Attrs    json.RawMessage `json:"attrs"     db:"attrs"     quarry:"filter"`
}

// A resource and its views, a view's own and one in a transaction included,
// are views of each other. Another resource is not, whatever it shares: the
// table and the provider under other options, or the definition itself.
func TestIsViewOf_TellsAResourcesViewsFromAnyOther(t *testing.T) {
	definition, err := quarry.Define[tenantedDoc]("docs", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)
	base, err := definition.Bind(fixture.OnSQLite)
	require.NoError(t, err)
	view, err := base.WithPaths(filter.PathDecl{Path: "attrs.tier", Type: core.FieldTypeString})
	require.NoError(t, err)
	sibling, err := base.WithPaths()
	require.NoError(t, err)
	nested, err := view.WithPaths(filter.PathDecl{Path: "attrs.rank", Type: core.FieldTypeInt})
	require.NoError(t, err)
	inTx, err := view.In(providertest.Tx(filtersql.SQLite()))
	require.NoError(t, err)

	boundAgain, err := definition.Bind(fixture.OnSQLite)
	require.NoError(t, err)
	onPostgres, err := definition.Bind(fixture.OnPostgres)
	require.NoError(t, err)
	global, err := quarry.New[tenantedDoc](fixture.OnSQLite, "docs", quarry.Global())
	require.NoError(t, err)
	globalView, err := global.WithPaths()
	require.NoError(t, err)
	otherTable, err := quarry.New[tenantedDoc](fixture.OnSQLite, "archived_docs", quarry.TenantColumn("tenant_id"))
	require.NoError(t, err)

	views := map[string]*quarry.Resource[tenantedDoc]{
		"the resource":            base,
		"a view":                  view,
		"another view":            sibling,
		"a view of a view":        nested,
		"a view in a transaction": inTx,
	}
	others := map[string]*quarry.Resource[tenantedDoc]{
		"another declaration over its table": global,
		"a view of another declaration":      globalView,
		"its definition bound again":         boundAgain,
		"its definition on another provider": onPostgres,
		"another table":                      otherTable,
		"nil":                                nil,
	}
	for name, r := range views {
		t.Run(name, func(t *testing.T) {
			for of, v := range views {
				assert.True(t, r.IsViewOf(v), "of %s", of)
			}
			for of, other := range others {
				assert.False(t, r.IsViewOf(other), "of %s", of)
				assert.False(t, other.IsViewOf(r), "%s, of it", of)
			}
		})
	}
	var none *quarry.Resource[tenantedDoc]
	assert.False(t, none.IsViewOf(nil))
}

// Updates and patch application take only the filters and patches the
// resource parsed.
func TestPlanUpdate_RefusesAFilterOrPatchItDidNotParse(t *testing.T) {
	wide, narrow := ownershipResources(t)
	scope := quarry.Scope{Tenant: "t1"}

	ownPatch, err := narrow.Table().ParseMergePatch([]byte(`{"name":"b"}`))
	require.NoError(t, err)
	widePatch, err := wide.Table().ParseMergePatch([]byte(`{"secret":"s"}`))
	require.NoError(t, err)
	wideFilter, err := wide.Table().ParseFilterMap(map[string]any{"secret": "x"})
	require.NoError(t, err)
	ast, err := filter.NewFilterParser(narrow.Table().FilterSchema(), nil).ParseMap(map[string]any{"name": "a"})
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		patch  *patch.ParsedPatch
		target quarry.Target
	}{
		"another resource's filter": {ownPatch, quarry.ByFilter(wideFilter)},
		"an unmarked filter":        {ownPatch, quarry.ByFilter(filter.NewParsedFilter(ast))},
		"another resource's patch":  {widePatch, quarry.ByID("u1")},
		"a nil patch":               {nil, quarry.ByID("u1")},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := quarryplan.Update(narrow.Table(), tc.patch, tc.target, scope)
			require.ErrorIs(t, err, quarry.ErrForeign)
		})
	}

	_, err = narrow.ApplyValidatedPatch(widePatch, narrowUser{})
	require.ErrorIs(t, err, quarry.ErrForeign)
	_, err = quarryplan.UpdateBatch(narrow.Table(), []quarry.RowUpdate{{Key: quarry.Key{"u1"}, Patch: ownPatch}, {Key: quarry.Key{"u2"}, Patch: widePatch}}, scope)
	require.ErrorIs(t, err, quarry.ErrForeign)
	require.ErrorContains(t, err, "update batch row 1 patch")

	serverPatch, err := narrow.Table().ServerMergePatchMap(map[string]any{"name": "c"})
	require.NoError(t, err)
	ownFilter, err := narrow.Table().ParseFilterMap(map[string]any{"name": "a"})
	require.NoError(t, err)
	_, err = quarryplan.Update(narrow.Table(), serverPatch, quarry.ByFilter(ownFilter), scope)
	require.NoError(t, err, "the server patch schema is the resource's too")
}

// WithFilter swaps in a filter the request's resource parsed, and nothing
// else.
func TestListRequest_WithFilterKeepsTheRequestSealed(t *testing.T) {
	wide, narrow := ownershipResources(t)
	req, err := narrow.Table().ParseList(url.Values{filter.ParamPageSize: {"7"}})
	require.NoError(t, err)

	wideFilter, err := wide.Table().ParseFilterMap(map[string]any{"name": "a"})
	require.NoError(t, err)
	_, err = req.WithFilter(wideFilter)
	require.ErrorIs(t, err, quarry.ErrForeign)

	own, err := narrow.Table().ParseFilterMap(map[string]any{"name": "a"})
	require.NoError(t, err)
	filtered, err := req.WithFilter(own)
	require.NoError(t, err)
	assert.Same(t, own, filtered.Filter())
	assert.Equal(t, 7, filtered.PageSize())
	assert.Nil(t, req.Filter(), "the original request is unchanged")
	_, err = quarryplan.List(narrow.Table(), filtered, quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)
}

// WithFields swaps in a mask of the fields the request's resource answers with,
// and nothing else of the request.
func TestListRequest_WithFieldsReplacesTheMask(t *testing.T) {
	_, narrow := ownershipResources(t)
	req, err := narrow.Table().ParseList(url.Values{filter.ParamPageSize: {"7"}, filter.ParamFields: {"id"}})
	require.NoError(t, err)

	masked, err := req.WithFields("name", "name")
	require.NoError(t, err)
	assert.Equal(t, []string{"name"}, masked.Fields())
	assert.Equal(t, []string{"name"}, masked.FieldMembers())
	assert.Equal(t, 7, masked.PageSize())
	assert.Equal(t, []string{"id"}, req.Fields(), "the original request is unchanged")
	assert.Equal(t, []string{"id"}, req.FieldMembers(), "the original request is unchanged")
	_, err = quarryplan.List(narrow.Table(), masked, quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)

	whole, err := masked.WithFields()
	require.NoError(t, err)
	assert.Empty(t, whole.Fields())
	every, err := masked.WithFields(filter.EveryField)
	require.NoError(t, err)
	assert.True(t, every.EveryField())
	assert.Empty(t, every.Fields())

	_, err = req.WithFields("absent")
	refused, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v", err)
	assert.EqualValues(t, quarryerr.CodeUnknownField, refused.Code)
	rowless, err := narrow.Table().ParseList(url.Values{filter.ParamPageSize: {"0"}, filter.ParamIncludeTotal: {"exact"}})
	require.NoError(t, err)
	_, err = rowless.WithFields("name")
	refused, ok = errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v", err)
	assert.EqualValues(t, quarryerr.CodeInvalidListParam, refused.Code)
	_, err = rowless.WithFields()
	require.NoError(t, err)
}

// What the accessors and the registry hand out are copies: changing them
// changes nothing the resource parses or the registry describes.
func TestSchemaAccessors_HandOutCopies(t *testing.T) {
	_, narrow := ownershipResources(t)
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, narrow))
	secret := func() *filter.FieldSchema {
		field := &filter.FieldSchema{ExternalName: "secret", Table: "users", Column: "secret", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpEq}}
		return field
	}

	narrow.Table().FilterSchema().Fields["secret"] = secret()
	registered, ok := reg.FilterSchema("users")
	require.True(t, ok)
	registered.Fields["secret"] = secret()
	narrow.Table().SortSchema().Fields["secret"] = &filter.SortFieldSchema{Table: "users", Column: "secret", DataType: core.FieldTypeString}
	require.NoError(t, narrow.Table().PatchSchema().AddPath("/secret", &patch.PathSchema{AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeString, SQLColumn: "secret"}))
	fixture.PathOf(narrow.Table().ServerPatchSchema(), "/name").AllowedOps = nil

	_, err := narrow.Table().ParseList(secretQuery())
	require.ErrorContains(t, err, "E2071")
	_, err = narrow.Table().ParseList(url.Values{filter.ParamSort: {"secret"}})
	require.Error(t, err)
	_, err = narrow.Table().ParseMergePatch([]byte(`{"secret":"s"}`))
	require.Error(t, err)
	_, err = narrow.Table().ServerMergePatchMap(map[string]any{"name": "c"})
	require.NoError(t, err)
	assert.NotContains(t, reg.SchemaFor("users").Filter.Fields, "secret")
}

func TestCustomizeSchemas_RefusesANilFunction(t *testing.T) {
	_, err := quarry.Define[narrowUser]("users", quarry.CustomizeSchemas(nil))
	require.ErrorContains(t, err, "nil schema customization")
}

// Customization runs before the read-set checks, and a schema the function
// keeps changes nothing once the resource is built.
func TestCustomizeSchemas_IsHeldToTheReadSet(t *testing.T) {
	_, err := quarry.New[narrowUser](fixture.OnPostgres, "users", quarry.ReadColumns("id", "tenant_id", "name"), quarry.CustomizeSchemas(func(s quarry.Schemas) error {
		s.Filter.Fields["secret"] = &filter.FieldSchema{ExternalName: "secret", Table: "users", Column: "secret", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpEq}}
		return nil
	}))
	require.ErrorContains(t, err, `"secret"`, "a customized field over a withheld column is refused")

	_, err = quarry.New[narrowUser](fixture.OnPostgres, "users", quarry.CustomizeSchemas(func(quarry.Schemas) error { return assert.AnError }))
	require.ErrorIs(t, err, assert.AnError)

	var kept quarry.Schemas
	_, narrow := ownershipResources(t, quarry.CustomizeSchemas(func(s quarry.Schemas) error {
		kept = s
		return nil
	}))
	kept.Filter.Fields["secret"] = &filter.FieldSchema{ExternalName: "secret", Table: "users", Column: "secret", DataType: core.FieldTypeString, AllowedOperators: []filter.FilterOperator{filter.OpEq}}
	_, err = narrow.Table().ParseList(secretQuery())
	require.ErrorContains(t, err, "E2071")
}

type customItem struct {
	ID     string          `json:"id"     db:"id"     quarry:"filter,sort"`
	Custom json.RawMessage `json:"custom" db:"custom" quarry:"filter"`
}

// A path sort key's cursor reads its document's row column, which a column
// mapper's computed SQL does not name; the document field's Column does.
func TestResource_WithPathsSortsAMappedDocument(t *testing.T) {
	r, err := quarry.New[customItem](fixture.OnSQLite, "custom_items", fixture.MappedColumns())
	require.NoError(t, err)
	view, err := r.WithPaths(filter.PathDecl{Path: "custom.tier", Type: core.FieldTypeString, Sort: true})
	require.NoError(t, err)
	req, err := view.Table().ParseList(url.Values{filter.ParamSort: {"custom.tier"}})
	require.NoError(t, err)
	plan, err := quarryplan.List(view.Table(), req, quarry.Scope{})
	require.NoError(t, err)
	require.NotEmpty(t, plan.Keyset.Keys)
	assert.Equal(t, "custom.tier", plan.Keyset.Keys[0].Name)
	assert.Equal(t, "custom", plan.Keyset.Keys[0].Column)
}

// A view of a resource a model bound filters and writes the model's
// relations as the resource does, a writable relation's membership
// included.
func TestResource_WithPathsViewKeepsTheModelsRelations(t *testing.T) {
	type tag struct {
		ID string `json:"id" db:"id" quarry:"filter"`
	}
	tags := quarry.MustDefine[tag]("tags")
	itemsDef := quarry.MustDefine[customItem]("custom_items")
	model := quarry.MustModel(quarry.Related(itemsDef, "tags", quarry.ManyToMany(tags, quarry.Through("item_tags", "item_id", "tag_id"), quarry.Indexed(), quarry.Writable())))
	bound := quarrytest.BindModel(t, model, fixture.OnSQLite)
	items := quarry.Of(bound, itemsDef)
	view, err := items.WithPaths(filter.PathDecl{Path: "custom.tier", Type: core.FieldTypeString, Sort: true})
	require.NoError(t, err)

	_, err = view.Table().ParseFilter(`{"tags":{"$some":{"id":"t1"}}}`)
	require.NoError(t, err)
	_, err = view.Table().ParseMergePatch([]byte(`{"tags":["t1"]}`))
	require.NoError(t, err)
}

type pointerResourceRow struct {
	ID string `json:"id" db:"id"`
}

func TestResource_PointerRowsKeepTheirKeys(t *testing.T) {
	first, second := pointerResourceRow{ID: "r1"}, pointerResourceRow{ID: "r2"}
	t.Run("value model", func(t *testing.T) {
		checkResourceRowPages(t, []pointerResourceRow{first, second})
	})
	t.Run("pointer model", func(t *testing.T) {
		checkResourceRowPages(t, []*pointerResourceRow{&first, &second})
	})
	for _, resource := range []*quarry.Table{
		quarry.MustNew[pointerResourceRow](fixture.OnSQLite, "rows").Table(),
		quarry.MustNew[*pointerResourceRow](fixture.OnSQLite, "rows").Table(),
	} {
		for _, item := range []any{first, &first, new(&first)} {
			key, err := resource.Key(item)
			require.NoError(t, err)
			assert.Equal(t, quarry.Key{"r1"}, key)
		}
		type otherRow pointerResourceRow
		for _, item := range []any{nil, (*pointerResourceRow)(nil), new((*pointerResourceRow)(nil)), otherRow(first), 1} {
			_, err := resource.Key(item)
			require.ErrorContains(t, err, "rows")
		}
	}
	r := quarry.MustNew[*pointerResourceRow](fixture.OnSQLite, "rows", quarry.PageSize(1, 10))
	plan, err := quarryplan.List(r.Table(), nil, quarry.Scope{})
	require.NoError(t, err)
	_, err = quarryplan.Page(r, []*pointerResourceRow{nil, &second}, plan)
	require.ErrorContains(t, err, "nil row")
}

func checkResourceRowPages[T any](t *testing.T, items []T) {
	t.Helper()
	r := quarry.MustNew[T](fixture.OnSQLite, "rows", quarry.PageSize(1, 10))
	plan, err := quarryplan.List(r.Table(), nil, quarry.Scope{})
	require.NoError(t, err)
	page, err := quarryplan.Page(r, items, plan)
	require.NoError(t, err)
	require.True(t, page.PageInfo.HasNextPage)
	cursor, err := filter.DecodeCursor(string(page.PageInfo.EndCursor))
	require.NoError(t, err)
	require.Len(t, cursor.Fields, 1)
	assert.Equal(t, "r1", cursor.Fields[0].Value)

	pointers := []*T{&items[0], &items[1]}
	pointerPage, err := quarryplan.PagePointers(r, pointers, plan)
	require.NoError(t, err)
	assert.Equal(t, page.PageInfo, pointerPage.PageInfo)
	_, err = quarryplan.PagePointers(r, []*T{nil, &items[1]}, plan)
	require.ErrorContains(t, err, "nil row")
}

// quarryplan.Page holds a page's items as filter.NewPage holds them: a page
// read forward is a prefix of the rows given, sharing their array; a page
// read backward is a new slice, even of one row; and an empty page a new
// empty slice. Writing to a page's items, or appending to them, writes to
// the rows given only where NewPage's would.
func TestPlanPage_SharesTheRowsAsNewPageDoes(t *testing.T) {
	r := quarry.MustNew[pointerResourceRow](fixture.OnSQLite, "rows", quarry.PageSize(1, 10))
	first, err := quarryplan.List(r.Table(), nil, quarry.Scope{})
	require.NoError(t, err)
	rows := []pointerResourceRow{{ID: "r1"}, {ID: "r2"}}
	forward, err := quarryplan.Page(r, rows, first)
	require.NoError(t, err)
	require.Len(t, forward.Items, 1)
	assert.Same(t, &rows[0], &forward.Items[0], "a page read forward is a prefix of the rows")

	afterReq, err := r.Table().ParseListInput(quarry.ListInput{Cursor: string(forward.PageInfo.EndCursor), PageSize: 1})
	require.NoError(t, err)
	after, err := quarryplan.List(r.Table(), afterReq, quarry.Scope{})
	require.NoError(t, err)
	second, err := quarryplan.Page(r, []pointerResourceRow{{ID: "r2"}, {ID: "r3"}}, after)
	require.NoError(t, err)
	require.True(t, second.PageInfo.HasPrevPage)
	beforeReq, err := r.Table().ParseListInput(quarry.ListInput{Cursor: string(second.PageInfo.StartCursor), PageSize: 1})
	require.NoError(t, err)
	before, err := quarryplan.List(r.Table(), beforeReq, quarry.Scope{})
	require.NoError(t, err)
	require.True(t, before.Keyset.Reverse)
	one := []pointerResourceRow{{ID: "r1"}}
	backward, err := quarryplan.Page(r, one, before)
	require.NoError(t, err)
	require.Len(t, backward.Items, 1)
	assert.NotSame(t, &one[0], &backward.Items[0], "a page read backward is a new slice, even of one row")

	none := make([]pointerResourceRow, 0, 1)
	empty, err := quarryplan.Page(r, none, first)
	require.NoError(t, err)
	require.NotNil(t, empty.Items)
	require.Empty(t, empty.Items)
	empty.Items = append(empty.Items, pointerResourceRow{ID: "appended"})
	assert.Empty(t, none[:1][0].ID, "an empty page's items are a new slice")
}

type keyedDevice struct {
	ID   googleuuid.UUID `json:"id"   db:"id"`
	Name string          `json:"name" db:"name" quarry:"filter"`
}

// A primary key is an index by construction, so a request filtering on
// the key's system field costs as an indexed condition: three key
// equalities under $or fit the default MaxCost.
func TestKeyFilter_CostsAsIndexed(t *testing.T) {
	r := quarry.MustNew[keyedDevice](fixture.OnSQLite, "keyed_devices")
	a, b, c := googleuuid.NewString(), googleuuid.NewString(), googleuuid.NewString()
	_, err := r.Table().ParseListInput(quarry.ListInput{Filter: `{"$or":[{"id":"` + a + `"},{"id":"` + b + `"},{"id":"` + c + `"}]}`})
	require.NoError(t, err)
}

type stdlibKeyed struct {
	ID   uuid.UUID `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string    `json:"name" db:"name" quarry:"filter,sort"`
}

type googleKeyed struct {
	ID   googleuuid.UUID `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string          `json:"name" db:"name" quarry:"filter,sort"`
}

// A resource keyed by the standard library's uuid.UUID lists like one keyed
// by github.com/google/uuid: the same filter SQL, the same cursors.
func TestUUIDKeyedResources_ListAlike(t *testing.T) {
	const id = "0198a3c2-7a1e-7c00-8000-000000000001"
	q := url.Values{"id": {"0198A3C2-7A1E-7C00-8000-000000000001"}, "sort": {"name"}, "page_size": {"1"}}

	std, err := quarry.New[stdlibKeyed](fixture.OnPostgres, "rows")
	require.NoError(t, err)
	stdReq, err := std.Table().ParseList(q)
	require.NoError(t, err)
	stdPlan, err := quarryplan.List(std.Table(), stdReq, quarry.Scope{})
	require.NoError(t, err)
	stdPage, err := quarryplan.Page(std, []stdlibKeyed{{uuid.MustParse(id), "a"}, {uuid.MustParse(id), "b"}}, stdPlan)
	require.NoError(t, err)

	g, err := quarry.New[googleKeyed](fixture.OnPostgres, "rows")
	require.NoError(t, err)
	gReq, err := g.Table().ParseList(q)
	require.NoError(t, err)
	gPlan, err := quarryplan.List(g.Table(), gReq, quarry.Scope{})
	require.NoError(t, err)
	gPage, err := quarryplan.Page(g, []googleKeyed{{googleuuid.MustParse(id), "a"}, {googleuuid.MustParse(id), "b"}}, gPlan)
	require.NoError(t, err)

	assert.Equal(t, gPlan.Page.SQL, stdPlan.Page.SQL)
	assert.Equal(t, gPlan.Page.Args, stdPlan.Page.Args)
	assert.Contains(t, stdPlan.Page.Args, id, "the filter value binds as canonical text")
	assert.Equal(t, gPage.PageInfo.EndCursor, stdPage.PageInfo.EndCursor)
}
