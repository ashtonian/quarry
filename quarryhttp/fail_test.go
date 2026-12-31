//go:build unit

package quarryhttp_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryhttp"
)

// live, cancelled and expired are a request's context in each state Fail
// reads.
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

// A binding with no error handler answers each failure as what quarry
// knows of it (exchange.Failure), with its catalog message alone, and
// reports each under its code with its cause, a client's own among them.
// A refusal quarry codes says everything in its answer, so reports
// nothing.
func TestFail_AnswersEachFailure(t *testing.T) {
	unread := &quarryerr.BodyReadError{Table: "devices", Request: "patch", Err: io.ErrUnexpectedEOF}
	aborted := fmt.Errorf("updating devices: %w", quarry.ErrSerialization)
	unknown := fmt.Errorf("updating devices: %w", quarry.ErrCommitUnknown)
	fault := errors.New("dial tcp 192.0.2.1:5432: connection refused")
	refused := quarryerr.NewError(quarryerr.CodeInvalidUUID, "invalid UUID")
	for _, tt := range []struct {
		name       string
		ctx        func(*testing.T) context.Context
		err        error
		status     int
		code       quarryerr.Code
		retryAfter string
		reported   bool
	}{
		{"a commit whose outcome is unknown", live, unknown, http.StatusInternalServerError, quarryerr.CodeCommitUnknown, "", true},
		{"a transaction the database aborted", live, aborted, http.StatusServiceUnavailable, quarryerr.CodeTransactionAborted, "1", true},
		{"a cancelled request", cancelled, fault, 499, quarryerr.CodeRequestCanceled, "", true},
		{"a request past its deadline", expired, fault, http.StatusGatewayTimeout, quarryerr.CodeDeadlineExceeded, "", true},
		{"a body not received whole", live, unread, http.StatusBadRequest, quarryerr.CodeBodyIncomplete, "", true},
		{"any other error", live, fault, http.StatusInternalServerError, quarryerr.CodeInternal, "", true},
		{"an error quarry codes", live, refused, http.StatusBadRequest, quarryerr.CodeInvalidUUID, "", false},
		{"a request its principal may not make", live, exchange.Forbidden(fault), http.StatusForbidden, quarryerr.CodeForbidden, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var rec recorder
			b, err := quarryhttp.New(quarryhttp.WithReporter(rec.report))
			require.NoError(t, err)
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(tt.ctx(t), http.MethodPatch, "/devices/d1", http.NoBody)
			b.Fail(w, r, tt.err)

			assert.Equal(t, tt.status, w.Code)
			assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
			assert.Equal(t, tt.retryAfter, w.Header().Get("Retry-After"))
			answer := client.DecodeError(w.Code, w.Body.Bytes())
			assert.Equal(t, client.Code(tt.code), answer.Code)
			assert.Equal(t, tt.code.ErrorMessage(), answer.Message, "the catalog message, which names nothing of the error")

			reported := rec.reported()
			if !tt.reported {
				assert.Empty(t, reported)
				return
			}
			require.Len(t, reported, 1)
			require.ErrorIs(t, reported[0], tt.code)
			require.ErrorIs(t, reported[0], tt.err)
			assert.ErrorContains(t, reported[0], tt.err.Error(), "a report says what failed")
		})
	}
}

