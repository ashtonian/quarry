//go:build unit || integration || concurrency

package quarrytest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
)

// BindModel binds m on p, as every fixture with relations does, and holds
// what a model promises a tool that reads it with no provider: each
// member's document (Model.Schema) is the one its bound resource serves.
func BindModel(tb testing.TB, m *quarry.Model, p *quarry.Provider, opts ...quarry.ModelBindOption) *quarry.Resources {
	tb.Helper()
	bound, err := m.Bind(p, opts...)
	require.NoError(tb, err)
	// The engine's registry: exchange's tests bind models here, so this
	// package cannot import exchange.
	reg := engine.NewSchemaRegistry()
	err = engine.RegisterResources(reg, bound)
	require.NoError(tb, err)
	for _, decl := range m.Declarations() {
		served := reg.SchemaFor(decl.Table())
		assert.Equal(tb, m.Schema(decl), served, "%s: the model's document is the bound resource's", decl.Table())
	}
	return bound
}
