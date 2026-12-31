//go:build integration

package kit

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarryerr"
)

// AssertCode holds err to a request's error of code, its message holding
// each of reasons.
func AssertCode(t *testing.T, err error, code quarryerr.Code, reasons ...string) {
	t.Helper()
	refusal, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "a request's error: %v", err)
	assert.Equal(t, code.String(), refusal.Code, refusal.Message)
	for _, reason := range reasons {
		assert.Contains(t, refusal.Message, reason)
	}
}

// CodeOf is err's Error code.
func CodeOf(t *testing.T, err error) string {
	t.Helper()
	pe, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v", err)
	return pe.Code
}

// Conflict is what every provider reports alike of a *quarryerr.ConstraintError:
// all but the driver's error under it.
type Conflict struct {
	Table      string
	Kind       quarryerr.ConstraintKind
	Key        bool
	Constraint string
	Columns    []string
	Members    []string
	Index      int
}

// ConflictOf is the *quarryerr.ConstraintError err holds, as conflict, under
// the *quarryerr.StatementError of the stage statement; err matches
// quarry.ErrConflict.
func ConflictOf(t *testing.T, err error, statement string) Conflict {
	t.Helper()
	require.ErrorIs(t, err, quarry.ErrConflict)
	stmt, ok := errors.AsType[*quarryerr.StatementError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, statement, stmt.Statement, "the stage whose statement the database refused")
	ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
	require.True(t, ok, "%v", err)
	got := Conflict{Table: ce.Table, Kind: ce.Kind, Key: ce.Key, Constraint: ce.Constraint, Columns: ce.Columns, Members: ce.Members, Index: ce.Index}
	return got
}