// An application's error handler answers its own errors, a coded error it
// wraps among them, and the binding answers each one it declines.
func TestFail_TheApplicationAnswersItsOwnErrorsFirst(t *testing.T) {
	unauthenticated := errors.New("no bearer token")
	served := map[string]error{
		"unauthenticated": unauthenticated,
		"unknown-tenant":  fmt.Errorf("%w: %w", unauthenticated, quarry.ErrNotFound),
		"aborted":         fmt.Errorf("updating devices: %w", quarry.ErrSerialization),
		"missing":         fmt.Errorf("getting devices: %w", quarry.ErrNotFound),
		"challenged":      exchange.Unauthenticated("Bearer", unauthenticated),
		"expired":         exchange.Unauthenticated(`Bearer error="invalid_token"`, nil),
		"forbidden":       exchange.Forbidden(nil),
	}
	var declined []error
	b, err := quarryhttp.New(quarryhttp.WithErrorHandler(func(w http.ResponseWriter, _ *http.Request, err error) bool {
		if !errors.Is(err, unauthenticated) {
			declined = append(declined, err)
			return false
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}))
	require.NoError(t, err)
	mux := http.NewServeMux()
	for name, unanswered := range served {
		serve := func(context.Context, exchange.Request) (exchange.Response, error) {
			return exchange.Response{}, unanswered
		}
		require.NoError(t, b.Mount(mux, "/"+name, []exchange.Route{{Method: "GET", Serve: serve}}))
	}

	for _, tt := range []struct {
		name      string
		status    int
		code      client.Code
		challenge string
	}{
		{"unauthenticated", http.StatusUnauthorized, "", "Bearer"},
		{"unknown-tenant", http.StatusUnauthorized, "", "Bearer"},
		{"challenged", http.StatusUnauthorized, "", "Bearer"},
		{"expired", http.StatusUnauthorized, client.CodeUnauthenticated, `Bearer error="invalid_token"`},
		{"forbidden", http.StatusForbidden, client.CodeForbidden, ""},
		{"aborted", http.StatusServiceUnavailable, client.CodeTransactionAborted, ""},
		{"missing", http.StatusNotFound, client.CodeNotFound, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/"+tt.name, http.NoBody)
			mux.ServeHTTP(w, r)
			assert.Equal(t, tt.status, w.Code)
			assert.Equal(t, tt.challenge, w.Header().Get("WWW-Authenticate"))
			if tt.code == "" {
				assert.Zero(t, w.Body.Len())
				return
			}
			assert.Equal(t, tt.code, client.DecodeError(w.Code, w.Body.Bytes()).Code)
		})
	}
	assert.ElementsMatch(t, []error{served["aborted"], served["missing"], served["expired"], served["forbidden"]}, declined)
}

// An answer Send cannot send is the server's fault whatever has ended the
// request since: a row that does not encode is not a cancelled request's
// or a late one's to be logged as.
func TestSend_AnAnswerItCannotSendIsTheServersFault(t *testing.T) {
	for name, ctx := range map[string]func(*testing.T) context.Context{"live": live, "cancelled": cancelled, "expired": expired} {
		t.Run(name, func(t *testing.T) {
			var rec recorder
			b, err := quarryhttp.New(quarryhttp.WithReporter(rec.report))
			require.NoError(t, err)
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(ctx(t), http.MethodGet, "/devices/d1", http.NoBody)
			b.Send(w, r, exchange.Response{Status: http.StatusOK, Body: map[string]float64{"weight": math.Inf(1)}})

			assert.Equal(t, http.StatusInternalServerError, w.Code)
			assert.Equal(t, client.CodeInternal, client.DecodeError(w.Code, w.Body.Bytes()).Code)
			reported := rec.reported()
			require.Len(t, reported, 1)
			require.ErrorIs(t, reported[0], quarryerr.CodeInternal)
			require.ErrorContains(t, reported[0], "unsupported value")
		})
	}
}

// refusing is a JSON encoder that encodes nothing.
type refusing struct{}

func (refusing) Encode(any) ([]byte, error) {
	err := errors.New("refusing: no value is encoded")
	return nil, err
}

// A failure whose own body does not encode is answered with its status
// alone, and both the failure and what refused its body are reported.
func TestFail_AnswersWithItsStatusAloneWhenItsBodyDoesNotEncode(t *testing.T) {
	var rec recorder
	b, err := quarryhttp.New(quarryhttp.WithReporter(rec.report), quarryhttp.WithJSONEncoder(refusing{}))
	require.NoError(t, err)
	fault := errors.New("connection refused")
	w := httptest.NewRecorder()
	b.Fail(w, get(t), fmt.Errorf("updating devices: %w: %w", quarry.ErrSerialization, fault))

	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Zero(t, w.Body.Len())
	assert.Empty(t, w.Header().Values("Retry-After"), "no field of an answer that was not sent")
	reported := rec.reported()
	require.Len(t, reported, 2)
	require.ErrorIs(t, reported[0], quarryerr.CodeTransactionAborted)
	require.ErrorIs(t, reported[0], fault)
	require.ErrorContains(t, reported[1], "refusing: no value is encoded")
}
