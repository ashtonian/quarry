//go:build unit && !race

// The race detector's instrumentation allocates, so allocations are
// counted without it.

package quarryplan

import (
	"fmt"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/internal/providertest"
)

type pagedWidget struct {
	ID   string `json:"id"   db:"id"   quarry:"filter,sort"`
	Rank int64  `json:"rank" db:"rank" quarry:"filter,sort"`
}

// Page allocates what the engine's page of the plan it was built from
// allocates, and nothing to take the plan back: the engine plan it rebuilds
// stays on the stack. It would not if the engine took it through an
// interface, or if ListPlan.enginePlan outgrew the inliner's budget.
func TestPage_AllocatesOnlyTheEnginesPage(t *testing.T) {
	r := quarry.MustNew[pagedWidget](providertest.Compile(filtersql.SQLite()), "paged_widgets")
	req, err := r.Table().ParseList(url.Values{"sort": {"-rank"}, "page_size": {"5"}})
	require.NoError(t, err)
	plan, err := List(r.Table(), req, quarry.Scope{})
	require.NoError(t, err)
	rows := make([]pagedWidget, 6)
	for i := range rows {
		rows[i] = pagedWidget{ID: fmt.Sprintf("w%d", i), Rank: int64(100 - i)}
	}
	engineCore := engine.Of(r.Table()).Core
	var viaPage, viaEngine *filter.Page[pagedWidget]
	var pageErr, engineErr error
	throughPage := testing.AllocsPerRun(100, func() {
		viaPage, pageErr = Page(r, rows, plan)
	})
	throughEngine := testing.AllocsPerRun(100, func() {
		var read engine.RowsPage
		read, engineErr = engineCore.PlanPage(engine.RowsOf(rows), plan.inner)
		viaEngine = engine.TypedPage[pagedWidget](read)
	})
	require.NoError(t, pageErr)
	require.NoError(t, engineErr)
	require.Len(t, viaPage.Items, 5)
	assert.Equal(t, viaEngine, viaPage)
	assert.LessOrEqual(t, throughPage, throughEngine, "allocations a page: %.0f through Page, %.0f through the engine", throughPage, throughEngine)
}
