package engine

import (
	"fmt"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/patch"
)

// ResourceOption configures New.
type ResourceOption func(*resourceConfig)

// singleValues are the values a declaration's options have set that each
// take one option, so a second is refused rather than replacing the first.
type singleValues struct {
	// setBy is the option that set each value, as its call is written.
	setBy map[string]string
	// repeated refuses the first value set twice; nil for none.
	repeated error
}

// set records that option, as its call is written, sets value.
func (s *singleValues) set(value, option string) {
	first, again := s.setBy[value]
	if !again {
		if s.setBy == nil {
			s.setBy = map[string]string{}
		}
		s.setBy[value] = option
		return
	}
	if s.repeated == nil {
		s.repeated = fmt.Errorf("%s and %s both set %s, which is declared once", first, option, value)
	}
}

// The values more than one option sets, and the one the catalog check reads
// back.
const (
	valueKey        = "the key"
	valueKeySource  = "the key source"
	valueSearchMode = "the search mode"
	// valueTotalsBound is TotalsUpTo's and TotalsUnbounded's.
	valueTotalsBound = "the bound of a total's count"
)

type resourceConfig struct {
	singleValues

	pk []string
	// keyUnverified is UnverifiedKey: the key is not held to the table's
	// unique constraints, and the resource only reads.
	keyUnverified   bool
	tenant, deleted string
	// global is Global: the rows belong to no tenant.
	global            bool
	pageSize, maxPage int
	maxExpandRows     int
	expandDepth       int
	// maxOffset is OffsetPaging's argument, nil without it.
	maxOffset         *int
	estimateThreshold int64
	parserOpts        []core.Option
	accepted          []string
	read              []string
	queryOnly         []string
	sqlTypes          []columnType
	readExprs         []columnExpr
	customize         []func(Schemas) error
	// estimatedTotalsOnly is EstimatedTotalsOnly, totalsUpTo TotalsUpTo's
	// bound or the default, and totalsUnbounded TotalsUnbounded.
	estimatedTotalsOnly bool
	totalsUpTo          int64
	totalsUnbounded     bool
	// maxAggregatedRows is MaxAggregatedRows' bound, or the default.
	maxAggregatedRows int64
	// maxGroups and maxAggregates are MaxGroups' and MaxAggregates'
	// arguments, nil without them.
	maxGroups, maxAggregates *int
	// search is the search mode SearchSubstring or SearchLanguage chose;
	// nil keeps the generated schema's.
	search *searchMode
	// createdAt, updatedAt and version are the lifecycle columns.
	createdAt, updatedAt, version string
	keys                          keySource
	defaults                      []columnDefault
	uniques                       []uniqueConstraint
	limits                        Limits
	// operations are the verbs Operations named, and operationsNamed
	// whether it was given: a resource without it serves every verb.
	operations      []Operation
	operationsNamed bool
}

// searchMode is a search's Language: empty for substring search.
type searchMode struct {
	language string
}

type columnType struct {
	column string
	t      core.SQLType
}

// PrimaryKey names the key's columns, in key order.
func PrimaryKey(columns ...string) ResourceOption {
	primaryKey := func(c *resourceConfig) {
		c.set(valueKey, "PrimaryKey("+quotedList(columns)+")")
		c.pk = slices.Clone(columns)
	}
	return primaryKey
}

// UnverifiedKey declares that the schema does not hold the key unique.
func UnverifiedKey() ResourceOption {
	unverifiedKey := func(c *resourceConfig) {
		c.set("the key's verification", "UnverifiedKey()")
		c.keyUnverified = true
	}
	return unverifiedKey
}

// TenantColumn names the column that holds a row's tenant.
func TenantColumn(column string) ResourceOption {
	tenantColumn := func(c *resourceConfig) {
		c.set("the tenant column", fmt.Sprintf("TenantColumn(%q)", column))
		c.tenant = column
	}
	return tenantColumn
}

// Global declares that the resource's rows belong to no tenant.
func Global() ResourceOption {
	global := func(c *resourceConfig) {
		c.set("the global tenancy", "Global()")
		c.global = true
	}
	return global
}

