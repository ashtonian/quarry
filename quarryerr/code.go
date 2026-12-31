package quarryerr

import (
	"maps"
	"slices"
)

// Code identifies a parse error independently of an application error catalog.
// A Code is also an errors.Is target for Error.
type Code string

// String returns the wire code.
func (c Code) String() string {
	s := string(c)
	return s
}

// Error describes the code's category, without occurrence-specific context.
func (c Code) Error() string {
	msg := "[" + string(c) + "] " + c.ErrorMessage()
	return msg
}

// ErrorCode returns the wire code for error introspection.
func (c Code) ErrorCode() string {
	errorCode := string(c)
	return errorCode
}

// The codes, each defined once: filter, patch and quarry name the ones
// their grammars raise, and a limit both grammars enforce has one code.
const (
	CodeQueryTooExpensive      Code = "E2061"
	CodeInvalidArray           Code = "E2062"
	CodeInputTooLarge          Code = "E2063"
	CodeOpNotAllowed           Code = "E2064"
	CodeCursorTooLarge         Code = "E2065"
	CodeTooManyOps             Code = "E2066"
	CodeInvalidListParam       Code = "E2067"
	CodeTestOpSQL              Code = "E2068"
	CodeOpNotSQLCompilable     Code = "E2070"
	CodeUnknownField           Code = "E2071"
	CodeInvalidOperator        Code = "E2072"
	CodeValueTypeMismatch      Code = "E2073"
	CodeDepthExceeded          Code = "E2074"
	CodeInvalidPatchOp         Code = "E2075"
	CodePatchFieldNotFound     Code = "E2076"
	CodePatchValueInvalid      Code = "E2077"
	CodeSchemaNotFound         Code = "E2078"
	CodeSortFieldNotAllowed    Code = "E2079"
	CodeSortFieldLimit         Code = "E2081"
	CodeInvalidCursor          Code = "E2082"
	CodeInvalidRelation        Code = "E2083"
	CodePatchPolicyForbidden   Code = "E2084"
	CodePatchPolicyValue       Code = "E2085"
	CodeInvalidJSON            Code = "E2086"
	CodeInvalidEnumValue       Code = "E2087"
	CodeArrayTooLarge          Code = "E2088"
	CodeMaxConditions          Code = "E2089"
	CodeRequiredMember         Code = "E2090"
	CodeMemberNotWritable      Code = "E2091"
	CodeStoredValueDiffers     Code = "E2092"
	CodeConflict               Code = "E2093"
	CodePreconditionFailed     Code = "E2094"
	CodePreconditionRequired   Code = "E2095"
	CodeTooManyCreateRows      Code = "E2096"
	CodeDuplicateBatchRows     Code = "E2097"
	CodeTooManyRows            Code = "E2098"
	CodeReferenceViolated      Code = "E2099"
	CodeCheckViolated          Code = "E2100"
	CodeNotFound               Code = "E2101"
	CodePreferenceRefused      Code = "E2102"
	CodeConflictTargetUnscoped Code = "E2103"
	CodeConflictTargetFilled   Code = "E2104"
	CodeInvalidGeoCoords       Code = "E2112"
	CodeInvalidDistance        Code = "E2113"
	CodeInvalidGeoPolygon      Code = "E2114"
	CodeGeoNotSupported        Code = "E2115"
	CodeInvalidUUID            Code = "E2116"
	CodeRelationVerbNotAllowed Code = "E2117"
	CodeRelationValueInvalid   Code = "E2118"
	CodeRelationPatchTooLarge  Code = "E2119"
	CodeSchemaEncodingFailed   Code = "E2120"
	CodeSchemaViewFailed       Code = "E2121"
	CodeTenantUnbound          Code = "E2122"
	CodeUnsupportedMediaType   Code = "E2123"
	CodeNotNullViolated        Code = "E2124"
	CodeBodyIncomplete         Code = "E2125"
	CodeRequestCanceled        Code = "E2126"
	CodeDeadlineExceeded       Code = "E2127"
	CodeTransactionAborted     Code = "E2128"
	CodeCommitUnknown          Code = "E2129"
	CodeInternal               Code = "E2130"
	CodeConflictTargetUnusable Code = "E2131"
	CodeBodyTooLarge           Code = "E2136"
	CodeBodyMalformed          Code = "E2137"
	CodeValueOutOfRange        Code = "E2138"
	CodeUnauthenticated        Code = "E2139"
	CodeForbidden              Code = "E2140"
)

