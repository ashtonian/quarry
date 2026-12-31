//go:build unit

package engine_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter/filtersql"
)

type narrowRow struct {
	ID   string `json:"id" db:"id" quarry:"filter"`
	Name string `json:"name" db:"name" quarry:"patch" required:"create"`
}

type wideRow struct {
	ID   string  `json:"id" db:"id" quarry:"filter"`
	Name string  `json:"name" db:"name" quarry:"patch" required:"create"`
	A    *string `json:"a" db:"a" quarry:"patch"`
	B    *string `json:"b" db:"b" quarry:"patch" enum:"x,y"`
	C    *string `json:"c" db:"c" quarry:"patch" maxlen:"9"`
	D    *string `json:"d" db:"d" quarry:"create"`
	E    *string `json:"e" db:"e" quarry:"server"`
	F    *string `json:"f" db:"f" quarry:"server"`
}

// A create reads the resource's schemas in place: what validating one
// allocates depends on the members it names, not on how many the resource
// declares.
func TestCreate_AllocatesNothingForAMemberItLeavesOut(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's instrumentation allocates")
	}
	provider := compiling(t, filtersql.SQLite())
	narrow := quarry.MustNew[narrowRow](provider, "narrow", quarry.ClientKeys()).Table()
	wide := quarry.MustNew[wideRow](provider, "wide", quarry.ClientKeys()).Table()
	values := map[string]any{"id": "a", "name": "n"}
	body := []byte(`{"id":"a","name":"n"}`)
	for _, tt := range []struct {
		name   string
		create func(*quarry.Table) (*quarry.CreateRequest, error)
	}{
		{"a server's", func(table *quarry.Table) (*quarry.CreateRequest, error) {
			req, err := table.ServerCreateMap(values)
			return req, err
		}},
		{"a client's", func(table *quarry.Table) (*quarry.CreateRequest, error) {
			req, err := table.ParseCreate(body)
			return req, err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			allocations := func(table *quarry.Table) float64 {
				var err error
				allocs := testing.AllocsPerRun(50, func() { _, err = tt.create(table) })
				require.NoError(t, err)
				return allocs
			}
			assert.InDelta(t, allocations(narrow), allocations(wide), 0)
		})
	}
}
