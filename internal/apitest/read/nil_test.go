//go:build unit

package read_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/quarryplan"
)

func TestExpandedRows_NilPage(t *testing.T) {
	var page *filter.Page[fixture.Widget]
	_, err := quarry.ExpandedRows[fixture.Widget](page, "parts")
	assert.EqualError(t, err, `quarry: expanded rows of "parts": nil page`)
}

func TestMatching_NilQuery(t *testing.T) {
	r := fixture.WidgetsOn(t, fixture.OnSQLite)
	var query *quarry.Query[fixture.Widget]
	_, err := quarryplan.Delete(r.Table(), quarry.Matching(query), quarry.Scope{})
	assert.ErrorContains(t, err, "quarry: a matching write target needs a query")
}
