//go:build unit

package wire_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/quarryerr"
)

// A parse error is coded as itself, wherever it is in the chain. A store's
// refusal is coded by a new error that wraps it, so errors.Is and errors.As
// still find what the store returned.
func TestCoded_KeepsTheStoresError(t *testing.T) {
	pe := quarryerr.NewError(quarryerr.CodeInvalidListParam, "bad")
	coded, ok := exchange.Coded(fmt.Errorf("listing: %w", pe))
	require.True(t, ok)
	assert.Same(t, pe, coded)

	ce := &quarryerr.ConstraintError{Kind: quarryerr.ConstraintUnique, Key: true, Index: -1}
	violated := &quarryerr.StatementError{Table: "items", Statement: "INSERT INTO items …", Err: ce}
	for _, tt := range []struct {
		name string
		err  error
		code quarryerr.Code
	}{
		{"a violation", violated, quarryerr.CodeConflict},
		{"no row", fmt.Errorf("quarry: items: %w", quarry.ErrNotFound), quarryerr.CodeNotFound},
		{"too many rows", fmt.Errorf("quarry: items: %w", quarry.ErrTooManyRows), quarryerr.CodeTooManyRows},
	} {
		t.Run(tt.name, func(t *testing.T) {
			refusal, isCoded := exchange.Coded(tt.err)
			require.True(t, isCoded)
			assert.Equal(t, tt.code.String(), refusal.Code)
			assert.ErrorIs(t, refusal, tt.err)
		})
	}
	coded, ok = exchange.Coded(violated)
	require.True(t, ok)
	found, isConstraint := errors.AsType[*quarryerr.ConstraintError](coded)
	require.True(t, isConstraint)
	assert.Same(t, ce, found)

	_, ok = exchange.Coded(errors.New("connection refused"))
	assert.False(t, ok, "an error the store did not refuse with is the application's")
}
