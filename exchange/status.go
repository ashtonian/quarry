package exchange

import (
	"github.com/ashtonian/quarry/quarryerr"
)

// statuses is each code's HTTP status, by the code's text. core keeps
// each code's message, the catalog; its status is the HTTP contract's.
var statuses = map[string]int{ //nolint:gochecknoglobals // the status table, read-only after init
	"E2061": 422, // query too expensive
	"E2062": 422, // invalid array value
	"E2063": 422, // input too large
	"E2064": 422, // operation not allowed
	"E2065": 422, // sort value too large to page
	"E2066": 422, // too many operations
	"E2067": 422, // invalid list parameter
	"E2068": 422, // test op cannot compile to SQL
	"E2070": 422, // patch operation cannot compile to SQL
	"E2071": 422, // unknown field
	"E2072": 422, // invalid operator
	"E2073": 422, // value type mismatch
	"E2074": 422, // depth exceeded
	"E2075": 422, // invalid patch operation
	"E2076": 422, // patch field not found
	"E2077": 422, // patch value invalid
	"E2078": 404, // schema not found
	"E2079": 422, // sort field not allowed
	"E2081": 422, // sort field limit exceeded
	"E2082": 422, // invalid cursor
	"E2083": 422, // invalid relation
	"E2084": 422, // patch policy forbidden
	"E2085": 422, // patch policy value violation
	"E2086": 422, // invalid JSON
	"E2087": 422, // invalid enum value
	"E2088": 422, // array too large
	"E2089": 422, // max conditions exceeded
	"E2090": 422, // required member missing
	"E2091": 422, // member not writable
	"E2092": 409, // member differs from the stored value
	"E2093": 409, // a unique value or the key is held already
	"E2094": 412, // precondition failed
	"E2095": 428, // precondition required
	"E2096": 422, // too many rows in a create batch
	"E2097": 422, // rows of a batch share a key or unique value
	"E2098": 422, // the request reaches too many rows
	"E2099": 409, // a reference refuses the write
	"E2100": 422, // a check constraint refuses the row
	"E2101": 404, // no row with this key
	"E2102": 400, // preference not applied
	"E2103": 422, // the conflict target does not hold the tenant column
	"E2104": 422, // the conflict target holds a column the server or the database fills
	"E2112": 400, // invalid geo coordinates
	"E2113": 400, // invalid distance value
	"E2114": 400, // invalid geo polygon
	"E2115": 400, // geo operator not supported by dialect
	"E2116": 400, // invalid UUID
	"E2117": 422, // patch verb not allowed on relation field
	"E2118": 422, // relation patch value must be array
	"E2119": 422, // relation patch values exceed maximum
	"E2120": 500, // schema encoding failed
	"E2121": 500, // schema view failed
	"E2122": 500, // tenant scope unbound
	"E2123": 415, // unsupported media type
	"E2124": 422, // a member that takes no null has no value
	"E2125": 400, // the request body was not received whole
	"E2126": 499, // the request was cancelled before it finished
	"E2127": 504, // the request did not finish within its deadline
	"E2128": 503, // the database aborted the transaction, which kept nothing; send the request again
	"E2129": 500, // the commit's outcome is unknown: what the request wrote may have been applied, so read before sending a write again
	"E2130": 500, // internal error
	"E2131": 422, // the database resolves no conflict on the conflict target
	"E2136": 413, // the request body is over its limit
	"E2137": 400, // the request body does not parse in its media type
	"E2138": 422, // a value its column cannot hold
	"E2139": 401, // the request is not authenticated
	"E2140": 403, // the request is not allowed
}

// statusUnprocessable is the status of a code the table does not hold.
const statusUnprocessable = 422

// Status is the HTTP status a code is answered with: one per code, by one
// rule, which docs/reference/error-codes.md states for a client.
//
//   - A refusal HTTP has a status for is answered with it: 401 for a request
//     that is not authenticated and 403 for one its principal may not make,
//     404 for a schema
//     the registry lacks or a row the scope does not reach, 409 for a write
//     the stored rows refuse (a held member, a unique value, a reference),
//     412 for a precondition that fails and 428 for a required one missing,
//     413 for a body over its limit, 415 for a body in a media type the
//     route does not read.
//   - 400 is a request that does not read as what it is sent as: a body not
//     received whole or not parsing in its media type, or a value that is no
//     UUID, coordinate, distance or polygon. A geo operator the database has
//     none of, and a preference refused under handling=strict, are 400 too.
//   - 422 is every other refusal, a request that was read and that the
//     resource's grammar, declaration or limits refuse. What a URL carries
//     is held to it: a filter over its limit or that is not JSON is 422, as
//     a request's 413 and 400 are for its body. A code quarry does not
//     define is 422.
//   - A failure no request is to blame for (Failure) is 499, 500, 503 or
//     504, but for a body not received whole.
//
// Problem and Failure answer through it.
func Status(code quarryerr.Code) int {
	status, ok := statuses[code.String()]
	if !ok {
		return statusUnprocessable
	}
	return status
}
