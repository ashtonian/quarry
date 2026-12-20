//go:build unit

package wire_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
)

// A parse error is coded as itself, wherever it is in the chain. A store's
// refusal is coded by a new error that wraps it, so errors.Is and errors.As
// still find what the store returned.
func TestCoded_KeepsTheStoresError(t *testing.T) {
	pe := core.NewError(core.CodeInvalidListParam, "bad")
	coded, ok := exchange.Coded(fmt.Errorf("listing: %w", pe))
	require.True(t, ok)
	assert.Same(t, pe, coded)

	ce := &core.ConstraintError{Kind: core.ConstraintUnique, Key: true, Index: -1}
	violated := &core.StatementError{Table: "items", Statement: "INSERT INTO items …", Err: ce}
	for _, tt := range []struct {
		name string
		err  error
		code core.Code
	}{
		{"a violation", violated, core.CodeConflict},
		{"no row", fmt.Errorf("quarry: items: %w", quarry.ErrNotFound), core.CodeNotFound},
		{"too many rows", fmt.Errorf("quarry: items: %w", quarry.ErrTooManyRows), core.CodeTooManyRows},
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
	found, isConstraint := errors.AsType[*core.ConstraintError](coded)
	require.True(t, isConstraint)
	assert.Same(t, ce, found)

	_, ok = exchange.Coded(errors.New("connection refused"))
	assert.False(t, ok, "an error the store did not refuse with is the application's")
}
