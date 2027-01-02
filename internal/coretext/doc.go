// Package coretext holds the text syntax quarry's errors, its type model and
// its rules for values share: RFC 6901 JSON Pointers, the enum tag's writer,
// the JSON number grammar (ScanNumber), the JSON text of a Go value, and the
// check that refuses request text no backend compares as written. It imports
// the standard library alone. Its names are public where they are forwarded:
// the pointer functions and FormatEnumTag as quarry/core's, the text check as
// quarry/core/corevalue's.
package coretext
