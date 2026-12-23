package filter

import (
	"errors"
	"fmt"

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

// fieldError is a refusal about one field the request named: its message
// opens with the field's name and Details[quarryerr.DetailField] holds it,
// so the two cannot disagree.
func fieldError(code quarryerr.Code, name, problem string, opts ...quarryerr.ErrorOption) *quarryerr.Error {
	all := append([]quarryerr.ErrorOption{quarryerr.WithField(name)}, opts...)
	parseError := quarryerr.NewError(code, fmt.Sprintf("field '%s': %s", name, problem), all...)
	return parseError
}

// valueMismatch is E2073 for a request value field cannot hold, naming the
// field, caused by cause.
func valueMismatch(field *FieldSchema, cause error) *quarryerr.Error {
	mismatch := fieldError(ECodeValueTypeMismatch, field.ExternalName, cause.Error(), quarryerr.WithCause(cause))
	return mismatch
}
