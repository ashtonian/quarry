package exchange

import (
	"context"
	"errors"
	"fmt"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarryerr"
)

// abortedRetryAfter is the Retry-After, in seconds, of a request whose
// transaction the database aborted: the conflict is with a concurrent
// transaction, which has usually ended by then.
const abortedRetryAfter = "1"

// Failure answers err, an error of a request under ctx that no route
// answers: Problem's answer for an error quarry codes, and otherwise the
// code of what quarry knows of the failure, read in this order.
//
// The database's verdict on the request's transaction comes first, since
// it holds whatever else ended the request: a COMMIT whose outcome is
// unknown (quarry.ErrCommitUnknown) is 500 E2129, and a transaction the
// database aborted (quarry.ErrSerialization) is 503 E2128, sent with
// Retry-After. Then why work stopped, from ctx: cancelled, as a request is
// whose client left, is 499 E2126, and past its deadline 504 E2127. Then a
// body that was not received whole (*quarryerr.BodyReadError) is 400 E2125.
// Any other error is 500 E2130.
//
// A failure is answered with its code's catalog message alone, since err
// may name what a client should not learn. What the answer leaves out is
// the caller's to report: the error returned is the failure under its
// code, which matches the code (errors.Is), wraps err and names both in
// its text. It comes back for every failure, the two a client causes
// (E2125, E2126) among them, so a caller picks how loudly to report one
// by its code. An error quarry codes comes back as Problem returns it,
// nil beside a request's refusal. A nil err is answered as ErrNoError, a
// failure.
//
// An application answers its own errors, such as one its scope function
// returns that is neither Unauthenticated nor Forbidden, before it calls
// Failure, which reads every error it does not know as the server's.
func Failure(ctx context.Context, err error) (Response, error) {
	problem, unanswered := Problem(err)
	if problem.Status != 0 {
		return problem, unanswered
	}
	code := failureCode(ctx, unanswered)
	failure := quarryerr.NewError(code, code.ErrorMessage())
	var header ResponseHeader
	if code == quarryerr.CodeTransactionAborted {
		header.RetryAfter = abortedRetryAfter
	}
	res := problemWith(header, failure)
	// The cause is beside the failure, not under it as its Cause: a coded
	// error's text is its code and message alone, and a report needs both.
	reported := fmt.Errorf("%w: %w", failure, unanswered)
	return res, reported
}

// failureCode is the code of err, which quarry does not code, as a failure
// of a request under ctx.
func failureCode(ctx context.Context, err error) quarryerr.Code {
	stopped := ctx.Err()
	_, unread := errors.AsType[*quarryerr.BodyReadError](err)
	switch {
	case errors.Is(err, quarry.ErrCommitUnknown):
		return quarryerr.CodeCommitUnknown
	case errors.Is(err, quarry.ErrSerialization):
		return quarryerr.CodeTransactionAborted
	case errors.Is(stopped, context.Canceled):
		return quarryerr.CodeRequestCanceled
	case errors.Is(stopped, context.DeadlineExceeded):
		return quarryerr.CodeDeadlineExceeded
	case unread:
		return quarryerr.CodeBodyIncomplete
	}
	return quarryerr.CodeInternal
}
