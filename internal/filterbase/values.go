package filterbase

import (
	"fmt"
	"reflect"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
)

// LookupStored is a lookup's value as the database holds it
// (corevalue.StoredValue): a scanned pointer followed, a driver.Valuer read;
// nil for NULL.
func LookupStored(column string, v any) (any, error) {
	stored, null, err := corevalue.StoredValue(v)
	if err != nil {
		err = InvalidLookup(fmt.Sprintf("lookup column %q: %v", column, err))
		return nil, err
	}
	if null {
		return nil, nil
	}
	return stored, nil
}

// ProjectedValue is a stored value (LookupStored) as normalization takes
// it: a UUID column scans to a UUID type (core.IsUUIDType), and
// normalization reads UUIDs as text.
func ProjectedValue(stored any) any {
	u, ok := core.UUIDText(stored)
	if ok {
		return u
	}
	return stored
}

// MemberType is the type a document member read as a path of type t
// compares and keys in: a number member as a decimal, exactly, as
// PostgreSQL compares it (::numeric); any other in t.
func MemberType(t core.FieldType) core.TypeInfo {
	if t == core.FieldTypeInt || t == core.FieldTypeFloat {
		t = core.FieldTypeDecimal
	}
	info := core.TypeInfo{Type: t}
	return info
}

// NamesTenant reports whether tenant names a tenant: it is neither nil nor
// an empty string of any string type, what a missing header or claim reads
// as, which every scope treats as no tenant rather than binding the empty
// string.
func NamesTenant(tenant any) bool {
	if tenant == nil {
		return false
	}
	v := reflect.ValueOf(tenant)
	names := v.Kind() != reflect.String || v.Len() > 0
	return names
}
