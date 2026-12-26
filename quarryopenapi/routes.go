package quarryopenapi

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// routeKind is what a route of exchange's table serves: its operation,
// and whether it names one row, a batch or the collection.
type routeKind int

const (
	kindList routeKind = iota + 1
	kindQuery
	kindHTTPQuery
	kindGet
	kindCreate
	kindReplace
	kindUpdateOne
	kindUpdateMany
	kindDeleteOne
	kindDeleteMany
	kindRestore
	kindSchema
	kindSchemas
)

// The routes' paths below their mount, as exchange routes them.
const (
	pathQuery   = "query"
	pathRestore = "/restore"
	pathSchema  = "schemas/{resource}"
	pathSchemas = "schemas"
)

// resourceKind is the kind of route, one of exchange.Routes' table.
func resourceKind(route exchange.Route) (routeKind, error) {
	item := len(route.Params) > 0
	switch {
	case route.Operation == quarry.OperationList && route.Method == "GET" && route.Path == "":
		return kindList, nil
	case route.Operation == quarry.OperationList && route.Method == "QUERY" && route.Path == "":
		return kindHTTPQuery, nil
	case route.Operation == quarry.OperationList && route.Method == "POST" && route.Path == pathQuery:
		return kindQuery, nil
	case route.Operation == quarry.OperationGet && route.Method == "GET" && item:
		return kindGet, nil
	case route.Operation == quarry.OperationCreate && route.Method == "POST" && route.Path == "":
		return kindCreate, nil
	case route.Operation == quarry.OperationReplace && route.Method == "PUT" && item:
		return kindReplace, nil
	case route.Operation == quarry.OperationUpdate && route.Method == "PATCH" && item:
		return kindUpdateOne, nil
	case route.Operation == quarry.OperationUpdate && route.Method == "PATCH" && route.Path == "":
		return kindUpdateMany, nil
	case route.Operation == quarry.OperationDelete && route.Method == "DELETE" && item:
		return kindDeleteOne, nil
	case route.Operation == quarry.OperationDelete && route.Method == "DELETE" && route.Path == "":
		return kindDeleteMany, nil
	case route.Operation == quarry.OperationRestore && route.Method == "POST" && item && strings.HasSuffix(route.Path, pathRestore):
		return kindRestore, nil
	}
	err := fmt.Errorf("%s %q (%s) is no route of exchange.Routes' table", route.Method, route.Path, route.Operation)
	return 0, err
}

// schemaKind is the kind of route, one of exchange.SchemaRoutes'.
func schemaKind(route exchange.Route) (routeKind, error) {
	switch {
	case route.Method == "GET" && route.Path == pathSchema:
		return kindSchema, nil
	case route.Method == "GET" && route.Path == pathSchemas:
		return kindSchemas, nil
	}
	err := fmt.Errorf("%s %q is no route of exchange.SchemaRoutes", route.Method, route.Path)
	return 0, err
}

// verb names what a route of kind does, as its operation's ID begins.
func (k routeKind) verb() string {
	verbs := map[routeKind]string{
		kindList: "list", kindQuery: "query", kindHTTPQuery: "httpQuery", kindGet: "get", kindCreate: "create", kindReplace: "replace",
		kindUpdateOne: "update", kindUpdateMany: "updateMany", kindDeleteOne: "delete", kindDeleteMany: "deleteMany",
		kindRestore: "restore", kindSchema: "getSchema", kindSchemas: "listSchemas",
	}
	verb := verbs[k]
	return verb
}

// operationID names an operation of kind on the resource whose components
// are named name: listProduct, updateManyProduct.
func (k routeKind) operationID(name string) string {
	id := k.verb() + name
	return id
}

// writes reports whether a route of kind writes, so applies Prefer's
// return preference.
func (k routeKind) writes() bool {
	switch k {
	case kindCreate, kindReplace, kindUpdateOne, kindUpdateMany, kindDeleteOne, kindDeleteMany, kindRestore:
		return true
	}
	return false
}

// readsBody reports whether a route of kind reads a request body, so
// refuses one in a media type it does not read.
func (k routeKind) readsBody() bool {
	switch k {
	case kindQuery, kindHTTPQuery, kindCreate, kindReplace, kindUpdateOne, kindUpdateMany:
		return true
	}
	return false
}

