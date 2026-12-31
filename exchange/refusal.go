package exchange

import (
	"errors"

	"github.com/ashtonian/quarry/quarryerr"
)

// Unauthenticated is the error a scope function returns for a request that
// carries no credential, or one that does not verify: 401 E2139, sent with
// challenge as its WWW-Authenticate. RFC 9110 §15.5.2 has every 401 name at
// least one challenge, such as `Bearer realm="api"`; several are separated by
// commas.
//
// cause is why, nil for none. It is not disclosed: the answer holds the
// code's catalog message alone. The error matches both cause and
// quarryerr.CodeUnauthenticated (errors.Is).
func Unauthenticated(challenge string, cause error) error {
	err := &unauthenticatedError{challenge: challenge, refusal: refused(quarryerr.CodeUnauthenticated, cause)}
	return err
}

// Forbidden is the error a scope function returns for a request its
// principal may not make, Request.Operation among what it decides by: 403
// E2140. A PatchOptionsFunc and an UpdateOptionsFunc return it too.
//
// cause is why, nil for none, kept from the client as Unauthenticated's is.
func Forbidden(cause error) error {
	err := refused(quarryerr.CodeForbidden, cause)
	return err
}

// refused is code's error with its catalog message, for cause.
func refused(code quarryerr.Code, cause error) *quarryerr.Error {
	err := quarryerr.NewError(code, code.ErrorMessage(), quarryerr.WithCause(cause))
	return err
}

// unauthenticatedError is an E2139 and the challenge it is answered with, a
// header field's value, which no coded error holds.
type unauthenticatedError struct {
	challenge string
	refusal   *quarryerr.Error
}

func (e *unauthenticatedError) Error() string {
	text := e.refusal.Error()
	return text
}

func (e *unauthenticatedError) Unwrap() error { return e.refusal }

// challengeOf is the challenge err is answered with, "" for an error that is
// no Unauthenticated.
func challengeOf(err error) string {
	unauthenticated, ok := errors.AsType[*unauthenticatedError](err)
	if !ok {
		return ""
	}
	return unauthenticated.challenge
}
