//go:build integration

package corpus_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests of the corpus's packages are external packages (corpus_test,
// plans_test), and what they check exported (CheckCapabilityMatrix): a test
// file in a package of the corpus makes every load of that package with its
// tests (go test, go vet, staticcheck, golangci-lint) compile it twice at
// once, the test variant beside the package the providers' tests import,
// and the corpus's packages are the module's largest compiles.
func TestTestsAreExternal(t *testing.T) {
	var files []string
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, files)
	fset := token.NewFileSet()
	for _, name := range files {
		var f *ast.File
		f, err = parser.ParseFile(fset, name, nil, parser.PackageClauseOnly)
		require.NoError(t, err, name)
		assert.True(t, strings.HasSuffix(f.Name.Name, "_test"),
			"%s: declare a test of the corpus in an external package, exporting what it checks, not in package %s", name, f.Name.Name)
	}
}
