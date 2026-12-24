// Package two declares the catalogs of two row types (handles): one's, and
// another of a shape of its own, as each of an application's row types is.
package two

import "github.com/ashtonian/quarry/internal/stencilprobe/handles"

type item struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type order struct {
	ID    string  `json:"id"`
	Total float64 `json:"total"`
	Open  bool    `json:"open"`
}

// Use holds the catalogs of the package's row types (handles.Use).
func Use() [][]any {
	held := [][]any{handles.Use[item](), handles.Use[order]()}
	return held
}
