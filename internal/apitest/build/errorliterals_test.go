//go:build unit

package build_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	pathpkg "path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errorPackagePath is the import path an Error is named through.
const errorPackagePath = "github.com/ashtonian/quarry/quarryerr"

// Every request error is built by quarryerr.NewError, so none picks its own
// shape: the module's Go files, tests and every build tag included, hold no
// composite literal of quarryerr.Error outside quarryerr itself. Other modules
// (client, the example server) are their own.
func TestSource_BuildsErrorsThroughNewError(t *testing.T) {
	fset := token.NewFileSet()
	var literals []string
	declaring := filepath.Join(moduleRoot, "quarryerr")
	err := filepath.WalkDir(moduleRoot, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == moduleRoot {
			return nil
		}
		if path == declaring {
			// quarryerr defines the type.
			return fs.SkipDir
		}
		if entry.IsDir() {
			err = packageDir(path, entry)
			return err
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, pos := range parseErrorLiterals(file) {
			literals = append(literals, fset.Position(pos).String())
		}
		return nil
	})
	require.NoError(t, err)
	assert.Empty(t, literals, "build each Error with quarryerr.NewError")
}

// parseErrorLiterals are the positions of file's composite literals of
// quarryerr.Error: whatever quarryerr's import is named, unqualified under a dot
// import, and as the elided element of a slice, array or map literal.
func parseErrorLiterals(file *ast.File) []token.Pos {
	qualifiers := map[string]bool{}
	unqualified := false
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path != errorPackagePath {
			continue
		}
		name := pathpkg.Base(path)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name == "." {
			unqualified = true
		}
		qualifiers[name] = true
	}
	isCodedError := func(t ast.Expr) bool {
		star, ok := t.(*ast.StarExpr)
		if ok {
			t = star.X
		}
		switch t := t.(type) {
		case *ast.SelectorExpr:
			x, ok := t.X.(*ast.Ident)
			isCodedError := ok && qualifiers[x.Name] && t.Sel.Name == "Error"
			return isCodedError
		case *ast.Ident:
			isCodedError := unqualified && t.Name == "Error"
			return isCodedError
		}
		return false
	}
	var found []token.Pos
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if lit.Type != nil && isCodedError(lit.Type) {
			found = append(found, lit.Pos())
			return true
		}
		var elem ast.Expr
		switch t := lit.Type.(type) {
		case *ast.ArrayType:
			elem = t.Elt
		case *ast.MapType:
			elem = t.Value
		}
		if elem == nil || !isCodedError(elem) {
			return true
		}
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if ok {
				e = kv.Value
			}
			u, ok := e.(*ast.UnaryExpr)
			if ok && u.Op == token.AND {
				e = u.X
			}
			inner, ok := e.(*ast.CompositeLit)
			if ok && inner.Type == nil {
				found = append(found, inner.Pos())
			}
		}
		return true
	})
	return found
}

// The guard finds each spelling of a literal, so a passing walk means there
// is none, and finds none in what builds or names the type.
func TestErrorLiterals_FindsEverySpelling(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want int
	}{
		{"pointer", `import "github.com/ashtonian/quarry/quarryerr"; var _ = &quarryerr.Error{Code: "E2071"}`, 1},
		{"value", `import "github.com/ashtonian/quarry/quarryerr"; var _ = quarryerr.Error{}`, 1},
		{"renamed import", `import c "github.com/ashtonian/quarry/quarryerr"; var _ = &c.Error{}`, 1},
		{"dot import", `import . "github.com/ashtonian/quarry/quarryerr"; var _ = Error{}`, 1},
		{"elided slice elements", `import "github.com/ashtonian/quarry/quarryerr"; var _ = []*quarryerr.Error{{}, {Code: "E2071"}}`, 2},
		{"elided map values", `import "github.com/ashtonian/quarry/quarryerr"; var _ = map[string]quarryerr.Error{"a": {}}`, 1},
		{"constructor", `import "github.com/ashtonian/quarry/quarryerr"; var _ = quarryerr.NewError(quarryerr.CodeUnknownField, "m")`, 0},
		{"slice of errors", `import "github.com/ashtonian/quarry/quarryerr"; var pe *quarryerr.Error; var _ = []*quarryerr.Error{pe}`, 0},
		{"another package's Error", `import "example.com/other"; var _ = &other.Error{}`, 0},
		{"unqualified without a dot import", `var _ = &Error{}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x; "+tt.src, parser.SkipObjectResolution)
			require.NoError(t, err)
			assert.Len(t, parseErrorLiterals(file), tt.want)
		})
	}
}