// DeletedColumn names the soft-delete timestamp.
func DeletedColumn(column string) ResourceOption {
	deletedColumn := func(c *resourceConfig) {
		c.set("the deleted column", fmt.Sprintf("DeletedColumn(%q)", column))
		c.deleted = column
	}
	return deletedColumn
}

// PageSize sets a list request's default and largest page size.
func PageSize(def, max int) ResourceOption {
	pageSize := func(c *resourceConfig) {
		c.set("the page sizes", fmt.Sprintf("PageSize(%d, %d)", def, max))
		c.pageSize, c.maxPage = def, max
	}
	return pageSize
}

// DefaultEstimateThreshold is the estimate below which totals are counted.
const DefaultEstimateThreshold = 10_000

// EstimateThreshold sets the estimate below which a total is counted exactly.
func EstimateThreshold(n int64) ResourceOption {
	estimateThreshold := func(c *resourceConfig) {
		c.set("the estimate threshold", fmt.Sprintf("EstimateThreshold(%d)", n))
		c.estimateThreshold = n
	}
	return estimateThreshold
}

// EstimatedTotalsOnly refuses a list's include_total=exact.
func EstimatedTotalsOnly() ResourceOption {
	estimatedTotalsOnly := func(c *resourceConfig) {
		c.set("the totals a request may ask for", "EstimatedTotalsOnly()")
		c.estimatedTotalsOnly = true
	}
	return estimatedTotalsOnly
}

// DefaultTotalsUpTo is the most rows a total's count reads.
const DefaultTotalsUpTo = 10_000

// TotalsUpTo bounds the count of every total a list asks for at n rows.
func TotalsUpTo(n int64) ResourceOption {
	totalsUpTo := func(c *resourceConfig) {
		c.set(valueTotalsBound, fmt.Sprintf("TotalsUpTo(%d)", n))
		c.totalsUpTo = n
	}
	return totalsUpTo
}

// TotalsUnbounded counts every row of every total a list asks for.
func TotalsUnbounded() ResourceOption {
	totalsUnbounded := func(c *resourceConfig) {
		c.set(valueTotalsBound, "TotalsUnbounded()")
		c.totalsUnbounded = true
	}
	return totalsUnbounded
}

// DefaultMaxAggregatedRows is the most matched rows a facets or a groups
// request aggregates.
const DefaultMaxAggregatedRows = 100_000

// MaxAggregatedRows bounds the matched rows a list's facets and its groups
// aggregate.
func MaxAggregatedRows(n int64) ResourceOption {
	maxAggregatedRows := func(c *resourceConfig) {
		c.set("the bound of the rows a list aggregates", fmt.Sprintf("MaxAggregatedRows(%d)", n))
		c.maxAggregatedRows = n
	}
	return maxAggregatedRows
}

// MaxGroups bounds the groups one list request answers.
func MaxGroups(n int) ResourceOption {
	maxGroups := func(c *resourceConfig) {
		c.set("the bound of a list's groups", fmt.Sprintf("MaxGroups(%d)", n))
		c.maxGroups = &n
	}
	return maxGroups
}

// MaxAggregates bounds the aggregates one list request names.
func MaxAggregates(n int) ResourceOption {
	maxAggregates := func(c *resourceConfig) {
		c.set("the bound of a list's aggregates", fmt.Sprintf("MaxAggregates(%d)", n))
		c.maxAggregates = &n
	}
	return maxAggregates
}

// groupBounds are the bounds of one request's grouping.
func (c *resourceConfig) groupBounds() filter.GroupingBounds {
	bounds := filter.GroupingBounds{Aggregates: filter.DefaultMaxAggregates, Groups: filter.DefaultMaxGroups}
	if c.maxAggregates != nil {
		bounds.Aggregates = *c.maxAggregates
	}
	if c.maxGroups != nil {
		bounds.Groups = *c.maxGroups
	}
	return bounds
}

// DefaultMaxOffset is the most rows a list of a resource that offers offset
// paging skips, unless OffsetPaging says otherwise.
const DefaultMaxOffset = 10_000

// OffsetPaging lets the resource's list requests skip rows by offset.
func OffsetPaging(maxOffset int) ResourceOption {
	offsetPaging := func(c *resourceConfig) {
		c.set("offset paging", fmt.Sprintf("OffsetPaging(%d)", maxOffset))
		c.maxOffset = &maxOffset
	}
	return offsetPaging
}

