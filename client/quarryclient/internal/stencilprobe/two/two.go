// Package two holds the clients of two resources (stencilprobe): one's, and
// another whose row has a shape of its own, as each of an SDK's rows has.
package two

import (
	"github.com/ashtonian/quarry/client/quarryclient"
	"github.com/ashtonian/quarry/client/quarryclient/internal/stencilprobe"
)

type item struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type order struct {
	ID    string  `json:"id"`
	Total float64 `json:"total"`
	Open  bool    `json:"open"`
}

// Use holds the clients of the package's row types on api
// (stencilprobe.Use).
func Use(api *quarryclient.API) [][]any {
	held := [][]any{stencilprobe.Use[item](api, "items"), stencilprobe.Use[order](api, "orders")}
	return held
}
