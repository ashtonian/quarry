//go:build unit

package quarryopenapi

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/providertest"
)

// partNode holds itself, through a pointer, a list and a map, and holds a
// type every document holds elsewhere too.
type partNode struct {
	SKU    string              `json:"sku" required:"create,replace" maxlen:"4"`
	Origin partPlace           `json:"origin,omitzero"`
	Next   *partNode           `json:"next,omitempty"`
	Parts  []partNode          `json:"parts,omitempty"`
	ByName map[string]partNode `json:"by_name,omitempty"`
}

type partPlace struct {
	Country string `json:"country" maxlen:"2"`
}

type assembly struct {
	ID   string     `json:"id"   db:"id"`
	Root *partNode  `json:"root" db:"root" quarry:"patch"`
	Made *partPlace `json:"made" db:"made" quarry:"patch"`
	// Kept is written by the server alone, so a replace holds it.
	Kept *partNode `json:"kept" db:"kept" quarry:"server"`
}

// namedRow is a row whose documents a test's types name.
type namedRow[T any] struct {
	ID  string `json:"id"  db:"id"`
	Doc T      `json:"doc" db:"doc" quarry:"patch"`
}

// mounted is the part of T's resource, served as table, registered in reg.
func mounted[T any](t *testing.T, reg *exchange.SchemaRegistry, table string, opts ...ResourceOption) Part {
	t.Helper()
	res := quarry.MustNew[T](providertest.Compile(filtersql.SQLite()), table, quarry.ClientKeys())
	require.NoError(t, exchange.RegisterResource(reg, res))
	routes, err := exchange.Routes(res, func(context.Context, exchange.Request) (quarry.Scope, error) { return quarry.Scope{}, nil })
	require.NoError(t, err)
	p := Resource("/"+table, res, routes, opts...)
	return p
}

func buildParts(reg *exchange.SchemaRegistry, parts ...Part) (*Document, error) {
	doc, err := Build(Info{Title: "documents", Version: "1"}, reg, parts...)
	return doc, err
}

// Each type a row's documents hold is one component an answer refers to
// wherever it holds the type, and one of each body, which states that
// write's member rules; a member a replace holds is the stored value, as an
// answer writes it.
func TestBuild_DescribesADocumentTypeOnce(t *testing.T) {
	reg := exchange.NewSchemaRegistry()
	doc, err := buildParts(reg, mounted[assembly](t, reg, "assemblies"))
	require.NoError(t, err)
	schemas := doc.Components.Schemas

	answer, create, replace := schemas["Assembly"].Properties, schemas["AssemblyCreate"].Properties, schemas["AssemblyReplace"].Properties
	assert.Equal(t, nullable(RefTo("PartNode")), answer["root"])
	assert.Equal(t, nullable(RefTo("PartNodeCreate")), create["root"])
	assert.Equal(t, nullable(RefTo("PartNodeReplace")), replace["root"])
	assert.Equal(t, nullable(RefTo("PartNode")), replace["kept"], "a held member")
	assert.Equal(t, nullable(RefTo("PartPlaceCreate")), create["made"])

	for _, use := range []string{"", "Create"} {
		node := schemas["PartNode"+use]
		require.NotNil(t, node)
		self := RefTo("PartNode" + use)
		assert.Equal(t, self, withoutNull(node.Properties["next"]))
		assert.Equal(t, self, withoutNull(node.Properties["parts"]).Items)
		assert.Equal(t, self, withoutNull(node.Properties["by_name"]).AdditionalProperties)
		assert.Equal(t, RefTo("PartPlace"+use), node.Properties["origin"])
	}
	assert.Empty(t, schemas["PartNode"].Required, "an answer's members are optional")
	assert.Nil(t, schemas["PartNode"].Properties["sku"].MaxLength, "and hold what was stored")
	assert.Equal(t, []string{"sku"}, schemas["PartNodeCreate"].Required)
	assert.Equal(t, []string{"sku"}, schemas["PartNodeReplace"].Required)
}

