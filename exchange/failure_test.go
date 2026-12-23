//go:build unit

package exchange

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// live, cancelled and expired are a request's context in each state
// Failure reads.
func live(t *testing.T) context.Context {
	ctx := t.Context()
	return ctx
}

func cancelled(t *testing.T) context.Context {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

func expired(t *testing.T) context.Context {
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
	t.Cleanup(cancel)
	return ctx
}

// Failure reads the database's verdict on the transaction before why the
// request stopped, and that before a body cut short. Each answer is its
// code's status and catalog message, a 503 says when to send the request
// again, and the failure comes back to report under its code, with its
// cause.
func TestFailure_ReadsTheVerdictBeforeWhyTheRequestStopped(t *testing.T) {
	unread := &quarryerr.BodyReadError{Table: "devices", Request: "patch", Err: io.ErrUnexpectedEOF}
	aborted := fmt.Errorf("updating devices: %w", quarry.ErrSerialization)
	unknown := fmt.Errorf("updating devices: %w", quarry.ErrCommitUnknown)
	both := fmt.Errorf("updating devices: %w, after %w", quarry.ErrCommitUnknown, quarry.ErrSerialization)
	fault := errors.New("dial tcp 192.0.2.1:5432: connection refused")
	states := map[string]func(*testing.T) context.Context{"live": live, "cancelled": cancelled, "expired": expired}
	for _, tt := range []struct {
		state string
		err   error
		want  quarryerr.Code
	}{
		{"live", unknown, quarryerr.CodeCommitUnknown},
		{"live", aborted, quarryerr.CodeTransactionAborted},
		{"live", both, quarryerr.CodeCommitUnknown},
		{"live", unread, quarryerr.CodeBodyIncomplete},
		{"live", fault, quarryerr.CodeInternal},
		{"cancelled", unknown, quarryerr.CodeCommitUnknown},
		{"cancelled", aborted, quarryerr.CodeTransactionAborted},
		{"cancelled", unread, quarryerr.CodeRequestCanceled},
		{"cancelled", fault, quarryerr.CodeRequestCanceled},
		{"expired", unknown, quarryerr.CodeCommitUnknown},
		{"expired", aborted, quarryerr.CodeTransactionAborted},
		{"expired", unread, quarryerr.CodeDeadlineExceeded},
		{"expired", fault, quarryerr.CodeDeadlineExceeded},
	} {
		t.Run(tt.state+"/"+tt.err.Error(), func(t *testing.T) {
			res, failure := Failure(states[tt.state](t), tt.err)

			status := Status(tt.want)
			want := client.Error{Code: client.Code(tt.want), Status: status, Message: tt.want.ErrorMessage()}
			assert.Equal(t, status, res.Status)
			assert.Equal(t, want, res.Body, "the catalog message, which names nothing of the error")
			var header ResponseHeader
			if tt.want == quarryerr.CodeTransactionAborted {
				header.RetryAfter = "1"
			}
			assert.Equal(t, header, res.Header)

			require.ErrorIs(t, failure, tt.want)
			require.ErrorIs(t, failure, tt.err)
			require.ErrorContains(t, failure, tt.want.String(), "a report names the failure")
			require.ErrorContains(t, failure, tt.err.Error(), "and what caused it")
		})
	}
}

// An error quarry codes is answered as Problem answers it, whatever the
// request's context, and no error at all is a failure of the caller's.
func TestFailure_AnswersWhatQuarryCodesAsProblemDoes(t *testing.T) {
	refused := quarryerr.NewError(filter.ECodeInvalidUUID, "invalid UUID", quarryerr.WithField("ref"))
	unbound := fmt.Errorf("listing devices: %w", quarry.ErrTenantUnbound)
	for _, err := range []error{refused, unbound} {
		t.Run(err.Error(), func(t *testing.T) {
			want, unanswered := Problem(err)
			res, failure := Failure(cancelled(t), err)
			assert.Equal(t, want, res)
			assert.Equal(t, unanswered, failure)
		})
	}

	res, failure := Failure(t.Context(), nil)
	assert.Equal(t, 500, res.Status)
	body, isProblem := res.Body.(client.Error)
	require.True(t, isProblem)
	assert.Equal(t, client.CodeInternal, body.Code)
	require.ErrorIs(t, failure, ErrNoError)
}
