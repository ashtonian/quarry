// Package jsondoc reads a JSON document column: the Document that holds a
// document's text and an index of its values, the decoder that reads one as
// encoding/json's Decoder would, jsonb's equality, containment and key
// tests, and the reading of a path's member as a value of its declared
// type. It names no type of the filter grammar, which reads documents
// through it, as the in-memory evaluator does.
//
// Document's fields and methods are unexported, and stay so: quarry/filter
// declares its public Document as an alias of this one, so anything exported
// on it here would join filter's API. What the packages above need of a
// Document is a function that takes it.
package jsondoc
