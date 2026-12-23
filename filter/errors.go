package filter

import (
	"errors"

	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/quarryerr"
)

// Error codes for filter and list operations.
const (
	ECodeQueryTooExpensive = quarryerr.CodeQueryTooExpensive
	ECodeInvalidArray      = quarryerr.CodeInvalidArray
	ECodeInputTooLarge     = quarryerr.CodeInputTooLarge
	ECodeCursorTooLarge    = quarryerr.CodeCursorTooLarge

	ECodeUnknownField        = quarryerr.CodeUnknownField
	ECodeInvalidOperator     = quarryerr.CodeInvalidOperator
	ECodeValueTypeMismatch   = quarryerr.CodeValueTypeMismatch
	ECodeDepthExceeded       = quarryerr.CodeDepthExceeded
	ECodeSortFieldNotAllowed = quarryerr.CodeSortFieldNotAllowed
	ECodeSortFieldLimit      = quarryerr.CodeSortFieldLimit
	ECodeInvalidCursor       = quarryerr.CodeInvalidCursor
	ECodeInvalidRelation     = quarryerr.CodeInvalidRelation
	ECodeInvalidJSON         = quarryerr.CodeInvalidJSON
	ECodeInvalidEnumValue    = quarryerr.CodeInvalidEnumValue
	ECodeArrayTooLarge       = quarryerr.CodeArrayTooLarge
	ECodeMaxConditions       = quarryerr.CodeMaxConditions

	// Geo-spatial error codes.
	ECodeInvalidGeoCoords  = quarryerr.CodeInvalidGeoCoords
	ECodeInvalidDistance   = quarryerr.CodeInvalidDistance
	ECodeInvalidGeoPolygon = quarryerr.CodeInvalidGeoPolygon
	ECodeGeoNotSupported   = quarryerr.CodeGeoNotSupported

	// malformed UUID at the filter boundary returns 400 instead
	// of zero rows.
	ECodeInvalidUUID = quarryerr.CodeInvalidUUID

	// ECodeInvalidListParam is a list request parameter that is malformed or
	// that the resource cannot honor: a page size that is not a positive
	// integer, a boolean flag that is not a boolean, search on a resource
	// without search fields, a parameter given twice, or a query string that
	// does not decode.
	ECodeInvalidListParam = quarryerr.CodeInvalidListParam
)

// Codes returns the codes defined by this package.
func Codes() []quarryerr.Code {
	codes := []quarryerr.Code{
		ECodeQueryTooExpensive, ECodeInvalidArray, ECodeInputTooLarge, ECodeCursorTooLarge,
		ECodeUnknownField, ECodeInvalidOperator, ECodeValueTypeMismatch,
		ECodeDepthExceeded, ECodeSortFieldNotAllowed,
		ECodeSortFieldLimit, ECodeInvalidCursor,
		ECodeInvalidRelation, ECodeInvalidJSON, ECodeInvalidEnumValue,
		ECodeArrayTooLarge, ECodeMaxConditions,
		ECodeInvalidGeoCoords, ECodeInvalidDistance, ECodeInvalidGeoPolygon, ECodeGeoNotSupported,
		ECodeInvalidUUID, ECodeInvalidListParam,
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