// codes are the codes a route of kind answers besides success, each
// answered with its status (exchange.Status). requires is the route's
// RequiresPrecondition.
func (k routeKind) codes(requires bool) []quarryerr.Code {
	// Every route reads Prefer, refusing what handling=strict names and it
	// cannot apply.
	codes := []quarryerr.Code{quarryerr.CodePreferenceRefused}
	if k == kindSchemas {
		codes = append(codes, quarryerr.CodeSchemaEncodingFailed, quarryerr.CodeSchemaViewFailed)
		sorted := sortedCodes(codes)
		return sorted
	}
	// Every other refuses a malformed precondition, and a resource's a
	// parameter it does not read.
	codes = append(codes, quarryerr.CodeInvalidListParam, quarryerr.CodePreconditionFailed)
	if k == kindSchema {
		codes = append(codes, quarryerr.CodeSchemaNotFound, quarryerr.CodeSchemaEncodingFailed, quarryerr.CodeSchemaViewFailed)
		sorted := sortedCodes(codes)
		return sorted
	}
	// A resource's route reaches its rows through the request's scope,
	// and a tenant on a resource that holds none is the server's failure.
	codes = append(codes, quarryerr.CodeTenantUnbound)
	// The database refuses a write that a unique value, a reference or a
	// check constraint refuses, and one that leaves a member without a
	// value where its column takes no NULL.
	written := []quarryerr.Code{quarryerr.CodeConflict, quarryerr.CodeReferenceViolated, quarryerr.CodeCheckViolated, quarryerr.CodeNotNullViolated}
	switch k {
	case kindList, kindQuery, kindHTTPQuery:
		codes = append(codes, filter.Codes()...)
	case kindGet:
		codes = append(codes, quarryerr.CodeNotFound, quarryerr.CodeUnknownField, quarryerr.CodeInvalidRelation)
	case kindCreate:
		// A create's document nests no deeper than a merge patch may.
		codes = append(codes, documentCodes()...)
		codes = append(codes, written...)
		codes = append(codes, quarryerr.CodeDepthExceeded, quarryerr.CodeRequiredMember, quarryerr.CodeMemberNotWritable, quarryerr.CodeTooManyCreateRows,
			quarryerr.CodeDuplicateBatchRows, quarryerr.CodeConflictTargetUnscoped, quarryerr.CodeConflictTargetFilled)
	case kindReplace:
		// A null member that would clear a stored value its operations
		// allow no remove of is E2064.
		codes = append(codes, documentCodes()...)
		codes = append(codes, written...)
		codes = append(codes, quarryerr.CodeOpNotAllowed, quarryerr.CodeNotFound, quarryerr.CodeRequiredMember, quarryerr.CodeMemberNotWritable, quarryerr.CodeStoredValueDiffers)
	case kindUpdateOne:
		codes = append(codes, patch.Codes()...)
		codes = append(codes, written...)
		codes = append(codes, quarryerr.CodeNotFound)
	case kindUpdateMany:
		codes = append(codes, patch.Codes()...)
		codes = append(codes, written...)
		codes = append(codes, quarryerr.CodeTooManyRows)
	case kindDeleteOne:
		codes = append(codes, quarryerr.CodeNotFound, quarryerr.CodeReferenceViolated)
	case kindDeleteMany:
		codes = append(codes, quarryerr.CodeTooManyRows, quarryerr.CodeReferenceViolated)
	case kindRestore:
		codes = append(codes, quarryerr.CodeNotFound, quarryerr.CodeConflict, quarryerr.CodeCheckViolated)
	}
	if k.readsBody() {
		codes = append(codes, quarryerr.CodeUnsupportedMediaType, quarryerr.CodeBodyTooLarge, quarryerr.CodeBodyMalformed)
	}
	if requires {
		codes = append(codes, k.unnamedState())
	}
	sorted := sortedCodes(codes)
	return sorted
}

// unnamedState is the code a route of kind that requires a precondition
// refuses the write of a row whose state the request does not name with:
// an item route takes the If-Match it lacks, and a collection's takes none.
func (k routeKind) unnamedState() quarryerr.Code {
	switch k {
	case kindCreate, kindUpdateMany, kindDeleteMany:
		return quarryerr.CodeUnguardedWrite
	}
	return quarryerr.CodePreconditionRequired
}

// failures are the codes a route of kind answers for a failure no request
// is to blame for, each with its status (exchange.Status). They stand
// beside its refusals (codes): a route answers those itself, and these are
// the binding's answer to an error the route returns (exchange.Failure).
func (k routeKind) failures() []quarryerr.Code {
	failures := []quarryerr.Code{quarryerr.CodeInternal}
	if k == kindSchema || k == kindSchemas {
		return failures
	}
	// A resource's route waits on the database under the request's
	// context, and any statement of its transaction, or its COMMIT, may be
	// the one the database aborts or leaves unanswered.
	failures = append(failures, quarryerr.CodeRequestCanceled, quarryerr.CodeDeadlineExceeded, quarryerr.CodeTransactionAborted, quarryerr.CodeCommitUnknown)
	if k.readsBody() {
		failures = append(failures, quarryerr.CodeBodyIncomplete)
	}
	sorted := sortedCodes(failures)
	return sorted
}

// documentCodes are what a document written whole raises, a create's or a
// replace's: each member is written by replace, so neither a JSON Patch's
// own refusals (an operation it does not know, a test or a move no SQL
// expresses, a verb no relation takes) nor the bound on a patch's
// operations applies.
func documentCodes() []quarryerr.Code {
	codes := []quarryerr.Code{
		quarryerr.CodeInvalidJSON, quarryerr.CodePatchFieldNotFound, quarryerr.CodePatchValueInvalid,
		quarryerr.CodePatchPolicyForbidden, quarryerr.CodePatchPolicyValue, quarryerr.CodeRelationValueInvalid, quarryerr.CodeRelationPatchTooLarge,
	}
	return codes
}

// sortedCodes are codes in order, each once.
func sortedCodes(codes []quarryerr.Code) []quarryerr.Code {
	slices.Sort(codes)
	unique := slices.Compact(codes)
	return unique
}