// A body's rules hold a type at any depth below itself.
func TestBuild_HoldsATypeBelowItselfToItsRules(t *testing.T) {
	reg := exchange.NewSchemaRegistry()
	doc, err := buildParts(reg, mounted[assembly](t, reg, "assemblies"))
	require.NoError(t, err)
	schema := compileComponent(t, doc.Components.Schemas, "AssemblyCreate")
	for _, tt := range []struct {
		root  string
		valid bool
	}{
		{`{"sku":"a","parts":[{"sku":"b","by_name":{"c":{"sku":"c","next":{"sku":"d"}}}}]}`, true},
		{`{"sku":"a","parts":[{"sku":"b","by_name":{"c":{"sku":"c","next":{}}}}]}`, false},
		{`{"sku":"a","parts":[{"sku":"b","by_name":{"c":{"sku":"c","next":{"sku":"abcde"}}}}]}`, false},
		{`{"sku":"a","next":{"sku":"b","next":{"sku":"c","origin":{"country":"NOR"}}}}`, false},
		{`{"sku":"a","next":{"sku":"b","next":{"sku":"c","origin":{"country":"NO"}}}}`, true},
	} {
		input, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"id":"a","root":` + tt.root + `}`))
		require.NoError(t, err)
		verdict := schema.Validate(input)
		assert.Equal(t, tt.valid, verdict == nil, "%s: %v", tt.root, verdict)
	}
}

type (
	box[T any] struct {
		Held T `json:"held"`
	}
	pair[A, B any] struct {
		First  A `json:"first"`
		Second B `json:"second"`
	}
	tree  map[string]tree
	stack []stack
	// knot is a generic type that holds itself.
	knot[T any] struct {
		Value T         `json:"value"`
		Next  *knot[T]  `json:"next,omitempty"`
		Kept  []knot[T] `json:"kept,omitempty"`
	}
	partNodes []partNode
)

// A type's components are named for its Go name, a generic instance's
// arguments after it; a type without a name an identifier holds, and a list
// or a map that does not hold itself, is described where it is used.
func TestTypeNames_AreTheTypesOwn(t *testing.T) {
	names := &typeNames{declared: map[reflect.Type]string{reflect.TypeFor[partNodes](): "Parts"}}
	for _, tt := range []struct {
		t    reflect.Type
		want string
	}{
		{reflect.TypeFor[partNode](), "PartNode"},
		{reflect.TypeFor[client.Schema](), "Schema"},
		{reflect.TypeFor[box[partPlace]](), "BoxPartPlace"},
		{reflect.TypeFor[pair[string, []client.Schema]](), "PairStringSchema"},
		{reflect.TypeFor[pair[box[int], map[string]*partPlace]](), "PairBoxIntMapStringPartPlace"},
		{reflect.TypeFor[knot[partPlace]](), "KnotPartPlace"},
		{reflect.TypeFor[tree](), "Tree"},
		{reflect.TypeFor[stack](), "Stack"},
		{reflect.TypeFor[partNodes](), "Parts"},
		{reflect.TypeFor[[]partNode](), ""},
		{reflect.TypeFor[map[string]partNode](), ""},
		{reflect.TypeFor[box[struct{ N int }]](), ""},
		{reflect.TypeFor[struct{ N int }](), ""},
	} {
		name, named, err := names.of(tt.t)
		require.NoError(t, err, "%s", tt.t)
		assert.Equal(t, tt.want, name, "%s", tt.t)
		assert.Equal(t, tt.want != "", named, "%s", tt.t)
	}
	_, _, err := names.of(reflect.TypeFor[knot[struct{ N int }]]())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "TypeName")
}

// A list and a map that hold themselves are components of their elements,
// null where they are used.
func TestShapes_DescribeAListThatHoldsItself(t *testing.T) {
	b := newBuilder(Info{Title: "documents", Version: "1"}, exchange.NewSchemaRegistry())
	held, err := b.answers.of(reflect.TypeFor[tree](), false)
	require.NoError(t, err)
	assert.Equal(t, nullable(RefTo("Tree")), held)
	assert.Equal(t, &Schema{Type: Types{"object"}, AdditionalProperties: nullable(RefTo("Tree"))}, b.doc.Components.Schemas["Tree"])
	held, err = b.creates.of(reflect.TypeFor[stack](), false)
	require.NoError(t, err)
	assert.Equal(t, nullable(RefTo("StackCreate")), held)
	assert.Equal(t, &Schema{Type: Types{"array"}, Items: nullable(RefTo("StackCreate"))}, b.doc.Components.Schemas["StackCreate"])
}

// Build refuses a type whose components' names another has, whichever part
// comes first, until a name is declared for one.
func TestBuild_RefusesTypesNamedAlike(t *testing.T) {
	// Schema is a document type here and client's own name in client.
	type Schema struct {
		Text string `json:"text"`
	}
	type twins struct {
		Mine   Schema        `json:"mine"`
		Theirs client.Schema `json:"theirs"`
	}
	tests := []struct {
		name    string
		parts   func(t *testing.T, reg *exchange.SchemaRegistry) []Part
		want    []string
		naming  Part
		renamed string
	}{
		{
			name: "two types",
			parts: func(t *testing.T, reg *exchange.SchemaRegistry) []Part {
				t.Helper()
				parts := []Part{mounted[namedRow[twins]](t, reg, "twin_rows")}
				return parts
			},
			want:   []string{"component Schema", "quarryopenapi.Schema", "github.com/ashtonian/quarry/client", "TypeName"},
			naming: TypeName[Schema]("MineSchema"), renamed: "MineSchemaReplace",
		},
		{
			name: "a type and a resource's row",
			parts: func(t *testing.T, reg *exchange.SchemaRegistry) []Part {
				t.Helper()
				parts := []Part{mounted[namedRow[partPlace]](t, reg, "place_rows"), mounted[assembly](t, reg, "assemblies", Named("PartPlace"))}
				return parts
			},
			want:   []string{"component PartPlace", "assemblies", "TypeName"},
			naming: TypeName[*partPlace]("Place"), renamed: "PlaceCreate",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := exchange.NewSchemaRegistry()
			parts := tt.parts(t, reg)
			_, err := buildParts(reg, parts...)
			require.ErrorIs(t, err, ErrBuild)
			for _, want := range tt.want {
				assert.Contains(t, err.Error(), want)
			}
			doc, err := buildParts(reg, append(parts, tt.naming)...)
			require.NoError(t, err)
			assert.Contains(t, doc.Components.Schemas, tt.renamed)
		})
	}
}

// Build refuses a TypeName it cannot name components by.
func TestBuild_RefusesATypeNameOfNoComponent(t *testing.T) {
	for _, tt := range []struct {
		name  string
		parts []Part
		want  string
	}{
		{"no identifier", []Part{TypeName[partPlace]("part place")}, "no identifier"},
		{"a scalar", []Part{TypeName[string]("Text")}, "described where it is used"},
		{"named twice", []Part{TypeName[partPlace]("Place"), TypeName[partPlace]("Spot")}, "named twice"},
		{"every document's", []Part{TypeName[partPlace]("Problem")}, "every document's too: name the type with TypeName"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := buildParts(exchange.NewSchemaRegistry(), tt.parts...)
			require.ErrorIs(t, err, ErrBuild)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}
