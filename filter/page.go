package filter

// Cursor is an opaque position in a paginated result set.
type Cursor string

// IsZero reports whether the cursor is empty.
func (c Cursor) IsZero() bool {
	isZero := c == ""
	return isZero
}

// PageInfo describes a page's position in the matched result set.
type PageInfo struct {
	HasNextPage bool   `json:"has_next_page"`
	HasPrevPage bool   `json:"has_prev_page"`
	StartCursor Cursor `json:"start_cursor,omitempty"`
	EndCursor   Cursor `json:"end_cursor,omitempty"`
	// TotalCount is populated only when requested. A count the resource
	// bounds (quarry.TotalsUpTo) is at most its bound, which a population
	// of that many rows or more counts (TotalCountAtLeast).
	TotalCount *int64 `json:"total_count,omitempty"`
	// TotalCountEstimated is a TotalCount the database's planner estimated
	// (TotalEstimated); false for an exact count.
	TotalCountEstimated bool `json:"total_count_estimated,omitempty"`
	// TotalCountAtLeast is a TotalCount its count's bound stopped at
	// (filtersql.ComposedList.CountAtLeast): the population holds TotalCount
	// rows or more. False for a count that read every row it matched, and
	// for an estimate.
	TotalCountAtLeast bool `json:"total_count_at_least,omitempty"`
}

// Total is how a list counts the population it matches: not at all
// (TotalNone), every row (TotalExact), or by the database planner's estimate
// where the dialect has one (TotalEstimated,
// filtersql.Dialect.EstimateRows), which a provider replaces with the exact
// count below its threshold.
type Total string

// The totals a list asks for; the include_total parameter names the last
// two.
const (
	TotalNone      Total = ""
	TotalExact     Total = "exact"
	TotalEstimated Total = "estimated"
)

// Known reports whether t is one of the totals: none, exact or estimated.
func (t Total) Known() bool {
	known := t == TotalNone || t == TotalExact || t == TotalEstimated
	return known
}
