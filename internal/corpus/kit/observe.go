//go:build integration

package kit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/observe"
)

// Judgments records what a Judge's function was called with, and refuses
// with err what refuses says.
type Judgments[T any] struct {
	Calls   [][]quarry.JudgedRow[T]
	Err     error
	Refuses func(row quarry.JudgedRow[T]) bool
}

func (j *Judgments[T]) Judge(_ context.Context, rows []quarry.JudgedRow[T]) error {
	j.Calls = append(j.Calls, rows)
	if j.Refuses == nil {
		return j.Err
	}
	if slices.ContainsFunc(rows, j.Refuses) {
		return j.Err
	}
	return nil
}

// Keys are the keys of call's rows, in order.
func (j *Judgments[T]) Keys(call int) []string {
	var keys []string
	for _, row := range j.Calls[call] {
		keys = append(keys, fmt.Sprint(row.Key...))
	}
	slices.Sort(keys)
	return keys
}

// StageRecorder is an Observer that keeps each stage reported to it, in
// the order the stages started, with how each ended.
type StageRecorder struct {
	mu     sync.Mutex
	stages []recordedStage
	// strays counts the ends reported with a context no start returned.
	strays int
}

// recordedStage is a stage as it started, and each end reported for it
// with the context its start returned.
type recordedStage struct {
	observe.Stage
	ends []recordedEnd
}

type recordedEnd struct {
	stage observe.Stage
	end   observe.StageEnd
}

// RecordedKey holds, in the context a stage's start returned, the stage's
// index in the recorder.
type RecordedKey struct{}

func (r *StageRecorder) StageStart(ctx context.Context, s observe.Stage) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stages = append(r.stages, recordedStage{Stage: s})
	stageStart := context.WithValue(ctx, RecordedKey{}, len(r.stages)-1)
	return stageStart
}

func (r *StageRecorder) StageEnd(ctx context.Context, s observe.Stage, end observe.StageEnd) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i, ok := ctx.Value(RecordedKey{}).(int)
	if !ok || i >= len(r.stages) {
		r.strays++
		return
	}
	r.stages[i].ends = append(r.stages[i].ends, recordedEnd{stage: s, end: end})
}

// RetryInjector records stages as StageRecorder does, for a provider on a
// CockroachDB pool of one connection (Injected). Armed with the database's
// handle on that pool, it turns setting on, one of CockroachDB's retry-error
// injections: every transaction then fails with 40001, at its first statement
// after BEGIN (inject_retry_errors_enabled) or at its COMMIT
// (inject_retry_errors_on_commit_enabled). It turns setting off as the attempt
// after the first failing ones starts, at its acquire, when the connection is
// back in the pool, and then commits between, statements that change what the
// next attempt reads; with failing 0 every attempt fails until it is disarmed.
type RetryInjector struct {
	StageRecorder
	Setting string
	Between []string
	db      *sql.DB
	failing int
	// Err is the statements' failure, which the request's goroutine cannot
	// fail the test with.
	Err error
}

func (r *RetryInjector) Arm(t *testing.T, db *sql.DB, failing int) {
	t.Helper()
	r.Take(t)
	r.db, r.failing = db, failing
	dbtest.Exec(t, db, "SET "+r.Setting+" = true")
}

// Disarm turns setting off, for the statements that read what the aborted
// attempts left.
func (r *RetryInjector) Disarm(t *testing.T) {
	t.Helper()
	dbtest.Exec(t, r.db, "SET "+r.Setting+" = false")
}

func (r *RetryInjector) StageStart(ctx context.Context, s observe.Stage) context.Context {
	if r.db != nil && r.failing > 0 && s.Name == observe.StageAcquire && s.Attempt == r.failing+1 {
		for _, stmt := range append([]string{"SET " + r.Setting + " = false"}, r.Between...) {
			_, err := r.db.ExecContext(ctx, stmt)
			r.Err = errors.Join(r.Err, err)
		}
	}
	stageStart := r.StageRecorder.StageStart(ctx, s)
	return stageStart
}

// AttemptStages are stages' names, each led by its attempt's number ("2
// commit").
func AttemptStages(stages []ObservedStage) []string {
	names := make([]string, len(stages))
	for i, s := range stages {
		names[i] = strconv.Itoa(s.Attempt) + " " + s.Statement()
	}
	return names
}

// ObservedStage is a stage that started and ended once.
type ObservedStage struct {
	observe.Stage
	observe.StageEnd
}

// Take is every stage recorded since the last take, each of which must
// have ended once, with the stage its start reported and the context its
// start returned.
func (r *StageRecorder) Take(t *testing.T) []ObservedStage {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	assert.Zero(t, r.strays, "every end carries the context its start returned")
	out := make([]ObservedStage, 0, len(r.stages))
	for _, s := range r.stages {
		if !assert.Len(t, s.ends, 1, "stage %q ends once", s.Name) {
			continue
		}
		assert.Equal(t, s.Stage, s.ends[0].stage, "stage %q ends as it started", s.Name)
		out = append(out, ObservedStage{Stage: s.Stage, StageEnd: s.ends[0].end})
	}
	r.stages, r.strays = nil, 0
	return out
}

// StageNames are the names stages' failures would carry, in order
// (observe.StageDescription.Statement).
func StageNames(stages []ObservedStage) []string {
	names := make([]string, len(stages))
	for i, s := range stages {
		names[i] = s.Statement()
	}
	return names
}

// StagesNamed are the stages of stages of operation op named name.
func StagesNamed(stages []ObservedStage, op quarry.Operation, name observe.StageName) []ObservedStage {
	var named []ObservedStage
	for _, stage := range stages {
		if stage.Operation == op && stage.Name == name {
			named = append(named, stage)
		}
	}
	return named
}
