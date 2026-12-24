// Package one declares the catalog of one row type (handles).
package one

import "github.com/ashtonian/quarry/internal/stencilprobe/handles"

type item struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Use holds the catalog of the package's row type (handles.Use).
func Use() [][]any {
	held := [][]any{handles.Use[item]()}
	return held
}
