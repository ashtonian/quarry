//go:build unit

package filter

import "github.com/ashtonian/quarry/internal/jsondoc"

// DecodedPathValue is f's member of root, a document encoding/json
// decoded, read as PathValue read decoded documents: the reading a
// Document's entries are held to.
func DecodedPathValue(root any, f *FieldSchema) (any, bool, error) {
	pathValue, ok, err := jsondoc.DecodedPathValue(root, f.Path.Segments, f.DataType, f.Elem)
	return pathValue, ok, err
}
