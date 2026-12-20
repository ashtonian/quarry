//go:build unit

package build_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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

	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// The packages a server compiles whatever its transport link no HTTP stack:
// the grammar, the store and the contract (exchange, and rowtag's tags).
// net/http, and crypto/tls with it, belong to quarryhttp. Each provider
// module holds itself to the same.
func TestTransportFreePackages_ImportNoNetHTTP(t *testing.T) {
	quarrytest.RequireNoImport(t, "net/http",
		"github.com/ashtonian/quarry",
		"github.com/ashtonian/quarry/core",
		"github.com/ashtonian/quarry/filter",
		"github.com/ashtonian/quarry/patch",
		"github.com/ashtonian/quarry/exchange",
		"github.com/ashtonian/quarry/exchange/rowtag",
	)
}

// The packages around the provider contract import across it in one
// direction. internal/backend, the requests and sinks the engine and the
// SQL executor share, imports filter, patch, core, observe and the standard
// library alone, and reaches neither the SQL compiler nor the SQL executor,
// so the contract depends on neither. The engine (internal/engine) composes
// requests, compiles the SQL builders' statements through internal/sqlplan
// and runs every request on the SQL executor (internal/sqlexec); the
// executor compiles through internal/sqlplan. The root package is the typed
// surface over the engine, and none of the four reaches it.
func TestLayout_PackagesImportAcrossTheContract(t *testing.T) {
	const (
		root     = modulePath
		engine   = root + "/internal/engine"
		backend  = root + "/internal/backend"
		sqlplan  = root + "/internal/sqlplan"
		sqlexec  = root + "/internal/sqlexec"
		contract = "filter, patch, core, observe and the standard library"
	)
	listed := fixture.PackageImports(t, root, engine, backend, sqlplan, sqlexec)

	for _, imported := range listed[backend].Imports {
		standard := !strings.Contains(strings.Split(imported, "/")[0], ".")
		allowed := []string{root + "/filter", root + "/patch", root + "/core", root + "/observe"}
		assert.True(t, standard || slices.Contains(allowed, imported), "internal/backend imports %s; it may import %s only", imported, contract)
	}
	for pkg, forbidden := range map[string][]string{
		engine:  {root},
		backend: {root, engine, sqlplan, sqlexec},
		sqlplan: {root, engine, sqlexec},
		sqlexec: {root, engine},
	} {
		for _, f := range forbidden {
			assert.NotContains(t, listed[pkg].Deps, f, "%s reaches %s", pkg, f)
		}
	}
	assert.Contains(t, listed[root].Imports, engine, "the root package is the typed surface over internal/engine")
	assert.Subset(t, listed[engine].Imports, []string{backend, sqlplan, sqlexec}, "the engine composes through internal/backend, compiles through internal/sqlplan and runs on internal/sqlexec")
	assert.Contains(t, listed[sqlexec].Imports, sqlplan, "the SQL executor compiles through internal/sqlplan")
}

// A root type that is an alias to, or a defined type over, a type of
// internal/engine hides nothing a caller reads. apidiff does not report a
// field or method that reaches the root through an alias, and a conversion
// ignores struct tags, so neither the release check nor the compiler sees
// one. An alias is to a type with no exported field or method, of its own
// or of its pointer. A defined struct type over the engine's struct of its
// name either has unexported fields and no exported one, its methods
// forwarded in the root, or exported fields alone, each named and tagged as
// the engine's in the engine's order. The plan types stay aliases until
// they move to quarryplan.
func TestSurface_DeclaresWhatACallerReads(t *testing.T) {
	const engine = modulePath + "/internal/engine"
	planTypes := []string{"Statement", "ListPlan", "ReadPlan", "GetPlan", "CreatePlan", "CreateChunk", "UpdatePlan", "UpdateBatchPlan", "UpdateBatchChunk", "DeletePlan", "PlanDescription", "ScanOption"}
	fset := token.NewFileSet()
	imports := exportImporter(fset, modulePackages(t))
	root, err := imports.Import(modulePath)
	require.NoError(t, err)
	inner, err := imports.Import(engine)
	require.NoError(t, err)

	var aliases, opaque, mirrored, violations []string
	for _, name := range root.Scope().Names() {
		declared, ok := root.Scope().Lookup(name).(*types.TypeName)
		if !ok || !declared.Exported() {
			continue
		}
		if declared.IsAlias() {
			target, ok := types.Unalias(declared.Type()).(*types.Named)
			if !ok {
				continue
			}
			origin := target.Obj().Pkg().Path()
			if origin != engine || slices.Contains(planTypes, name) {
				continue
			}
			aliases = append(aliases, name)
			violations = append(violations, readableMembers(name, target)...)
			continue
		}
		twin, ok := inner.Scope().Lookup(name).(*types.TypeName)
		if !ok || twin.IsAlias() {
			continue
		}
		own, ok := declared.Type().Underlying().(*types.Struct)
		if !ok {
			continue
		}
		typeParams := declared.Type().(*types.Named).TypeParams()
		generic := typeParams.Len() > 0
		if generic {
			continue
		}
		theirs, ok := twin.Type().Underlying().(*types.Struct)
		if !ok {
			continue
		}
		converts := types.ConvertibleTo(declared.Type(), twin.Type())
		if !converts {
			violations = append(violations, fmt.Sprintf("%s does not convert to the engine's %s", name, name))
			continue
		}
		if hasUnexportedField(own) {
			opaque = append(opaque, name)
			violations = append(violations, exportedFields(name, own)...)
			continue
		}
		mirrored = append(mirrored, name)
		for i := range own.NumFields() {
			field, tag := own.Field(i).Name(), own.Tag(i)
			twinField, twinTag := theirs.Field(i).Name(), theirs.Tag(i)
			if field != twinField || tag != twinTag {
				violations = append(violations, fmt.Sprintf("%s's field %d is %s `%s`; the engine's is %s `%s`", name, i, field, tag, twinField, twinTag))
			}
		}
	}
	// One of each, so a change in what export data records cannot leave the
	// test checking nothing.
	assert.Contains(t, aliases, "Target", "the aliases to the engine")
	assert.Contains(t, opaque, "ListRequest", "the defined types over the engine's opaque structs")
	assert.Contains(t, mirrored, "Scope", "the structs that mirror the engine's")
	assert.Empty(t, violations, "declare in the root what a caller reads of an engine type")
}

