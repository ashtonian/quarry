// Package filter is the query grammar of a resource. It parses a request's
// filter, sort, search, cursor and query parameters against schemas
// generated from struct tags, applies a policy's constraints, and builds the
// page a response carries.
//
// It renders no SQL and reads no row.
// [github.com/ashtonian/quarry/filter/filtersql] compiles what it parses for
// PostgreSQL, CockroachDB and SQLite, and
// [github.com/ashtonian/quarry/filter/filtermem] evaluates it on rows held
// in memory.
//
// # Struct Tags
//
// Filter schema generation is driven by struct tags. The following tags are
// recognized by [GenerateFilterSchema], [GenerateSortSchema], and
// [GenerateSearchSchema]:
//
//	quarry:"filter"          — include in filter schema
//	quarry:"filter,facet"    — include in filter + facet schemas
//	quarry:"filter,search"   — include in filter + search schemas
//	filter_ops:"eq,ne,gt"   — allowed filter operators (each must apply to the type: [OperatorsFor])
//	enum:"active,inactive"  — restrict to these values
//	indexed:"true"          — cost estimation hint (indexed = cheaper)
//	quarry:"…,sort"          — mark as sortable
//	sort_default:"desc"     — default sort field + direction
//	relation:"tbl,src,tgt[,pk[,tenant_col]]" — M2M relation (correlated EXISTS); a+b names a key of several columns in src, tgt and pk
//	db:"column_name"        — SQL column name (falls back to snake_case of json name)
//	label:"Display Name"    — UI label for schema response
//	description:"Help text" — UI description
//	facet:"terms"           — facet type: "terms", "terms:20", "range:0-50,50-100,100+" (half-open, disjoint)
//	quarry:"filter,include"  — relation field projectable with the include parameter
//	geo:"jsonb"             — geo field (jsonb | geography | geometry); geo_srid, geo_lat, geo_lon refine it
//
// # Filter Operators
//
// Field operators ([Operators]): eq, ne, gt, gte, lt, lte, in, nin, like,
// ilike, contains, has_key, null, not_null, exists, near, within,
// intersects, some, none, every. [OperatorsFor] lists the operators each
// field type admits; each executes with one meaning on every dialect (see
// the filtertest conformance fixture). Logical operators: $and, $or, $not.
// Relation predicates: $some, $none, $every, $is, $is_not.
//
// # Query Param Parsing
//
// [QueryParamParser] translates flat URL query parameters into a [FilterAST]
// using suffix conventions: _ne, _gt, _gte, _lt, _lte, _in, _nin, _like,
// _ilike, _contains, _null, _not_null. No suffix means equality.
package filter
