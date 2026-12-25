//go:build unit

package quarryfield

import (
	"reflect"
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/patch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type kind string

type base struct {
	ID string `json:"id"`
}

type Audited struct {
	Note string `json:"note"`
}

type device struct {
	base
	*Audited

	Name   string `json:"name" db:"display_name"`
	Kind   kind   `json:"kind" quarry:"filter"`
	Price  string `json:"price"`
	Secret string `json:"-"`
	Nested struct{ Value string }
}

func walk(t *testing.T, row *device, fields ...core.FieldDeclaration) (*core.StructFields, error) {
	t.Helper()
	generator := core.NewSchemaGenerator(core.WithFields(row, fields...))
	s, err := generator.StructFields(reflect.TypeFor[device]())
	return s, err
}

func TestOf_DeclaresTheFieldPointedTo(t *testing.T) {
	d := device{Audited: &Audited{}}
	tests := []struct {
		name        string
		declaration core.FieldDeclaration
		field       string
	}{
		{"a field", Of(&d.Kind, Label("x")), "Kind"},
		{"a field an embedded struct promotes", Of(&d.ID, Label("x")), "ID"},
		{"a field an embedded pointer promotes", Of(&d.Note, Label("x")), "Note"},
		{"a field the json tag hides", Of(&d.Secret, Label("x")), "Secret"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := walk(t, &d, tt.declaration)
			require.NoError(t, err)
			var labelled []string
			for f := range s.Fields() {
				label := f.Tags().Label
				if label == "x" {
					labelled = append(labelled, f.GoName())
				}
			}
			assert.Equal(t, []string{tt.field}, labelled)
		})
	}
}