// offsetBound is the most rows a list skips: 0 without offset paging.
func (c *resourceConfig) offsetBound() int {
	if c.maxOffset == nil {
		return 0
	}
	if *c.maxOffset == 0 {
		return DefaultMaxOffset
	}
	return *c.maxOffset
}

// DefaultMaxExpandRows is the most related rows one page of a list expands.
const DefaultMaxExpandRows = 500

// MaxExpandRows caps the related rows one page of the resource's lists expands.
func MaxExpandRows(n int) ResourceOption {
	maxExpandRows := func(c *resourceConfig) {
		c.set("the most rows a page expands", fmt.Sprintf("MaxExpandRows(%d)", n))
		c.maxExpandRows = n
	}
	return maxExpandRows
}

// DefaultExpandDepth is the relations of the longest path a list expands
// unless ExpandDepth says otherwise: one, no path.
const DefaultExpandDepth = 1

// ExpandDepth lets the resource's lists expand paths of up to n relations.
func ExpandDepth(n int) ResourceOption {
	expandDepth := func(c *resourceConfig) {
		c.set("the longest path a list expands", fmt.Sprintf("ExpandDepth(%d)", n))
		c.expandDepth = n
	}
	return expandDepth
}

// ReadColumns limits the columns the resource reads.
func ReadColumns(columns ...string) ResourceOption {
	resourceOption := func(c *resourceConfig) { c.read = append(c.read, columns...) }
	return resourceOption
}

// QueryOnlyColumns names columns requests filter and search by but never read.
func QueryOnlyColumns(columns ...string) ResourceOption {
	onlyColumns := func(c *resourceConfig) { c.queryOnly = append(c.queryOnly, columns...) }
	return onlyColumns
}

// ColumnType declares a column's storage role.
func ColumnType(column string, t core.SQLType) ResourceOption {
	resourceOption := func(c *resourceConfig) { c.sqlTypes = append(c.sqlTypes, columnType{column, t}) }
	return resourceOption
}

// ParserOptions sets the parser's limits, codec and schema generation.
func ParserOptions(opts ...core.Option) ResourceOption {
	parserOptions := func(c *resourceConfig) { c.parserOpts = append(c.parserOpts, opts...) }
	return parserOptions
}

// AcceptParams names query parameters the endpoint reads itself.
func AcceptParams(names ...string) ResourceOption {
	acceptParams := func(c *resourceConfig) { c.accepted = append(c.accepted, names...) }
	return acceptParams
}

// SearchSubstring searches by substring, the default.
func SearchSubstring() ResourceOption {
	searchSubstring := func(c *resourceConfig) {
		c.set(valueSearchMode, "SearchSubstring()")
		c.search = &searchMode{}
	}
	return searchSubstring
}

// SearchLanguage searches by stemmed full text under the configuration lang.
func SearchLanguage(lang string) ResourceOption {
	searchLanguage := func(c *resourceConfig) {
		c.set(valueSearchMode, fmt.Sprintf("SearchLanguage(%q)", lang))
		c.search = &searchMode{language: lang}
	}
	return searchLanguage
}

// Schemas are the schemas Define generates from T's struct tags.
type Schemas struct {
	Filter *filter.ResourceSchema
	Sort   *filter.SortSchema
	// Search is nil when T has no search fields.
	Search *filter.SearchSchema
	// Patch holds the `quarry:"patch"` fields: an update's and a replace's
	// body.
	Patch *patch.PatchSchema
	// ServerPatch holds the fields a client or the server writes: Patch's,
	// the `quarry:"create"` fields and the `quarry:"server"` fields
	// (ParseServerMergePatch).
	ServerPatch *patch.PatchSchema
	// Create holds a create body's members: the `quarry:"patch"` and
	// `quarry:"create"` fields, and the key columns under ClientKeys and
	// ClientOrGeneratedKeys.
	Create *patch.PatchSchema
}

// CustomizeSchemas changes the generated schemas while the resource is built.
func CustomizeSchemas(fn func(Schemas) error) ResourceOption {
	customizeSchemas := func(c *resourceConfig) { c.customize = append(c.customize, fn) }
	return customizeSchemas
}
