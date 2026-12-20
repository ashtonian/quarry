//go:build unit

package fixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	// Linked so that a change to what any of them imports changes the test
	// binary: go test's cache does not see what the go list subprocess reads.
	_ "github.com/ashtonian/quarry"
	_ "github.com/ashtonian/quarry/core"
	_ "github.com/ashtonian/quarry/exchange"
	_ "github.com/ashtonian/quarry/exchange/rowtag"
	_ "github.com/ashtonian/quarry/filter"
	_ "github.com/ashtonian/quarry/internal/backend"
	_ "github.com/ashtonian/quarry/internal/sqlexec"
	_ "github.com/ashtonian/quarry/internal/sqlplan"
	_ "github.com/ashtonian/quarry/patch"

	"github.com/ashtonian/quarry/internal/quarrytest"
)

// ImportedPackage is what go list reports of a package's imports: its
// direct imports and every package it imports, transitively.
type ImportedPackage struct {
	ImportPath string
	Imports    []string
	Deps       []string
}

// PackageImports is what go list reports of pkgs' imports, by import path.
func PackageImports(t *testing.T, pkgs ...string) map[string]ImportedPackage {
	t.Helper()
	out := quarrytest.GoOutput(t, append([]string{"list", "-json"}, pkgs...)...)
	listed := make(map[string]ImportedPackage, len(pkgs))
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p ImportedPackage
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		listed[p.ImportPath] = p
	}
	for _, pkg := range pkgs {
		require.Contains(t, listed, pkg, "go list named the package")
	}
	return listed
}
