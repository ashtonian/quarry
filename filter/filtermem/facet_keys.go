package filtermem

import (
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/internal/jsondoc"
)

// FacetKeys returns the terms buckets a value of f counts in, keyed as
// filtersql.BuildFacetQuery keys them, for a backend that counts in Go: none
// for NULL or an absent member, one for a scalar, and each distinct element
// of a list once. v is f's value, or for a JSON path its column's document,
// read as filter.PathValue reads one.
//
// A key is the value's canonical text (corevalue.CanonicalText), the text a
// terms facet's statement keys the column by: a string as itself, a boolean
// as true or false, a number as its canonical decimal text — a path member's
// exactly as written, a float32 field's at float32 precision — a date as
// YYYY-MM-DD, a timestamp as corevalue.FormatTimestamp and a UUID lower-case
// and hyphenated, however it is spelled. A float's or a decimal's NaN or
// infinity has none. A field whose values have no key every backend reads
// alike is refused, as filtersql.BuildFacetQuery refuses it.
func FacetKeys(v any, f *filter.FieldSchema) ([]string, error) {
	err := filter.CheckFacetKeys(f)
	if err != nil {
		err = facetKeyError(f, err)
		return nil, err
	}
	keys, err := facetKeys(v, f)
	return keys, err
}

// facetKeys is FacetKeys of a field whose facet keys are checked
// (filter.CheckFacetKeys).
func facetKeys(v any, f *filter.FieldSchema) ([]string, error) {
	if f.Path != nil {
		keys, err := pathFacetKeys(v, f)
		return keys, err
	}
	if f.DataType != core.FieldTypeArray {
		key, ok, err := columnFacetKey(v, f)
		if err != nil || !ok {
			return nil, err
		}
		keys := []string{key}
		return keys, nil
	}
	v, err := core.Deref(v)
	if err != nil {
		err = facetKeyError(f, err)
		return nil, err
	}
	if v == nil {
		return nil, nil
	}
	items, isSlice := corevalue.AnySlice(v)
	if !isSlice {
		err = fmt.Errorf("facet %s: %s is not a list", f.ExternalName, gowalker.TypeText(reflect.TypeOf(v)))
		return nil, err
	}
	a := scalarArray{items: items, field: f, reading: readColumn}
	keys, err := a.distinctKeys(f)
	return keys, err
}

// distinctKeys are the array's elements' facet keys, each once, in the
// order their elements are held.
func (a *scalarArray) distinctKeys(f *filter.FieldSchema) ([]string, error) {
	var keys distinctKeys
	for i := range a.len() {
		key, ok, err := a.key(i)
		if err != nil {
			err = facetKeyError(f, err)
			return nil, err
		}
		if ok {
			keys.add(key)
		}
	}
	return keys.list, nil
}

// pathFacetKeys is FacetKeys of a JSON path field over doc.
func pathFacetKeys(doc any, f *filter.FieldSchema) ([]string, error) {
	d, err := jsondoc.ReadDocument(doc)
	if err != nil {
		err = fmt.Errorf("facet %s: %w", f.ExternalName, err)
		return nil, err
	}
	i, ok := jsondoc.Path(d, f.Path.Segments)
	if !ok {
		return nil, nil
	}
	if f.DataType != core.FieldTypeArray {
		key, ok, err := memberFacetKey(jsondoc.ScalarAt(d, i), f.DataType)
		if err != nil || !ok {
			err = facetKeyError(f, err)
			return nil, err
		}
		keys := []string{key}
		return keys, nil
	}
	a := memberArray(f, d, i, ok)
	keys, distinctKeysErr := a.distinctKeys(f)
	return keys, distinctKeysErr
}

// memberFacetKey is s's key as a member of type t reads it (pathMember):
// its canonical text (corevalue.CanonicalText), a number member exactly as
// written, read without boxing it where the member's Scalar writes its key
// (typedMember, corevalue.Scalar.CanonicalText).
func memberFacetKey(s jsondoc.Scalar, t core.FieldType) (string, bool, error) {
	m, present, err := jsondoc.ReadPathScalar(s, t)
	if err != nil || !present {
		return "", false, err
	}
	info := filterbase.MemberType(t)
	if !typedMember(t) {
		text, err := corevalue.CanonicalText(info, jsondoc.BoxedMember(m, t))
		if err != nil {
			return "", false, err
		}
		return text, true, nil
	}
	key, err := m.CanonicalText(info)
	if err != nil {
		return "", false, err
	}
	return key, true, nil
}

// valueFacetKey is a column value's key as a column of type info holds it:
// its canonical text (corevalue.CanonicalText), the text a terms facet's
// statement keys the column by, a float32 column's at float32 precision.
// The value is read as the column holds it into its Scalar
// (corevalue.StoredScalarOf), and keyed by the Scalar's text
// (corevalue.Scalar.CanonicalText): a facet counts every row, and a text held
// in its canonical form is its own key, neither normalized nor copied.
// NULL and a float's or a decimal's NaN or infinity (corevalue.NonFinite) have
// none. The type is one a facet keys (filter.CheckFacetKeys), checked once for
// every row it keys.
func valueFacetKey(info core.TypeInfo, v any) (string, bool, error) {
	s, present, err := corevalue.StoredScalarOf(info, v)
	if err != nil || !present || s.NonFinite() {
		return "", false, err
	}
	key, err := s.CanonicalText(info)
	if err != nil {
		return "", false, err
	}
	return key, true, nil
}

// columnFacetKey is the facet key of v, the value of f's column of a
// scalar type, and false for none (NULL, or a non-finite number).
func columnFacetKey(v any, f *filter.FieldSchema) (string, bool, error) {
	key, ok, err := valueFacetKey(scalarInfo(f), v)
	err = facetKeyError(f, err)
	return key, ok, err
}

func facetKeyError(f *filter.FieldSchema, err error) error {
	if err == nil {
		return nil
	}
	err = fmt.Errorf("facet %s: %w", f.ExternalName, err)
	return err
}

// distinctKeys collects keys in first-seen order, each once.
type distinctKeys struct {
	list []string
	seen map[string]bool
}

func (d *distinctKeys) add(key string) {
	if d.seen == nil {
		d.seen = map[string]bool{}
	}
	if !d.seen[key] {
		d.seen[key] = true
		d.list = append(d.list, key)
	}
}
