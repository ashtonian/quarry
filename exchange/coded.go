package exchange

import (
	"errors"
	"fmt"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/quarryerr"
)

// Coded returns err as the coded error a client is answered with, and
// whether it has one: a *quarryerr.Error anywhere in its chain as it is;
// quarry.ErrNotFound and quarry.ErrNoSuchKey as E2101; a
// *quarryerr.ConstraintError as E2093 for the key or a unique constraint, E2099
// for a reference, E2100 for a check and E2124 for a member whose column
// takes no NULL; quarry.ErrTooManyRows as E2098;
// quarry.ErrTenantUnbound as E2122, the server's failure, with the catalog
// message alone. Every transport answers the same code for the same refusal
// through it. Any other error, an application's own among them, is not
// coded.
//
// A coded error discloses no more than the request names. E2101 is the
// same for a key no row has, a row outside the scope and text no key
// column holds. E2093 names the constraint (details.constraint) or the key
// (details.key), and E2099 the foreign key where the database names it
// (details.constraint); a check constraint is left unnamed, since its name may
// describe a rule the schema keeps to itself. E2093, E2099, E2124, of a column
// that takes no NULL, and E2138, of one that cannot hold the value written,
// name the members the write's body gives the refused values by
// (details.members, and Field and Path for one) and, in a batch, the row
// (Index). A column no body of the write fills (no ConstraintError.Members) is
// the server's to fill, so its NULL or its value out of range is not
// coded. The coded error wraps
// err, so errors.Is and errors.As still find the store's error under it.
func Coded(err error) (*quarryerr.Error, bool) {
	pe, ok := errors.AsType[*quarryerr.Error](err)
	if ok {
		return pe, true
	}
	ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
	if ok {
		coded, known := constraintCoded(ce, err)
		return coded, known
	}
	switch {
	case errors.Is(err, quarry.ErrNotFound), errors.Is(err, quarry.ErrNoSuchKey):
		coded := quarryerr.NewError(quarryerr.CodeNotFound, "the scope reaches no row with this key", quarryerr.WithCause(err))
		return coded, true
	case errors.Is(err, quarry.ErrTooManyRows):
		coded := quarryerr.NewError(quarryerr.CodeTooManyRows, "the request reaches more rows than one request may", quarryerr.WithCause(err))
		return coded, true
	case errors.Is(err, quarry.ErrTenantUnbound):
		coded := quarryerr.NewError(quarryerr.CodeTenantUnbound, quarryerr.CodeTenantUnbound.ErrorMessage(), quarryerr.WithCause(err))
		return coded, true
	}
	return nil, false
}

// constraintCoded is the coded error of ce, a violation err carries, and
// whether ce is of a kind a code answers.
func constraintCoded(ce *quarryerr.ConstraintError, err error) (*quarryerr.Error, bool) {
	opts := []quarryerr.ErrorOption{quarryerr.WithCause(err)}
	switch {
	case ce.Key:
		opts = append(opts, quarryerr.WithDetail("key", true))
		opts = append(opts, givenBy(ce)...)
		coded := quarryerr.NewError(quarryerr.CodeConflict, "a row with this key exists already", opts...)
		return coded, true
	case ce.Kind == quarryerr.ConstraintUnique:
		opts = append(opts, named(ce)...)
		opts = append(opts, givenBy(ce)...)
		coded := quarryerr.NewError(quarryerr.CodeConflict, "a unique constraint holds the value already", opts...)
		return coded, true
	case ce.Kind == quarryerr.ConstraintReference:
		opts = append(opts, named(ce)...)
		opts = append(opts, givenBy(ce)...)
		coded := quarryerr.NewError(quarryerr.CodeReferenceViolated, "a reference refuses the write", opts...)
		return coded, true
	case ce.Kind == quarryerr.ConstraintCheck:
		coded := quarryerr.NewError(quarryerr.CodeCheckViolated, "a check constraint refuses the row", opts...)
		return coded, true
	case ce.Kind == quarryerr.ConstraintNotNull && len(ce.Members) > 0:
		opts = append(opts, givenBy(ce)...)
		coded := quarryerr.NewError(quarryerr.CodeNotNullViolated, fmt.Sprintf("member %q takes no null, and the write gives it no value", ce.Members[0]), opts...)
		return coded, true
	case ce.Kind == quarryerr.ConstraintRange && len(ce.Members) > 0:
		opts = append(opts, givenBy(ce)...)
		message := "the write gives a column a value it cannot hold"
		if len(ce.Members) == 1 {
			message = fmt.Sprintf("member %q gives a value its column cannot hold", ce.Members[0])
		}
		coded := quarryerr.NewError(quarryerr.CodeValueOutOfRange, message, opts...)
		return coded, true
	}
	return nil, false
}

// named are the options that name ce's constraint, none where the database
// gives it no name.
func named(ce *quarryerr.ConstraintError) []quarryerr.ErrorOption {
	if ce.Constraint == "" {
		return nil
	}
	name := []quarryerr.ErrorOption{quarryerr.WithDetail(quarryerr.DetailConstraint, ce.Constraint)}
	return name
}

// givenBy are the options that name what gave ce's refused value: its
// members, one of them as the error's field too, and its row in a batch.
func givenBy(ce *quarryerr.ConstraintError) []quarryerr.ErrorOption {
	var opts []quarryerr.ErrorOption
	if len(ce.Members) > 0 {
		opts = append(opts, quarryerr.WithDetail(quarryerr.DetailMembers, ce.Members))
	}
	if len(ce.Members) == 1 {
		opts = append(opts, quarryerr.WithPath(core.FormatPointer(ce.Members[0])), quarryerr.WithField(ce.Members[0]))
	}
	if ce.Index >= 0 {
		opts = append(opts, quarryerr.WithIndex(ce.Index))
	}
	return opts
}
