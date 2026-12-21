package quarryplan

import (
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/observe"
)

// Statement is one parameterized SQL statement.
type Statement struct {
	SQL  string
	Args []any
}

// Description describes a compiled plan for a log line or a trace
// attribute: its operation, its resource's table, and its stages in the
// order the provider runs them, each with the Go types of the parameters
// it binds. It holds no bound value and no SQL, which inlines
// request-derived numbers such as a page's LIMIT.
type Description struct {
	// Operation is the verb the plan runs, as its stages report it: a
	// count's plan (Count) is observe.OperationCount, a list's
	// observe.OperationList.
	Operation observe.Operation `json:"operation"`
	// Table is the resource's table, as an observe.Stage names it.
	Table  string                     `json:"table"`
	Stages []observe.StageDescription `json:"stages"`
}

// statements are es as a caller reads them.
func statements(es []engine.Statement) []Statement {
	if es == nil {
		return nil
	}
	converted := make([]Statement, len(es))
	for i, e := range es {
		converted[i] = Statement(e)
	}
	return converted
}
