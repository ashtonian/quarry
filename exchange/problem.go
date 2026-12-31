package exchange

import (
	"errors"
	"fmt"
	"slices"

	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/quarryerr"
)

// ErrPrecondition matches a write refused because the row's state is not
// the one If-Match names, or not the one the write expects (quarry.Expect,
// quarry.ExpectVersion): E2094, nothing written. E2095 (a required If-Match
// left out) and E2102 (a preference refused under handling=strict) are the
// contract's own codes: the routes raise them, and no store verb does.
var ErrPrecondition error = quarryerr.CodePreconditionFailed

// preconditionFailed is the E2094 of a request whose If-Match or
// If-None-Match does not hold for the target's state.
func preconditionFailed(opts ...quarryerr.ErrorOption) *quarryerr.Error {
	err := quarryerr.NewError(quarryerr.CodePreconditionFailed, "a precondition the request names does not hold for the target's state", opts...)
	return err
}

// preconditionRequired is the E2095 of a one-row write without If-Match
// on routes that require one.
func preconditionRequired() *quarryerr.Error {
	err := quarryerr.NewError(quarryerr.CodePreconditionRequired, "this write needs If-Match naming the row's ETag", quarryerr.WithDetail("header", "If-Match"))
	return err
}

// anyStateRequired is the E2095 of write, one that names no one row's state,
// without If-Match on routes that require one: route is the item route that
// takes a row's ETag.
func anyStateRequired(write, route string) *quarryerr.Error {
	message := fmt.Sprintf("%s needs If-Match: * to write its rows whatever their state; to write a row only in the state you read, send it to %s with its ETag in If-Match", write, route)
	err := quarryerr.NewError(quarryerr.CodePreconditionRequired, message, quarryerr.WithDetail("header", "If-Match"), quarryerr.WithDetail("route", route))
	return err
}

// Problem answers err when quarry codes it (Coded): every store
// refusal, a parse error, a refused precondition or preference, as the
// code's status (Status) and the problem body (client.Error), with nil.
// An E2123 sends the media types its details name (quarryerr.DetailAccept) as
// Header.Accepted; set its Method to the request's to send Accept-Patch or
// Accept-Post beside Accept, as the routes do. An Unauthenticated error
// sends its challenge as Header.WWWAuthenticate. A
// coded server failure, whose status is 500 (E2122, a tenant on a
// resource that declares no tenancy), is answered too, and err comes back
// beside the answer for the caller to report, as a route's Serve returns
// it. Any other error, an application's own or a failure no request is to
// blame for, comes back as it is with an empty Response, for the
// application to answer; a nil err is ErrNoError, since there is nothing
// to answer. A Response with a zero Status is no answer.
func Problem(err error) (Response, error) {
	res, err := problemFor(ResponseHeader{}, err)
	return res, err
}

// ErrNoError is Problem asked to answer a nil error.
var ErrNoError = errors.New("exchange: Problem of a nil error")

// problemFor is Problem's answer sent with h.
func problemFor(h ResponseHeader, err error) (Response, error) {
	if err == nil {
		return Response{}, ErrNoError
	}
	pe, ok := Coded(err)
	if !ok {
		return Response{}, err
	}
	h.WWWAuthenticate = challengeOf(err)
	res := problemWith(h, pe)
	if res.Status < statusServerError {
		return res, nil
	}
	return res, err
}

// problemWith is pe's problem answer, sent with h.
func problemWith(h ResponseHeader, pe *quarryerr.Error) Response {
	status := Status(quarryerr.Code(pe.Code))
	body := client.Error{
		Code:    client.Code(pe.Code),
		Status:  status,
		Message: pe.Message,
		Path:    pe.Path,
		Index:   pe.Index,
		Details: pe.Details,
	}
	accepted, ok := pe.Details[quarryerr.DetailAccept].([]string)
	if ok && pe.Code == string(quarryerr.CodeUnsupportedMediaType) {
		h.Accepted.Media = slices.Clone(accepted)
	}
	res := Response{Status: status, Header: h, Body: body}
	return res
}
