// Package corevalue is the rules every backend agrees on for a value of a
// column, over the types quarry/core models.
//
// A request value is normalized to one canonical Go value for its column's
// type ([NormalizeScalar], [NormalizeInt], [NormalizeUint],
// [NormalizeFloat], [NormalizeJSON], [NormalizeKey]): integers exact and
// range-checked against the destination kind, canonical UUIDs, UTC
// timestamps of a fixed width, canonical decimal text. A value has one
// canonical text ([CanonicalText], [KeyText], [KeyTextOf]) and one order
// ([CompareCanonical], [CompareCanonicalTexts]), the order the SQL dialects
// give its column, so a filter evaluated in Go, a keyset cursor, a facet
// and a statement agree on which values are equal and which come first.
// [Scalar] holds a key type's value unboxed, for a reader of every row.
//
// [StoredValue] and [StoredScalar] read a Go value as the database holds
// it, and [StorageValue] writes one in the form a row stores. [CheckText]
// refuses request text no backend compares as written.
//
// Most users reach these rules through quarry, filter and patch. Import
// corevalue to hold a store of your own to them: to key, order or compare
// values as quarry's providers do.
//
// The package imports quarry/core for the types it reads values by and
// quarry/rowtype for the row value types; neither imports it.
package corevalue
