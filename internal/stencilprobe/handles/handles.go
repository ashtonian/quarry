// Package handles declares the catalog an application writes by hand for a
// row type, one handle of every type quarry/client has, so that quarry's
// TestStencilsPerRowType can count what the catalog of one more row type
// costs: the functions the compiler stencils for it. Package one declares
// one row type's catalog and package two declares two.
package handles

import "github.com/ashtonian/quarry/client"

// related is the row the catalog's relations target and its elements are.
type related struct{}

// Use holds one handle of every type for T. Each is held as an interface,
// so the compiler emits its type's whole method set, as it does for a
// catalog an application keeps in a struct.
func Use[T any]() []any {
	held := []any{
		client.NewField[T, bool]("active"),
		client.NewOrdered[T, int]("count"),
		client.NewText[T]("name"),
		client.NewTime[T]("created"),
		client.NewSortKey[T]("rank"),
		client.NewSortableField[T, bool]("archived"),
		client.NewSortableOrdered[T, int]("priority"),
		client.NewSortableText[T]("title"),
		client.NewSortableTime[T]("updated"),
		client.NewDocument[T, map[string]any]("meta"),
		client.NewElements[T, related, []related]("lines"),
		client.NewRelation[T, related, string]("parts"),
		client.NewReference[T, related, string]("owner"),
		client.NewArray[T, bool]("flags"),
		client.NewOrderedArray[T, int]("sizes"),
		client.NewTextArray[T]("tags"),
		client.NewGeo[T]("spot"),
	}
	return held
}
