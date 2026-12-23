// Package quarryerr is the errors quarry returns and the codes it names
// them by.
//
// A request quarry refuses fails with an *Error: its Code, one of the
// catalog's constants (CodeUnknownField, CodeNotFound, …), the Message that
// describes the request, and what the refusal is about (Path, Index,
// Details). A Code is itself an error, so an application matches a code
// with errors.Is through any wrapping and reads the rest with errors.As:
//
//	if errors.Is(err, quarryerr.CodeNotFound) { … }
//	var refused *quarryerr.Error
//	if errors.As(err, &refused) {
//		field := refused.Details[quarryerr.DetailField]
//		…
//	}
//
// An application refuses a request of its own as quarry does, with NewError
// and the With options, so a transport answers both alike. Codes lists the
// catalog; a code's HTTP status is quarry/exchange's (exchange.Status).
//
// A write the database refused for a constraint is a *ConstraintError,
// which matches ErrConflict when the constraint is unique. The failures
// that are no request error, such as a statement that failed
// (StatementError) or an operation a provider does not support
// (UnsupportedError, ErrUnsupported), are declared here too, so quarry, its
// providers and an application share one type for errors.As.
//
// The package imports nothing of quarry's type model: a program that only
// handles quarry's errors links none of it.
package quarryerr
