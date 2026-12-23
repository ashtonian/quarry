package filterbase

import (
	"errors"
	"fmt"

	"github.com/ashtonian/quarry/quarryerr"
)

// FieldError is a refusal about one field the request named: its message
// opens with the field's name and Details[quarryerr.DetailField] holds it,
// so the two cannot disagree.
func FieldError(code quarryerr.Code, name, problem string, opts ...quarryerr.ErrorOption) *quarryerr.Error {
	all := append([]quarryerr.ErrorOption{quarryerr.WithField(name)}, opts...)
	parseError := quarryerr.NewError(code, fmt.Sprintf("field '%s': %s", name, problem), all...)
	return parseError
}

// ValueMismatch is E2073 for a request value the field named name cannot
// hold, caused by cause.
func ValueMismatch(name string, cause error) *quarryerr.Error {
	mismatch := FieldError(quarryerr.CodeValueTypeMismatch, name, cause.Error(), quarryerr.WithCause(cause))
	return mismatch
}

// InvalidLookup is a membership lookup that cannot be built or answered.
// Only a policy declares one, so it is the server's fault.
func InvalidLookup(msg string) error {
	err := fmt.Errorf("%w: %s", ErrPolicyInvalid, msg)
	return err
}

// ErrPolicyInvalid is filter.ErrPolicyInvalid, declared here for
// InvalidLookup to wrap.
var ErrPolicyInvalid = errors.New("filter: invalid policy constraint")

// ErrRelationUnresolvable is filter.ErrRelationUnresolvable, declared here
// for UnresolvableRelation to wrap.
var ErrRelationUnresolvable = errors.New("filter: a relation is declared or wired so that it cannot be evaluated")

// UnresolvableRelation is ErrRelationUnresolvable for the relation named
// name, saying why.
func UnresolvableRelation(name, why string) error {
	err := fmt.Errorf("relation %s %s: %w", name, why, ErrRelationUnresolvable)
	return err
}

// InvalidRelation is the request's fault on the relation named name: an
// operator it chose that the relation cannot take.
func InvalidRelation(name, msg string) error {
	err := quarryerr.NewError(quarryerr.CodeInvalidRelation, fmt.Sprintf("relation '%s' %s", name, msg),
		quarryerr.WithField(name))
	return err
}
