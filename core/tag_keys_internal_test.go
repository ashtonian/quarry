//go:build unit

package core

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every key quarry lists as its own is one it reads: setting it changes
// what the walk reads from the field, or makes the field's rules
// unreadable, as a row field's default is. A listed key no reader looks at
// would let a field carry it without a word, and point a misspelling at
// it.
func TestQuarryTagKeys_AreRead(t *testing.T) {
	values := map[string]string{
		"quarry": "filter", "indexed": "true",
		ConstraintEnum: "a", ConstraintMinLen: "1", ConstraintMaxLen: "1", ConstraintMin: "1", ConstraintMax: "1",
		ConstraintMinItems: "1", ConstraintMaxItems: "1", ConstraintNumeric: "1",
		TagRequired: "create", TagDefaultOn: "create",
	}
	// beside are the tags some keys are read only beside.
	beside := map[string]string{
		"filter_ops": ` quarry:"filter"`, "elements": ` quarry:"filter"`, "patch_ops": ` quarry:"patch"`, "relation_name": ` relation:"x"`,
		"geo_srid": ` geo:"jsonb"`, "geo_lat": ` geo:"jsonb"`, "geo_lon": ` geo:"jsonb"`,
	}
	k := fieldsKey{name: "json", column: "db"}
	type read struct {
		tags   Tags
		enum   []string
		bounds Bounds
		rules  MemberRules
	}
	readTag := func(t *testing.T, tag string) (read, error) {
		t.Helper()
		sf := reflect.StructField{Name: "F", Type: reflect.TypeFor[string](), Tag: reflect.StructTag(`json:"f"` + tag)}
		tags, err := readTags(sf.Tag, k)
		require.NoError(t, err, tag)
		enum, bounds, err := readConstraints(sf.Tag)
		require.NoError(t, err, tag)
		rules, rulesErr := readRowRules(sf.Type, sf.Tag, tags.Quarry)
		got := read{tags: tags, enum: enum, bounds: bounds, rules: rules}
		return got, rulesErr
	}
	for _, key := range TagKeys() {
		t.Run(key, func(t *testing.T) {
			value, ok := values[key]
			if !ok {
				value = "x"
			}
			without, err := readTag(t, beside[key])
			require.NoError(t, err)
			got, rulesErr := readTag(t, beside[key]+` `+key+`:"`+value+`"`)
			changed := !reflect.DeepEqual(got, without) || rulesErr != nil
			assert.True(t, changed, "tag key %q changes nothing quarry reads", key)
		})
	}
}