// Class is what kind of failure a code is, and so what its receiver does
// about it: Code.Class.
type Class string

const (
	// ClassRequest is a refusal of the request: sent again as it is, it is
	// refused again, unless the rows it met have changed. A request its
	// client did not finish or gave up on is one too.
	ClassRequest Class = "request"
	// ClassServer is a failure no request is to blame for, the server's to
	// look into. It does not say whether sending the request again helps.
	ClassServer Class = "server"
	// ClassRetry is a failure that kept nothing and that the same request
	// may not meet again: send it again.
	ClassRetry Class = "retry"
	// ClassUnknownOutcome is a write that may have been applied: read before
	// sending it again.
	ClassUnknownOutcome Class = "unknown_outcome"
)

// codeEntry is what the catalog holds of a code.
type codeEntry struct {
	class   Class
	message string
}

// catalog is every code's class and default message.
var catalog = map[Code]codeEntry{ //nolint:gochecknoglobals // the catalog, read-only after init
	CodeQueryTooExpensive:      {ClassRequest, "query too expensive"},
	CodeInvalidArray:           {ClassRequest, "invalid array value"},
	CodeInputTooLarge:          {ClassRequest, "input too large"},
	CodeOpNotAllowed:           {ClassRequest, "operation not allowed"},
	CodeCursorTooLarge:         {ClassRequest, "sort value too large to page"},
	CodeTooManyOps:             {ClassRequest, "too many operations"},
	CodeInvalidListParam:       {ClassRequest, "invalid list parameter"},
	CodeTestOpSQL:              {ClassRequest, "test op cannot compile to SQL"},
	CodeOpNotSQLCompilable:     {ClassRequest, "patch operation cannot compile to SQL"},
	CodeUnknownField:           {ClassRequest, "unknown field"},
	CodeInvalidOperator:        {ClassRequest, "invalid operator"},
	CodeValueTypeMismatch:      {ClassRequest, "value type mismatch"},
	CodeDepthExceeded:          {ClassRequest, "depth exceeded"},
	CodeInvalidPatchOp:         {ClassRequest, "invalid patch operation"},
	CodePatchFieldNotFound:     {ClassRequest, "patch field not found"},
	CodePatchValueInvalid:      {ClassRequest, "patch value invalid"},
	CodeSchemaNotFound:         {ClassRequest, "schema not found"},
	CodeSortFieldNotAllowed:    {ClassRequest, "sort field not allowed"},
	CodeSortFieldLimit:         {ClassRequest, "sort field limit exceeded"},
	CodeInvalidCursor:          {ClassRequest, "invalid cursor"},
	CodeInvalidRelation:        {ClassRequest, "invalid relation"},
	CodePatchPolicyForbidden:   {ClassRequest, "patch policy forbidden"},
	CodePatchPolicyValue:       {ClassRequest, "patch policy value violation"},
	CodeInvalidJSON:            {ClassRequest, "invalid JSON"},
	CodeInvalidEnumValue:       {ClassRequest, "invalid enum value"},
	CodeArrayTooLarge:          {ClassRequest, "array too large"},
	CodeMaxConditions:          {ClassRequest, "max conditions exceeded"},
	CodeRequiredMember:         {ClassRequest, "required member missing"},
	CodeMemberNotWritable:      {ClassRequest, "member not writable"},
	CodeStoredValueDiffers:     {ClassRequest, "member differs from the stored value"},
	CodeConflict:               {ClassRequest, "a unique value or the key is held already"},
	CodePreconditionFailed:     {ClassRequest, "precondition failed"},
	CodePreconditionRequired:   {ClassRequest, "precondition required"},
	CodeTooManyCreateRows:      {ClassRequest, "too many rows in a create batch"},
	CodeDuplicateBatchRows:     {ClassRequest, "rows of a batch share a key or unique value"},
	CodeTooManyRows:            {ClassRequest, "the request reaches too many rows"},
	CodeReferenceViolated:      {ClassRequest, "a reference refuses the write"},
	CodeCheckViolated:          {ClassRequest, "a check constraint refuses the row"},
	CodeNotFound:               {ClassRequest, "no row with this key"},
	CodePreferenceRefused:      {ClassRequest, "preference not applied"},
	CodeConflictTargetUnscoped: {ClassRequest, "conflict target not scoped to the tenant"},
	CodeConflictTargetFilled:   {ClassRequest, "conflict target holds a server-filled column"},
	CodeInvalidGeoCoords:       {ClassRequest, "invalid geo coordinates"},
	CodeInvalidDistance:        {ClassRequest, "invalid distance value"},
	CodeInvalidGeoPolygon:      {ClassRequest, "invalid geo polygon"},
	CodeGeoNotSupported:        {ClassRequest, "geo operator not supported by dialect"},
	CodeInvalidUUID:            {ClassRequest, "invalid UUID"},
	CodeRelationVerbNotAllowed: {ClassRequest, "patch verb not allowed on relation field"},
	CodeRelationValueInvalid:   {ClassRequest, "relation patch value must be array"},
	CodeRelationPatchTooLarge:  {ClassRequest, "relation patch values exceed maximum"},
	CodeSchemaEncodingFailed:   {ClassServer, "schema encoding failed"},
	CodeSchemaViewFailed:       {ClassServer, "schema view failed"},
	CodeTenantUnbound:          {ClassServer, "tenant scope unbound"},
	CodeUnsupportedMediaType:   {ClassRequest, "unsupported media type"},
	CodeNotNullViolated:        {ClassRequest, "a member that takes no null has no value"},
	CodeValueOutOfRange:        {ClassRequest, "a value its column cannot hold"},
	CodeBodyIncomplete:         {ClassRequest, "the request body was not received whole"},
	CodeRequestCanceled:        {ClassRequest, "the request was cancelled before it finished"},
	CodeDeadlineExceeded:       {ClassServer, "the request did not finish within its deadline"},
	CodeTransactionAborted:     {ClassRetry, "the database aborted the transaction, which kept nothing; send the request again"},
	CodeCommitUnknown:          {ClassUnknownOutcome, "the commit's outcome is unknown: what the request wrote may have been applied, so read before sending a write again"},
	CodeInternal:               {ClassServer, "internal error"},
	CodeConflictTargetUnusable: {ClassRequest, "the database resolves no conflict on the conflict target"},
	CodeBodyTooLarge:           {ClassRequest, "the request body is over its limit"},
	CodeBodyMalformed:          {ClassRequest, "the request body does not parse in its media type"},
	CodeUnauthenticated:        {ClassRequest, "the request is not authenticated"},
	CodeForbidden:              {ClassRequest, "the request is not allowed"},
}

// Codes returns every code of the catalog in order. A code's HTTP status is
// the HTTP contract's (quarry/exchange's Status).
func Codes() []Code {
	codes := slices.Sorted(maps.Keys(catalog))
	return codes
}

// ErrorMessage returns the code's default message, or empty for an unknown code.
func (c Code) ErrorMessage() string {
	errorMessage := catalog[c].message
	return errorMessage
}

// Class returns what kind of failure the code is, or empty for an unknown
// code. exchange.Status agrees with it: a ClassRequest code answers 4xx, and
// every other 5xx.
func (c Code) Class() Class {
	class := catalog[c].class
	return class
}

// IsErrorUserFacing reports whether the category's message is safe to disclose.
func (c Code) IsErrorUserFacing() bool {
	isErrorUserFacing := c.ErrorMessage() != ""
	return isErrorUserFacing
}
