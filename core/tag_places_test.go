//go:build unit

package core_test

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
)

// taggedIn is a row type with a field of type t tagged tag in place, and
// how the walk names that field.
func taggedIn(place string, t reflect.Type, tag string) reflect.Type {
	field := reflect.StructField{Name: "F", Type: t, Tag: reflect.StructTag(`json:"f" db:"f" ` + tag)}
	row := func(f reflect.StructField) reflect.Type {
		id := reflect.StructField{Name: "ID", Type: reflect.TypeFor[string](), Tag: `json:"id" db:"id"`}
		typ := reflect.StructOf([]reflect.StructField{id, f})
		return typ
	}
	switch place {
	case "hidden":
		field.Tag = reflect.StructTag(`json:"-" db:"f" ` + tag)
	case "member":
		document := reflect.StructField{Name: "Doc", Type: reflect.SliceOf(reflect.StructOf([]reflect.StructField{field})), Tag: `json:"doc" db:"doc"`}
		typ := row(document)
		return typ
	case "embedded":
		base := reflect.StructOf([]reflect.StructField{{Name: "N", Type: reflect.TypeFor[string](), Tag: `json:"n" db:"n"`}})
		field = reflect.StructField{Name: "F", Type: base, Anonymous: true, Tag: reflect.StructTag(tag)}
	case "unexported":
		field.Name, field.PkgPath = "f", "example.com/rows"
	}
	typ := row(field)
	return typ
}

// declared is what schema generation refuses of typ's tags.
func declared(t *testing.T, typ reflect.Type) error {
	t.Helper()
	g := core.NewSchemaGenerator()
	walk, err := g.StructFields(typ)
	if err != nil {
		return err
	}
	var errs []error
	for field := range walk.Fields() {
		errs = append(errs, field.CheckMemberRules(), g.CheckDocument(field))
	}
	err = errors.Join(errs...)
	return err
}

