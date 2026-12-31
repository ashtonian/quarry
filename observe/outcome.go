package observe

import (
	"context"
	"errors"
)

// Outcome is how a stage ended, in the closed set below: what a metric's label
// or an alert tells stages by, where the stage's error is text of the driver's.
type Outcome string

// The outcomes.
const (
	OutcomeOK Outcome = "ok"
	// OutcomeError is a failure of the statement's own, or of the request as it
	// read its rows. The database may have refused what a client sent, such as a
	// value a unique constraint holds, so not every one is the server's.
	OutcomeError Outcome = "error"
	// OutcomeCanceled is a stage whose context was canceled: the caller went
	// away.
	OutcomeCanceled Outcome = "canceled"
	// OutcomeTimeout is a stage whose deadline passed: the request's, or the
	// provider's own bound on a statement that settles a transaction or on a
	// read of the catalog.
	OutcomeTimeout Outcome = "timeout"
	// OutcomeNotRun is a stage whose result was never read, since another of its
	// batch failed (ErrStageNotRun).
	OutcomeNotRun Outcome = "not_run"
	// OutcomePanicked is a stage the request panicked in (ErrStagePanicked).
	OutcomePanicked Outcome = "panicked"
)

// Outcome is how the stage ended, by its error.
func (e StageEnd) Outcome() Outcome {
	switch {
	case e.Err == nil:
		return OutcomeOK
	case errors.Is(e.Err, ErrStageNotRun):
		return OutcomeNotRun
	case errors.Is(e.Err, ErrStagePanicked):
		return OutcomePanicked
	case errors.Is(e.Err, context.Canceled):
		return OutcomeCanceled
	case errors.Is(e.Err, context.DeadlineExceeded):
		return OutcomeTimeout
	}
	return OutcomeError
}
