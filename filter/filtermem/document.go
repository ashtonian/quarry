package filtermem

import "github.com/ashtonian/quarry/internal/jsondoc"

// Document is a JSON document read once, for a backend that reads its paths
// many times. filter.PathValue, ColumnValue, ColumnRow,
// filter.KeyValueOrder, FacetKeys and Evaluate read a Document where they
// would read JSON text on every read, and ElementRow reads one as the
// element it holds. Hand them a *Document: a Document value is copied to the
// heap on each read.
//
// A Document is its JSON text and an index of the text's values: one
// fixed-size entry per value, free of pointers, so the garbage collector
// never scans a held document's values. An object's members are kept sorted
// by key, a duplicated key holding its last value as jsonb keeps it, so a
// path is read by binary search; an array's elements are a run of entries. A
// number is read when the document is: its canonical decimal text
// (core.DecimalText), which a path compares, facets and sorts by exactly,
// and the int64, uint64 or nearest float64 corevalue.CompareNumbers reads it
// as, which documents compare by (corevalue.JSONEqual). No read of a
// Document parses its text again.
//
// The zero Document is the JSON null document; a column that is SQL NULL is
// nil, not a Document.
type Document = jsondoc.Document

// DecodeDocument reads data, JSON text, as every reader of a document reads
// it: empty text, text of white space alone and JSON null are the JSON
// null document. The Document holds a copy of data.
//
// It accepts the text encoding/json's Decoder decodes, with its numbers as
// json.Number: one JSON value, of at most 10,000 nested objects and arrays,
// and whatever follows it unread, so "01" is 0 and "truex" true, as the
// Decoder reads them; a string's bytes that are not UTF-8, and an escaped
// surrogate that is not half of a pair, read as U+FFFD. Its error names
// the offset of the text it refuses.
func DecodeDocument(data []byte) (Document, error) {
	doc, err := jsondoc.DecodeDocument(data)
	return doc, err
}

// DecodeDocumentString is DecodeDocument of text, which the Document shares
// rather than copies: text and the values it holds as they are written are
// read in place. Where reading it takes more than text holds — a string
// written with escapes, a number written other than canonically — the
// Document holds a copy of text beside what reading it adds.
func DecodeDocumentString(text string) (Document, error) {
	doc, err := jsondoc.DecodeDocumentString(text)
	return doc, err
}

// JSONContains reports whether doc contains needle: an object contains
// every needle member (recursively), an array contains every needle element
// somewhere in it (order and multiplicity ignored), a scalar contains an
// equal scalar, and — at the top level only — an array contains a scalar
// needle that is one of its elements.
func JSONContains(doc, needle any) bool {
	held := jsondoc.JSONContains(doc, needle)
	return held
}

// JSONHasKey is the reference semantics of `$has_key` (jsonb `?`): doc is a
// decoded document holding key as a top-level object key (whatever its
// value, null included), as a string element of a top-level array, or as
// itself when it is a string.
func JSONHasKey(doc any, key string) bool {
	held := jsondoc.JSONHasKey(doc, key)
	return held
}
