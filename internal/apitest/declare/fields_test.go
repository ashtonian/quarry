//go:build unit

package declare_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryfield"
	"github.com/ashtonian/quarry/quarrygen"
	"github.com/ashtonian/quarry/quarryopenapi"
)

type (
	sensorPort struct {
		Number int    `json:"number" quarry:"filter"`
		Speed  string `json:"speed"`
	}
	sensorPoint struct {
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
	}
	sensorSize struct {
		Width int `json:"width"`
	}
)

// taggedSensor declares a sensor in struct tags. Its row type is named
// sensor, as plainSensor's is, so the two resources differ in nothing their
// documents could show but how their fields are declared.
func taggedSensor(t *testing.T) declaredSensor {
	t.Helper()
	type sensor struct {
		ID        string         `json:"id" quarry:"filter,sort"`
		TenantID  string         `json:"tenant_id"`
		Name      string         `json:"name" quarry:"filter,sort,patch,search" required:"create,replace" filter_ops:"eq,ilike,contains" minlen:"1" maxlen:"200" label:"Name" description:"What the sensor is called" indexed:"true"`
		Kind      string         `json:"kind" quarry:"filter,facet,create" required:"create" enum:"sensor,gateway,camera" facet:"terms:10"`
		Price     float64        `json:"price" quarry:"filter,facet,patch,sort" facet:"range:0-50,50+" min:"0" max:"1000" patch_ops:"replace"`
		Labels    map[string]any `json:"labels" quarry:"filter,patch" storage:"jsonb" paths:"region:string:sort+facet+indexed;rank:int"`
		Codes     []string       `json:"codes" quarry:"filter,patch" minitems:"0" maxitems:"10" enum:"a,b"`
		Ports     []sensorPort   `json:"ports" quarry:"filter,patch" elements:"speed:string"`
		Location  *sensorPoint   `json:"location" db:"loc" quarry:"filter" geo:"jsonb" geo_lat:"$.latitude" geo_lon:"$.longitude"`
		Size      sensorSize     `json:"size" quarry:"filter,patch" filter_ops:"eq,null"`
		Note      *string        `json:"note" quarry:"server"`
		Hidden    string         `json:"-" db:"-"`
		CreatedAt time.Time      `json:"created_at" quarry:"filter,sort" sort_default:"desc"`
		Groups    []string       `json:"-" db:"-" quarry:"filter,include,patch" relation:"sensor_groups,sensor_id,group_id" relation_name:"groups"`
	}
	def := quarry.MustDefine[sensor]("sensors", quarry.TenantColumn("tenant_id"))
	declared := declarationsOf(t, def)
	return declared
}

// plainSensor declares the same sensor in code, on a row type that carries
// only what a generator such as sqlc writes: json and db tags.
func plainSensor(t *testing.T) declaredSensor {
	t.Helper()
	type sensor struct {
		ID        string         `json:"id"`
		TenantID  string         `json:"tenant_id"`
		Name      string         `json:"name"`
		Kind      string         `json:"kind"`
		Price     float64        `json:"price"`
		Labels    map[string]any `json:"labels"`
		Codes     []string       `json:"codes"`
		Ports     []sensorPort   `json:"ports"`
		Location  *sensorPoint   `json:"location"`
		Size      sensorSize     `json:"size"`
		Note      *string        `json:"note"`
		Hidden    string         `json:"-"`
		CreatedAt time.Time      `json:"created_at"`
		Groups    []string       `json:"-"`
	}
	var s sensor
	def := quarry.MustDefine[sensor]("sensors", quarry.TenantColumn("tenant_id"), quarry.Fields(&s,
		quarryfield.Of(&s.ID, quarryfield.Filter(), quarryfield.Sort()),
		quarryfield.Of(&s.Name,
			quarryfield.Filter(), quarryfield.Sort(), quarryfield.Patch(), quarryfield.Search(),
			quarryfield.Required(core.WriteCreate|core.WriteReplace),
			quarryfield.FilterOps(filter.OpEq, filter.OpILike, filter.OpContains),
			quarryfield.MinLen(1), quarryfield.MaxLen(200), quarryfield.Label("Name"),
			quarryfield.Description("What the sensor is called"), quarryfield.Indexed()),
		quarryfield.Of(&s.Kind,
			quarryfield.Filter(), quarryfield.Facet(), quarryfield.Create(), quarryfield.Required(core.WriteCreate),
			quarryfield.Enum("sensor", "gateway", "camera"), quarryfield.FacetTerms(10)),
		quarryfield.Of(&s.Price,
			quarryfield.Filter(), quarryfield.Facet(), quarryfield.Patch(), quarryfield.Sort(),
			quarryfield.FacetRanges(quarryfield.Between(0, 50), quarryfield.AtLeast(50)),
			quarryfield.Min("0"), quarryfield.Max("1000"), quarryfield.PatchOps(patch.PatchOpReplace)),
		quarryfield.Of(&s.Labels,
			quarryfield.Filter(), quarryfield.Patch(), quarryfield.Storage(filter.StorageJSONB),
			quarryfield.Paths(
				quarryfield.Path{Member: "region", Type: core.FieldTypeString, Sort: true, Facet: true, Indexed: true},
				quarryfield.Path{Member: "rank", Type: core.FieldTypeInt},
			)),
		quarryfield.Of(&s.Codes,
			quarryfield.Filter(), quarryfield.Patch(), quarryfield.MinItems(0), quarryfield.MaxItems(10), quarryfield.Enum("a", "b")),
		quarryfield.Of(&s.Ports,
			quarryfield.Filter(), quarryfield.Patch(), quarryfield.Elements(quarryfield.Path{Member: "speed", Type: core.FieldTypeString})),
		quarryfield.Of(&s.Location,
			quarryfield.Column("loc"), quarryfield.Filter(), quarryfield.Geo(filter.GeoStorageJSONB),
			quarryfield.GeoMembers("latitude", "longitude")),
		quarryfield.Of(&s.Size,
			quarryfield.Filter(), quarryfield.Patch(), quarryfield.FilterOps(filter.OpEq, filter.OpNull)),
		quarryfield.Of(&s.Note, quarryfield.Server()),
		quarryfield.Of(&s.Hidden, quarryfield.Column("-")),
		quarryfield.Of(&s.CreatedAt,
			quarryfield.Filter(), quarryfield.Sort(), quarryfield.SortDefault(filter.SortDesc)),
		quarryfield.Of(&s.Groups,
			quarryfield.Column("-"), quarryfield.Filter(), quarryfield.Include(), quarryfield.Patch(),
			quarryfield.Relation(quarryfield.Junction{Table: "sensor_groups", SourceColumns: []string{"sensor_id"}, TargetColumns: []string{"group_id"}}),
			quarryfield.RelationName("groups")),
	))
	declared := declarationsOf(t, def)
	return declared
}

