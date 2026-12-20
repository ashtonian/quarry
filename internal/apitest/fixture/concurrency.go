//go:build unit || concurrency

package fixture

// RegistrySnapshotEntity is a small row type with one filterable,
// sortable, patchable and searchable enum field, which the schema registry's
// tests register under several tables.
type RegistrySnapshotEntity struct {
	ID   string `json:"id"   db:"id"`
	Name string `json:"name" db:"name" quarry:"filter,sort,patch,search" filter_ops:"eq" patch_ops:"replace" enum:"a,b"`
}

// FilterBudgetDocument is a row type with a JSON object column, for the
// tests of ParseFilterWithCost's cost budget.
type FilterBudgetDocument struct {
	ID      string         `json:"id" db:"id" quarry:"filter"`
	Enabled bool           `json:"enabled" db:"enabled" quarry:"filter"`
	Labels  map[string]any `json:"labels" db:"labels" quarry:"filter"`
}
