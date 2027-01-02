package patch

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/pairkeys"
	"github.com/ashtonian/quarry/internal/patchplan"
	"github.com/ashtonian/quarry/quarryerr"
)

// RelationVerb identifies how a relation patch op modifies junction
// membership. The wire-level op name (PatchOpReplace etc.)
// maps 1:1 to a verb at parse time.
type RelationVerb string

const (
	// RelationVerbReplace is full-diff: the relation becomes exactly the
	// supplied set. Implemented as a junction DELETE for rows whose
	// target is not in the new set, followed by an INSERT … ON CONFLICT
	// DO NOTHING for the supplied targets.
	RelationVerbReplace RelationVerb = "replace"
	// RelationVerbAdd unions the supplied targets into the existing set
	// (junction INSERT … ON CONFLICT DO NOTHING).
	RelationVerbAdd RelationVerb = "add"
	// RelationVerbRemove subtracts the supplied targets from the set
	// (junction DELETE WHERE target IN (…)).
	RelationVerbRemove RelationVerb = "remove"
)

// RelationPatchOp is a parsed junction-membership change extracted from
// a JSON Patch document. The repository decorator binds these to the
// owner PKs returned by the owner UPDATE and emits the junction SQL
// inside the same transaction.
type RelationPatchOp struct {
	// Field is the filter-API field name that the patch path resolved
	// to (e.g. "tags" for path "/tags"). Used for error messages and
	// audit logs.
	Field string

	// Schema is the junction descriptor (junction table, source/target
	// columns, optional tenant column).
	Schema *core.RelationSchema

	// Verb is the membership change verb derived from the wire op.
	Verb RelationVerb

	// Values is the list of target IDs the verb applies to: a value per
	// key of a one-column target key, a core.Key per key of a longer one.
	// Empty is valid for RelationVerbReplace (clears the relation) but not
	// for add / remove.
	Values []any
}

// RelationPairs are the pairs a create writes of one relation: each owner,
// a created row's key as its table holds it, with its own targets, values
// as RelationPatchOp.Values holds them.
type RelationPairs struct {
	Field  string
	Schema *core.RelationSchema
	// Owners are the owners' keys and Targets each owner's targets, by
	// position: Targets[i] are Owners[i]'s.
	Owners  []core.Key
	Targets [][]any
}

// buildRelationPatchOp turns a parsed relation op into a RelationPatchOp.
// The parser decided its value: a list of keys, at least one for an add or
// remove (relationValue).
func buildRelationPatchOp(op *PatchOperation) (RelationPatchOp, error) {
	verb, err := relationVerbFromOp(op.Op)
	if err != nil {
		err = quarryerr.NewError(quarryerr.CodeRelationVerbNotAllowed, fmt.Sprintf("op %q not allowed on relation path %q", op.Op, op.Path),
			quarryerr.WithPath(op.Path))
		return RelationPatchOp{}, err
	}
	change, err := relationChange(strings.TrimPrefix(op.Path, "/"), op.Schema.Relation, verb, op.Value)
	return change, err
}

// relationChange is verb with value, a list of keys, on the relation of
// field, whose path is field below the root. A key no store holds
// (corevalue.ErrIntegerBeyondStorage) is the request's E2077 naming that
// path, on every provider before any pair changes.
func relationChange(field string, relation *core.RelationSchema, verb RelationVerb, value any) (RelationPatchOp, error) {
	values, _ := corevalue.AnySlice(value)
	change := RelationPatchOp{Field: field, Schema: relation, Verb: verb, Values: values}
	err := change.checkStored()
	if errors.Is(err, corevalue.ErrIntegerBeyondStorage) {
		err = patchplan.StorageError("/"+field, err)
		return RelationPatchOp{}, err
	}
	if err != nil {
		return RelationPatchOp{}, err
	}
	return change, nil
}

func relationVerbFromOp(op PatchOp) (RelationVerb, error) {
	switch op {
	case PatchOpReplace:
		return RelationVerbReplace, nil
	case PatchOpAdd:
		return RelationVerbAdd, nil
	case PatchOpRemove:
		return RelationVerbRemove, nil
	default:
		err := fmt.Errorf("op %q has no relation-verb mapping", op)
		return "", err
	}
}

// checkStored refuses op's values naming a target by an integer no store
// holds (pairkeys.CheckStored), as the values are given, before any store reads
// them.
func (op RelationPatchOp) checkStored() error {
	columns, types := pairkeys.NamedColumns(op.Schema)
	keys, err := pairkeys.OfValues(op.Values, columns)
	if err != nil {
		err = fmt.Errorf("relation %s: values: %w", op.Field, err)
		return err
	}
	err = pairkeys.CheckStored(keys, columns, types)
	return err
}