// readableMembers names what a caller reads of target through the root's
// alias name: an exported field, an exported method of target or its
// pointer, or an exported method of an interface.
func readableMembers(name string, target *types.Named) []string {
	var found []string
	switch underlying := target.Underlying().(type) {
	case *types.Struct:
		found = append(found, exportedFields(name, underlying)...)
	case *types.Interface:
		for method := range underlying.Methods() {
			if method.Exported() {
				found = append(found, fmt.Sprintf("the alias %s has the method %s", name, method.Name()))
			}
		}
	}
	methods := types.NewMethodSet(types.NewPointer(target))
	for selection := range methods.Methods() {
		method := selection.Obj()
		if method.Exported() {
			found = append(found, fmt.Sprintf("the alias %s has the method %s", name, method.Name()))
		}
	}
	return found
}

// exportedFields names the exported fields of s, a struct the root declares
// as name.
func exportedFields(name string, s *types.Struct) []string {
	var found []string
	for field := range s.Fields() {
		if field.Exported() {
			found = append(found, fmt.Sprintf("%s has the exported field %s", name, field.Name()))
		}
	}
	return found
}

// hasUnexportedField reports whether s has a field a caller cannot name.
func hasUnexportedField(s *types.Struct) bool {
	for field := range s.Fields() {
		if !field.Exported() {
			return true
		}
	}
	return false
}

// The module's text never formats a type through fmt or reflect.Type's
// String: for a struct type with no name, which a row, a document or one of
// their fields may be, those write every field's tags, values included.
// gowalker.TypeText writes the same type without them. The rule is checked
// on the module's type-checked source rather than on error values, so a site
// no test reaches is held to it too: a reflect.Type operand of a fmt call, a
// %T verb in a constant fmt format, or a call of reflect.Type's String.
func TestSource_FormatsTypesThroughTypeText(t *testing.T) {
	packages := modulePackages(t)
	fset := token.NewFileSet()
	imports := exportImporter(fset, packages)
	var violations []string
	for _, pkg := range packages {
		if pkg.DepOnly || pkg.Module == nil || pkg.Module.Path != modulePath {
			continue
		}
		var files []*ast.File
		for _, name := range pkg.GoFiles {
			file, err := parser.ParseFile(fset, filepath.Join(pkg.Dir, name), nil, parser.SkipObjectResolution)
			require.NoError(t, err)
			files = append(files, file)
		}
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
		conf := types.Config{Importer: imports}
		_, err := conf.Check(pkg.ImportPath, fset, files, info)
		require.NoError(t, err, pkg.ImportPath)
		for _, file := range files {
			ast.Inspect(file, func(n ast.Node) bool {
				why := typeFormatting(n, info)
				if why != "" {
					violations = append(violations, fmt.Sprintf("%s: %s", fset.Position(n.Pos()), why))
				}
				return true
			})
		}
	}
	assert.Empty(t, violations, "format each type through gowalker.TypeText")
}

const modulePath = "github.com/ashtonian/quarry"