// Each key quarry reads, and each value of its quarry tag, is read in the
// places struct-tags.md lists for it and refused in every other, the error
// naming it: a tag is never passed over.
func TestTags_AreReadOrRefusedWhereverTheyAre(t *testing.T) {
	text, list, relation := reflect.TypeFor[string](), reflect.TypeFor[[]string](), ` relation:"row_tags,row_id,tag_id"`
	number, document := reflect.TypeFor[int](), reflect.TypeFor[map[string]any]()
	type tagged struct {
		typ reflect.Type
		tag string
		// beside are the tags it is read only beside.
		beside string
		readIn []string
	}
	keys := map[string]tagged{
		"filter_ops":    {text, `filter_ops:"$eq"`, `quarry:"filter" `, []string{"field", "member"}},
		"indexed":       {text, `indexed:"true"`, "", []string{"field", "member"}},
		"facet":         {text, `facet:"terms"`, `quarry:"filter,facet" `, []string{"field", "member"}},
		"aggregate":     {number, `aggregate:"sum"`, `quarry:"filter,aggregate" `, []string{"field", "member"}},
		"label":         {text, `label:"Name"`, "", []string{"field", "member"}},
		"required":      {text, `required:"create"`, "", []string{"field", "member"}},
		"patch_ops":     {text, `patch_ops:"replace"`, `quarry:"server" `, []string{"field", "hidden"}},
		"storage":       {document, `storage:"json"`, "", []string{"field", "hidden"}},
		"geo":           {document, `geo:"geometry"`, "", []string{"field", "hidden"}},
		"geo_srid":      {document, `geo_srid:"3857"`, `geo:"geometry" `, []string{"field", "hidden"}},
		"geo_lat":       {document, `geo_lat:"$.lat"`, `geo:"jsonb" `, []string{"field", "hidden"}},
		"geo_lon":       {document, `geo_lon:"$.lon"`, `geo:"jsonb" `, []string{"field", "hidden"}},
		"enum":          {text, `enum:"a,b"`, "", []string{"field", "hidden", "member"}},
		"minlen":        {text, `minlen:"1"`, "", []string{"field", "hidden", "member"}},
		"maxlen":        {text, `maxlen:"1"`, "", []string{"field", "hidden", "member"}},
		"min":           {number, `min:"1"`, "", []string{"field", "hidden", "member"}},
		"max":           {number, `max:"1"`, "", []string{"field", "hidden", "member"}},
		"minitems":      {list, `minitems:"1"`, "", []string{"field", "hidden", "member"}},
		"maxitems":      {list, `maxitems:"1"`, "", []string{"field", "hidden", "member"}},
		"numeric":       {text, `numeric:"4,2"`, "", []string{"field", "hidden", "member"}},
		"default":       {text, `default:"a"`, "", []string{"member"}},
		"default_on":    {text, `default_on:"create"`, `default:"a" `, []string{"member"}},
		"paths":         {document, `paths:"a:string"`, "", []string{"field"}},
		"elements":      {document, `elements:"a:string"`, `quarry:"filter" `, []string{"field"}},
		"description":   {text, `description:"A name"`, "", []string{"field"}},
		"sort_default":  {text, `sort_default:"asc"`, `quarry:"sort" `, []string{"field"}},
		"relation":      {list, relation, "", []string{"field", "hidden"}},
		"relation_name": {list, `relation_name:"tag_ids"`, relation + " ", []string{"field", "hidden"}},
	}
	capabilities := map[string]tagged{
		"filter":    {text, `quarry:"filter"`, "", []string{"field", "member"}},
		"sort":      {text, `quarry:"sort"`, "", []string{"field", "member"}},
		"facet":     {text, `quarry:"filter,facet"`, "", []string{"field", "member"}},
		"group":     {text, `quarry:"filter,group"`, "", []string{"field", "member"}},
		"aggregate": {number, `quarry:"filter,aggregate"`, "", []string{"field", "member"}},
		"server":    {text, `quarry:"server"`, "", []string{"field", "hidden"}},
		"patch":     {text, `quarry:"patch"`, "", []string{"field"}},
		"create":    {text, `quarry:"create"`, "", []string{"field"}},
		"search":    {text, `quarry:"search"`, "", []string{"field"}},
		"include":   {list, `quarry:"filter,include"`, relation + " ", []string{"field", "hidden"}},
		"-":         {text, `quarry:"-"`, "", []string{"field", "hidden", "unexported"}},
	}
	assert.ElementsMatch(t, core.TagKeys(), append(slices.Collect(maps.Keys(keys)), "quarry"), "a key of quarry's is missing here")

	places := []string{"field", "hidden", "member", "embedded", "unexported"}
	check := func(t *testing.T, place string, tt tagged, named string) {
		t.Helper()
		beside := tt.beside
		if place == "field" && named == `tag key "required"` {
			// A row requires only what a client writes, a member its document.
			beside = `quarry:"patch" `
		}
		err := declared(t, taggedIn(place, tt.typ, beside+tt.tag))
		if slices.Contains(tt.readIn, place) {
			require.NoError(t, err)
			return
		}
		require.ErrorContains(t, err, named)
		assert.Regexp(t, `\b[Ff]ield [Ff]\b|default`, err.Error())
	}
	for _, place := range places {
		for key, tt := range keys {
			named := `tag key "` + key + `"`
			defaults := key == core.TagDefault || key == core.TagDefaultOn
			if place == "field" && defaults {
				named = "defaults a typed document's member; a column's default is the resource's"
			}
			t.Run(key+"/"+place, func(t *testing.T) { check(t, place, tt, named) })
		}
		for capability, tt := range capabilities {
			t.Run("quarry "+capability+"/"+place, func(t *testing.T) { check(t, place, tt, `quarry:"`+capability+`"`) })
		}
	}
}

type shadowedWire struct {
	Name string `json:"name" quarry:"filter" filter_op:"eq" default:"x"`
	Role string `json:"role" quarry:"patch"`
}

type shadowingRow struct {
	shadowedWire
	Name string `json:"name" db:"name" quarry:"patch" validate:"required" gorm:"index"`
	Role string `json:"role" quarry:"server"`
}

type snapshotRow struct {
	ID     string         `json:"id" db:"id"`
	Before *shadowingRow  `json:"before" db:"before" quarry:"-"`
	Rows   []shadowingRow `json:"rows" db:"-"`
}

// A shadowed field's tags are left alone, as are another library's keys, one
// of quarry's named as another's, and the members of a document tagged "-"
// or that no column holds, which may be another resource's rows.
func TestTags_LeftAlone(t *testing.T) {
	require.NoError(t, declared(t, reflect.TypeFor[shadowingRow]()))
	require.NoError(t, declared(t, reflect.TypeFor[snapshotRow]()))

	typ := taggedIn("member", reflect.TypeFor[string](), `description:"A name"`)
	g := core.NewSchemaGenerator(core.WithForeignTagKeys("description", "quarry"))
	walk, err := g.StructFields(typ)
	require.NoError(t, err)
	for field := range walk.Fields() {
		require.NoError(t, g.CheckDocument(field))
	}
	_, err = g.StructFields(taggedIn("embedded", reflect.TypeFor[string](), `quarry:"server"`))
	require.ErrorContains(t, err, `has quarry:"server", which quarry does not read on an embedded struct`, "the quarry tag is no other library's")
}
