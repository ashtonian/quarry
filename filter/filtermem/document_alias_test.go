//go:build unit

package filtermem

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Document is an alias of the document reader's type, so an exported field
// or method that type gains is public API of this package at once, and no
// API diff reports it.
func TestDocument_AliasCarriesNothingExported(t *testing.T) {
	document := reflect.TypeFor[Document]()
	for i := range document.NumField() {
		assert.False(t, document.Field(i).IsExported(), "field %s", document.Field(i).Name)
	}
	pointer := reflect.TypeFor[*Document]()
	for i := range pointer.NumMethod() {
		assert.Fail(t, "exported method", pointer.Method(i).Name)
	}
}
