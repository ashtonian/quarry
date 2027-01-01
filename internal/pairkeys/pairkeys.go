// Package pairkeys reads the keys a membership change names as the keys a
// relation's pair table holds: the one rule patch applies to a row in memory
// and patch/patchsql binds into a statement.
package pairkeys

import (
	"errors"
	"fmt"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/corebase"
)

// NamedColumns are the target columns a membership's values name a row of
// rel by (core.RelationSchema.NamedKey), with their types.
func NamedColumns(rel *core.RelationSchema) ([]string, []core.TypeInfo) {
	named := rel.NamedKey()
	columns := make([]string, len(named))
	types := make([]core.TypeInfo, len(named))
	for i, at := range named {
		columns[i], types[i] = rel.TargetColumns[at], rel.TargetTypes[at]
	}
	return columns, types
}

// OfValues are a membership op's values as keys of the columns, as given:
// a one-column key's value is the scalar itself, a longer key's a core.Key
// (or []any) of a value per column.
func OfValues(values []any, columns []string) ([]core.Key, error) {
	keys := make([]core.Key, len(values))
	for i, v := range values {
		switch k := v.(type) {
		case core.Key:
			keys[i] = k
		case []any:
			keys[i] = k
		default:
			if len(columns) != 1 {
				err := fmt.Errorf("value %d is %s; a target key of %d columns is an array of its values", i, corebase.JSONKind(v), len(columns))
				return nil, err
			}
			keys[i] = core.Key{v}
		}
	}
	return keys, nil
}

// Normalized are keys as one parameter binds them: each in its columns'
// canonical form by the one key rule (corevalue.NormalizeKey), which the root
// package's targets and owners are normalized by too, so a key binds alike
// as a target and as a relation's member, and within what every store
// holds (CheckStored).
func Normalized(keys []core.Key, columns []string, types []core.TypeInfo) ([]core.Key, error) {
	out := corebase.Slices[core.Key](len(keys), len(types))
	for i, k := range keys {
		normalized, err := corevalue.NormalizeKey(types, k)
		if err != nil {
			valueErr, ok := errors.AsType[*corevalue.KeyValueError](err)
			switch {
			case !ok:
				err = fmt.Errorf("key %d: %w", i, err)
				return nil, err
			case len(columns) == 1:
				err = fmt.Errorf("key %d: %w", i, valueErr.Err)
				return nil, err
			}
			err = fmt.Errorf("key %d: column %s: %w", i, columns[valueErr.Index], valueErr.Err)
			return nil, err
		}
		copy(out[i], normalized)
	}
	err := CheckStored(out, columns, types)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CheckStored refuses a key of keys holding, in a column of an integer
// type, an integer beyond the 64-bit signed range every store holds
// (corevalue.ErrIntegerBeyondStorage): no row has that key, and a store that
// looked it up would find none and change the pairs as if it named no
// row. The error names the key and, of several, its column.
func CheckStored(keys []core.Key, columns []string, types []core.TypeInfo) error {
	for i, k := range keys {
		for c, t := range types {
			if t.Type != core.FieldTypeInt || c >= len(k) {
				continue
			}
			err := corevalue.StoredInteger(k[c])
			if err == nil {
				continue
			}
			if len(columns) == 1 {
				err = fmt.Errorf("key %d: %w", i, err)
				return err
			}
			err = fmt.Errorf("key %d: column %s: %w", i, columns[c], err)
			return err
		}
	}
	return nil
}