// declaredSensor is what a resource publishes of its declaration: its schema
// document, the OpenAPI document of its routes and its generated catalog.
type declaredSensor struct {
	schema  []byte
	openAPI []byte
	catalog map[string]string
}

func declarationsOf[T any](t *testing.T, def *quarry.Definition[T]) declaredSensor {
	t.Helper()
	schema, err := json.Marshal(def.Declaration().Schema())
	require.NoError(t, err)

	resource, err := def.Bind(providertest.Compile(filtersql.SQLite()))
	require.NoError(t, err)
	registry := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(registry, resource))
	routes, err := exchange.Routes(resource, func(context.Context, exchange.Request) (quarry.Scope, error) {
		scope := quarry.Scope{Tenant: "t"}
		return scope, nil
	})
	require.NoError(t, err)
	document, err := quarryopenapi.Build(quarryopenapi.Info{Title: "sensors", Version: "1"}, registry,
		quarryopenapi.Resource("/sensors", resource, routes))
	require.NoError(t, err)
	openAPI, err := json.Marshal(document)
	require.NoError(t, err)

	dir := t.TempDir()
	require.NoError(t, (quarrygen.Options{OwnPackage: true}).Write(dir, def.Declaration()))
	catalog := map[string]string{}
	require.NoError(t, fs.WalkDir(os.DirFS(dir), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(filepath.Join(dir, path))
		catalog[path] = string(content)
		return err
	}))
	require.NotEmpty(t, catalog)

	declared := declaredSensor{schema: schema, openAPI: openAPI, catalog: catalog}
	return declared
}

// A resource declared in code publishes, byte for byte, what the same one
// declared in tags does.
func TestFields_CodeAndTagsDeclareOneResource(t *testing.T) {
	tagged := taggedSensor(t)
	plain := plainSensor(t)

	assert.JSONEq(t, string(tagged.schema), string(plain.schema))
	assert.Equal(t, string(tagged.schema), string(plain.schema))
	assert.Equal(t, string(tagged.openAPI), string(plain.openAPI))
	assert.Equal(t, tagged.catalog, plain.catalog)
}

// An option that names what replaces a type's defaults names something: with
// no argument it would leave the defaults in place.
func TestFields_RefusesAnEmptyList(t *testing.T) {
	type row struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var r row
	for name, tt := range map[string]struct {
		option quarryfield.Option
		want   string
	}{
		"filter operators": {quarryfield.FilterOps(), "quarryfield.FilterOps: names at least one operator; without the option the field takes its type's defaults"},
		"patch operations": {quarryfield.PatchOps(), "quarryfield.PatchOps: names at least one operation; without the option the field takes its type's defaults"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := quarry.Define[row]("rows", quarry.Fields(&r,
				quarryfield.Of(&r.Name, quarryfield.Filter(), quarryfield.Patch(), tt.option),
			))
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

// A field declared of another type than the row's would be read by no schema,
// so Define refuses it.
func TestFields_RefusesAnotherRowType(t *testing.T) {
	type other struct {
		ID string `json:"id"`
	}
	type row struct {
		ID string `json:"id"`
	}
	var o other
	_, err := quarry.Define[row]("rows", quarry.Fields(&o,
		quarryfield.Of(&o.ID, quarryfield.Filter()),
	))
	assert.ErrorContains(t, err, "fields of declare_test.other are declared, but the row type is declare_test.row")
}
