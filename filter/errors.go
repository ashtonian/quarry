package filter

import (
	"errors"

	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/quarryerr"
)

// Codes returns the codes of filter and list operations.
func Codes() []quarryerr.Code {
	codes := []quarryerr.Code{
		quarryerr.CodeQueryTooExpensive, quarryerr.CodeInvalidArray, quarryerr.CodeInputTooLarge, quarryerr.CodeCursorTooLarge,
		quarryerr.CodeUnknownField, quarryerr.CodeInvalidOperator, quarryerr.CodeValueTypeMismatch,
		quarryerr.CodeDepthExceeded, quarryerr.CodeSortFieldNotAllowed,
		quarryerr.CodeSortFieldLimit, quarryerr.CodeInvalidCursor,
		quarryerr.CodeInvalidRelation, quarryerr.CodeInvalidJSON, quarryerr.CodeInvalidEnumValue,
		quarryerr.CodeArrayTooLarge, quarryerr.CodeMaxConditions,
		quarryerr.CodeInvalidGeoCoords, quarryerr.CodeInvalidDistance, quarryerr.CodeInvalidGeoPolygon, quarryerr.CodeGeoNotSupported,
		quarryerr.CodeInvalidUUID, quarryerr.CodeInvalidListParam,
	}
	return codes
}

// ErrUnsupportedDialect is what application SQL, such as a computed column's
// expression, returns for a dialect it has no rendering for.
var ErrUnsupportedDialect = errors.New("unsupported SQL dialect")

// ErrRelationUnresolvable is a relation the server declared or wired so that
// it cannot be evaluated: no target resource, or no key field there, for a
// relation that needs one; a declaration that does not check; a
// policy-scoped relation without a target schema; or a relation predicate
// given to filtermem.Evaluate, which only SQL evaluates. It is the server's
// fault, never the request's.
var ErrRelationUnresolvable = filterbase.ErrRelationUnresolvable
