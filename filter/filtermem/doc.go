// Package filtermem evaluates what package filter parses on rows held in
// memory, with the meaning SQL gives it.
//
// [Evaluate] is the reference evaluator: the three-valued [Truth] SQL gives
// a filter on one [Row], for backends that hold rows in memory.
// [CompileFilter] compiles a filter once for the many rows a
// [CompiledFilter] then decides. [ColumnRow] reads a row of Go values by
// column ([filter.ColumnRef]) and [ColumnValue] one value; a JSON document
// column is read once as a [Document] ([DecodeDocument]) and many times
// after. [FacetKeys] keys a value as a terms facet's statement does, for a
// backend that counts in Go.
//
// Memberships and relation predicates are SQL's alone: Evaluate holds a
// membership Unknown and refuses a relation predicate.
package filtermem
