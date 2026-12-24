// Package stencilprobe holds the resource client of a row type the way a
// generated SDK does, so that quarry's TestStencilsPerRowType can count
// what the client of one more resource costs: the functions the compiler
// stencils for it. Package one holds one resource's client and package two
// holds two.
package stencilprobe

import "github.com/ashtonian/quarry/client/quarryclient"

// Use holds the client of the resource at path, T its row, its create body
// and its patch. The client is held as an interface, so the compiler emits
// its type's whole method set, as it does for an SDK that passes its
// clients around.
func Use[T any](api *quarryclient.API, path string) []any {
	c, err := quarryclient.NewClient[T, T, T](api, path)
	held := []any{c, err}
	return held
}
