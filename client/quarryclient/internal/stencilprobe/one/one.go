// Package one holds the client of one resource (stencilprobe).
package one

import (
	"github.com/ashtonian/quarry/client/quarryclient"
	"github.com/ashtonian/quarry/client/quarryclient/internal/stencilprobe"
)

type item struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Use holds the client of the package's row type on api (stencilprobe.Use).
func Use(api *quarryclient.API) [][]any {
	held := [][]any{stencilprobe.Use[item](api, "items")}
	return held
}