// moduleRoot is the module's root directory, from this package's.
const moduleRoot = "../../.."

// listedPackage is the part of `go list -json` the check reads.
type listedPackage struct {
	ImportPath string
	Dir        string
	GoFiles    []string
	Export     string
	DepOnly    bool
	Module     *struct{ Path string }
}

// modulePackages lists the module's packages and their dependencies, each
// with its compiled export data, so the module type-checks against what the
// build compiled.
func modulePackages(t *testing.T) []listedPackage {
	t.Helper()
	readModuleTree(t)
	out := quarrytest.GoOutput(t, "list", "-e", "-export", "-deps", "-json=ImportPath,Dir,GoFiles,Export,DepOnly,Module", moduleRoot+"/...")
	var packages []listedPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg listedPackage
		err := dec.Decode(&pkg)
		if errors.Is(err, io.EOF) {
			return packages
		}
		require.NoError(t, err)
		packages = append(packages, pkg)
	}
}

// exportImporter imports each of packages from the export data the build
// compiled for it.
func exportImporter(fset *token.FileSet, packages []listedPackage) types.Importer {
	exports := make(map[string]string, len(packages))
	for _, pkg := range packages {
		if pkg.Export != "" {
			exports[pkg.ImportPath] = pkg.Export
		}
	}
	imports := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		export, ok := exports[path]
		if !ok {
			err := fmt.Errorf("no export data for %s", path)
			return nil, err
		}
		file, err := os.Open(export)
		return file, err
	})
	return imports
}

// packageDir is a module walk's decision on path, a directory below the
// module root: what go list's ./... skips (hidden and _-prefixed
// directories, testdata, node_modules, which go.mod ignores, and other
// modules) is left out.
func packageDir(path string, entry fs.DirEntry) error {
	name := entry.Name()
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "node_modules" {
		return fs.SkipDir
	}
	_, err := os.Stat(filepath.Join(path, "go.mod"))
	if err == nil {
		return fs.SkipDir
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// readModuleTree reads every directory in which go list's ./... from the
// module root can find a package. go test keys a cached result on what the
// test process opens, not on what the go list subprocess reads: without
// this, a package that no test links would leave the key unchanged and
// replay the last pass.
func readModuleTree(t *testing.T) {
	t.Helper()
	backend := filepath.Join(moduleRoot, "internal", "backend")
	sawBackend := false
	err := filepath.WalkDir(moduleRoot, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() || path == moduleRoot {
			return nil
		}
		if path == backend {
			sawBackend = true
		}
		err = packageDir(path, entry)
		return err
	})
	require.NoError(t, err)
	require.True(t, sawBackend, "the walk starts at the module root, which holds internal/backend")
}

// typeFormatting says how n formats a type, or "" when it does not.
func typeFormatting(n ast.Node, info *types.Info) string {
	switch n := n.(type) {
	case *ast.CallExpr:
		fn := calledFunc(n, info)
		matched := fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != "fmt"
		if matched {
			return ""
		}
		sig, _ := fn.Type().(*types.Signature)
		for i, arg := range n.Args {
			typeOf := info.TypeOf(arg)
			if isReflectType(typeOf) {
				formatting := fmt.Sprintf("fmt.%s formats a reflect.Type", fn.Name())
				return formatting
			}
			matched = sig == nil || i >= sig.Params().Len() || sig.Params().At(i).Name() != "format"
			if matched {
				continue
			}
			value := info.Types[arg].Value
			matched = value != nil && value.Kind() == constant.String && hasTypeVerb(constant.StringVal(value))
			if matched {
				formatting := fmt.Sprintf("fmt.%s formats with %%T", fn.Name())
				return formatting
			}
		}
	case *ast.SelectorExpr:
		sel := info.Selections[n]
		matched := sel != nil && sel.Kind() != types.FieldVal && sel.Obj().Name() == "String" && isReflectType(sel.Recv())
		if matched {
			return "reflect.Type.String"
		}
	}
	return ""
}

func calledFunc(call *ast.CallExpr, info *types.Info) *types.Func {
	var id *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		id = fun
	case *ast.SelectorExpr:
		id = fun.Sel
	default:
		return nil
	}
	fn, _ := info.Uses[id].(*types.Func)
	return fn
}

func isReflectType(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	matched := obj.Pkg() != nil && obj.Pkg().Path() == "reflect" && obj.Name() == "Type"
	return matched
}

// hasTypeVerb reports a %T verb in a fmt format.
func hasTypeVerb(format string) bool {
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		for i < len(format) && strings.IndexByte("+-# 0123456789.*[]", format[i]) >= 0 {
			i++
		}
		if i < len(format) && format[i] == 'T' {
			return true
		}
	}
	return false
}