func TestOf_RefusesWhatNoRuleAllows(t *testing.T) {
	var elsewhere string
	var d device
	tests := []struct {
		name   string
		fields []core.FieldDeclaration
		want   string
	}{
		{"nil pointer", []core.FieldDeclaration{Of[string](nil)}, "the field pointer is nil"},
		{"the zero declaration", []core.FieldDeclaration{{}}, "the field pointer is nil"},
		{"not a field of the row", []core.FieldDeclaration{Of(&elsewhere)}, "points to no field of the row"},
		{"a member of a named struct", []core.FieldDeclaration{Of(&d.Nested.Value)}, "points to no field of the row"},
		{
			"a field declared twice",
			[]core.FieldDeclaration{Of(&d.Price, Filter()), Of(&d.Price, Sort())},
			"field Price is declared twice in code",
		},
		{
			"a setting its tag gives",
			[]core.FieldDeclaration{Of(&d.Kind, Sort())},
			"field Kind: its quarry tag and quarryfield.Sort both declare it",
		},
		{
			"a column its tag gives",
			[]core.FieldDeclaration{Of(&d.Name, Column("name"))},
			"field Name: its db tag and quarryfield.Column both declare it",
		},
		{
			"a setting given twice",
			[]core.FieldDeclaration{Of(&d.Price, MaxLen(1), MaxLen(2))},
			"quarryfield.MaxLen and quarryfield.MaxLen both declare its maxlen",
		},
		{
			"a capability given twice",
			[]core.FieldDeclaration{Of(&d.Price, Filter(), Filter())},
			"both declare its quarry",
		},
		{
			"two ways to write a field",
			[]core.FieldDeclaration{Of(&d.Price, Patch(), Create())},
			"field Price (declared with quarryfield.Patch, quarryfield.Create): quarry tag names patch and create",
		},
		{
			"a rule its tags refuse",
			[]core.FieldDeclaration{Of(&d.Price, Min("2"), Max("1"))},
			"min 2 exceeds max 1",
		},
		{
			"a path holding a separator",
			[]core.FieldDeclaration{Of(&d.Price, Paths(Path{Member: "a;b", Type: core.FieldTypeString}))},
			"quarryfield.Paths",
		},
		{
			"a join table that is no identifier",
			[]core.FieldDeclaration{Of(&d.Price, Relation(Junction{Table: "a,b", SourceColumns: []string{"a"}, TargetColumns: []string{"b"}}))},
			"not a SQL identifier",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := walk(t, &d, tt.fields...)
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

func TestOf_RefusesAFieldOfNoRow(t *testing.T) {
	var d device
	t.Run("a nil row", func(t *testing.T) {
		_, err := walk(t, nil, Of(&d.Price))
		assert.ErrorContains(t, err, "are declared of a nil row")
	})
	t.Run("behind a nil embedded pointer", func(t *testing.T) {
		other := Audited{}
		_, err := walk(t, &d, Of(&other.Note))
		assert.ErrorContains(t, err, "points to no field of the row")
	})
}

// TestOptions_DeclareEveryTag holds each option to the tag it stands for, and
// the options together to every tag quarry reads on a row's field but those
// only a document's member takes (default, default_on).
func TestOptions_DeclareEveryTag(t *testing.T) {
	tests := []struct {
		option Option
		tag    string
		value  string
	}{
		{Filter(), "quarry", "filter"},
		{Exclude(), "quarry", "-"},
		{FilterOps(filter.OpEq, filter.OpIn), "filter_ops", "eq,in"},
		{PatchOps(patch.PatchOpReplace), "patch_ops", string(patch.PatchOpReplace)},
		{SortDefault(filter.SortDesc), "sort_default", "desc"},
		{FacetTerms(0), "facet", "terms"},
		{FacetTerms(5), "facet", "terms:5"},
		{FacetRanges(Between(0, 50), Between(50, 100.5), AtLeast(100.5)), "facet", "range:0-50,50-100.5,100.5+"},
		{Indexed(), "indexed", "true"},
		{Label("Name"), "label", "Name"},
		{Description("What"), "description", "What"},
		{Column("c"), core.ColumnSetting, "c"},
		{Enum("a", "b, c"), "enum", "a,'b, c'"},
		{MinLen(1), "minlen", "1"},
		{MaxLen(2), "maxlen", "2"},
		{Min("0.5"), "min", "0.5"},
		{Max("2"), "max", "2"},
		{Numeric(12, 2), "numeric", "12,2"},
		{MinItems(1), "minitems", "1"},
		{MaxItems(2), "maxitems", "2"},
		{Required(core.WriteCreate | core.WriteReplace), "required", "create,replace"},
		{Storage(filter.StorageText), "storage", "text"},
		{EnumStorage(), "storage", "enum"},
		{ScalarStorage(core.FieldTypeString), "storage", "scalar:string"},
		{Geo(filter.GeoStorageGeometry), "geo", "geometry"},
		{GeoSRID(3857), "geo_srid", "3857"},
		{Relation(Junction{Table: "j", SourceColumns: []string{"a", "b"}, TargetColumns: []string{"c"}, OwnerKey: []string{"x", "y"}, TenantColumn: "t"}), "relation", "j,a+b,c,x+y,t"},
		{Relation(Junction{Table: "j", SourceColumns: []string{"a"}, TargetColumns: []string{"b"}}), "relation", "j,a,b,id,-"},
		{RelationName("tags"), "relation_name", "tags"},
		{Paths(Path{Member: "a.b", Type: core.FieldTypeString, Sort: true, Facet: true, Group: true, Aggregate: true, Indexed: true}), "paths", "a.b:string:sort+facet+group+aggregate+indexed"},
		{Elements(Path{Member: "v", Type: core.FieldTypeArray, Elem: core.FieldTypeInt}, Path{Member: "n", Type: core.FieldTypeBool}), "elements", "v:[]int;n:bool"},
	}
	declared := map[string]bool{}
	for _, tt := range tests {
		require.Len(t, tt.option.settings, 1, tt.tag)
		got := tt.option.settings[0]
		require.NoError(t, got.Err, tt.tag)
		assert.Equal(t, tt.tag, got.Tag)
		assert.Equal(t, tt.value, got.Value, tt.tag)
		declared[got.Tag] = true
	}
	aggregate := Aggregate(filter.AggregateSum, filter.AggregateAvg).settings
	require.Len(t, aggregate, 2)
	assert.Equal(t, "sum,avg", aggregate[1].Value)
	declared[aggregate[1].Tag] = true
	for _, option := range []Option{Sort(), Patch(), Create(), Server(), Search(), Facet(), Group(), Aggregate(), Include()} {
		assert.Equal(t, "quarry", option.settings[0].Tag)
	}
	for _, s := range GeoMembers("latitude", "longitude").settings {
		declared[s.Tag] = true
	}
	for _, key := range core.TagKeys() {
		if key == core.TagDefault || key == core.TagDefaultOn {
			continue
		}
		assert.True(t, declared[key], "no option declares the %s tag", key)
	}
}
