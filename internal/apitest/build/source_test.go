//go:build unit

package build_test

import (
	"bytes"
	"cmp"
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
	_ "github.com/ashtonian/quarry/core/corevalue"
	_ "github.com/ashtonian/quarry/exchange"
	_ "github.com/ashtonian/quarry/exchange/rowtag"
	_ "github.com/ashtonian/quarry/filter"
	_ "github.com/ashtonian/quarry/filter/filtermem"
	_ "github.com/ashtonian/quarry/filter/filtersql"
	_ "github.com/ashtonian/quarry/internal/backend"
	_ "github.com/ashtonian/quarry/internal/corebase"
	_ "github.com/ashtonian/quarry/internal/coretext"
	_ "github.com/ashtonian/quarry/internal/sqlexec"
	_ "github.com/ashtonian/quarry/internal/sqlplan"
	_ "github.com/ashtonian/quarry/internal/violation"
	_ "github.com/ashtonian/quarry/patch"
	_ "github.com/ashtonian/quarry/quarryerr"
	_ "github.com/ashtonian/quarry/quarryplan"
	_ "github.com/ashtonian/quarry/rowtype"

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
		"github.com/ashtonian/quarry/filter/filtersql",
		"github.com/ashtonian/quarry/filter/filtermem",
		"github.com/ashtonian/quarry/patch",
		"github.com/ashtonian/quarry/exchange",
		"github.com/ashtonian/quarry/exchange/rowtag",
	)
}

// The packages around the provider contract import across it in one
// direction. internal/backend, the requests and sinks the engine and the SQL
// executor share, imports filter, filter/filtersql, patch, core, quarryerr,
// observe and the standard library alone, and reaches neither the SQL
// compiler nor the SQL executor, so the contract depends on neither. The
// engine (internal/engine) composes requests, compiles the SQL builders'
// statements through internal/sqlplan and runs every request on the SQL
// executor (internal/sqlexec); the executor compiles through
// internal/sqlplan. internal/violation, which tells both what a database's
// refusal names, stands on the contract alone. The root package is the typed surface over the engine,
// and none of the five reaches it. quarryplan, the SQL builders, is a typed
// surface beside the root: it imports the root and the engine, and reaches
// the engine's parts through the engine. exchange and its rowtag taggers do
// the same; quarrytest, which exchange's own tests use, binds through the
// engine's registry and so never imports exchange.
func TestLayout_PackagesImportAcrossTheContract(t *testing.T) {
	const (
		root     = modulePath
		engine   = root + "/internal/engine"
		backend  = root + "/internal/backend"
		sqlplan  = root + "/internal/sqlplan"
		sqlexec  = root + "/internal/sqlexec"
		violates = root + "/internal/violation"
		plans    = root + "/quarryplan"
		exchange = root + "/exchange"
		rowtag   = root + "/exchange/rowtag"
		helpers  = root + "/internal/quarrytest"
		contract = "filter, filter/filtersql, patch, core, quarryerr, observe and the standard library"
	)
	listed := fixture.PackageImports(t, root, engine, backend, violates, sqlplan, sqlexec, plans, exchange, rowtag, helpers)

	for _, imported := range listed[backend].Imports {
		standard := !strings.Contains(strings.Split(imported, "/")[0], ".")
		allowed := []string{root + "/filter", root + "/filter/filtersql", root + "/patch", root + "/core", root + "/quarryerr", root + "/observe"}
		assert.True(t, standard || slices.Contains(allowed, imported), "internal/backend imports %s; it may import %s only", imported, contract)
	}
	for pkg, forbidden := range map[string][]string{
		engine:   {root},
		backend:  {root, engine, violates, sqlplan, sqlexec},
		violates: {root, engine, sqlplan, sqlexec},
		sqlplan:  {root, engine, sqlexec},
		sqlexec:  {root, engine},
	} {
		for _, f := range forbidden {
			assert.NotContains(t, listed[pkg].Deps, f, "%s reaches %s", pkg, f)
		}
	}
	assert.Contains(t, listed[root].Imports, engine, "the root package is the typed surface over internal/engine")
	assert.Subset(t, listed[engine].Imports, []string{backend, sqlplan, sqlexec}, "the engine composes through internal/backend, compiles through internal/sqlplan and runs on internal/sqlexec")
	assert.Contains(t, listed[sqlexec].Imports, sqlplan, "the SQL executor compiles through internal/sqlplan")
	for _, surface := range []string{plans, exchange, rowtag} {
		assert.Subset(t, listed[surface].Imports, []string{root, engine}, "%s is a typed surface over internal/engine, beside the root", surface)
		for _, part := range []string{backend, sqlplan, sqlexec} {
			assert.NotContains(t, listed[surface].Imports, part, "%s imports %s; it reaches the engine's parts through the engine", surface, part)
		}
	}
	assert.NotContains(t, listed[helpers].Deps, exchange, "quarrytest reaches exchange, whose own tests import quarrytest")
}

// The filter grammar reaches neither of its backends, and neither backend
// reaches the other: a program that parses requests links no SQL builder and
// no evaluator, and each backend stands on the grammar alone.
func TestLayout_FilterBackendsStandOnTheGrammar(t *testing.T) {
	const (
		grammar = modulePath + "/filter"
		sql     = modulePath + "/filter/filtersql"
		mem     = modulePath + "/filter/filtermem"
	)
	listed := fixture.PackageImports(t, grammar, sql, mem)

	assert.NotContains(t, listed[grammar].Deps, sql, "filter reaches filter/filtersql; the grammar renders no SQL")
	assert.NotContains(t, listed[grammar].Deps, mem, "filter reaches filter/filtermem; the grammar reads no row")
	assert.NotContains(t, listed[sql].Deps, mem, "filter/filtersql reaches filter/filtermem; the SQL builders evaluate no row")
	assert.NotContains(t, listed[mem].Deps, sql, "filter/filtermem reaches filter/filtersql; the evaluator renders no SQL")
}

// The patch grammar reaches no SQL, its own renderer's or the filter
// builders': a program that parses patches, or applies them to rows it holds,
// links none, and patch/patchsql stands on the grammar.
func TestLayout_PatchRendersNoSQL(t *testing.T) {
	const grammar = modulePath + "/patch"
	listed := fixture.PackageImports(t, grammar)

	for _, sql := range []string{grammar + "/patchsql", modulePath + "/filter/filtersql", modulePath + "/internal/sqlwrite", modulePath + "/internal/dialect"} {
		assert.NotContains(t, listed[grammar].Deps, sql, "patch reaches %s; the grammar renders no SQL", sql)
	}
}

// The type model's packages import downward only. rowtype, the types a row
// field is declared with, and internal/coretext reach no package of quarry,
// and internal/corebase reaches those two alone. quarryerr, the errors a
// request fails with, reaches internal/coretext and observe alone, so a
// program that only handles quarry's errors links no type model. core
// reaches neither the errors nor core/corevalue, the rules for values, which
// read the model and return plain errors.
func TestLayout_TypeModelPackagesImportDownward(t *testing.T) {
	const (
		root      = modulePath
		coretext  = root + "/internal/coretext"
		corebase  = root + "/internal/corebase"
		core      = root + "/core"
		corevalue = root + "/core/corevalue"
		quarryerr = root + "/quarryerr"
		observe   = root + "/observe"
		rowtype   = root + "/rowtype"
	)
	listed := fixture.PackageImports(t, coretext, corebase, core, corevalue, quarryerr, rowtype)

	reachable := map[string][]string{
		coretext:  nil,
		rowtype:   nil,
		corebase:  {rowtype, coretext},
		quarryerr: {coretext, observe},
	}
	for pkg, allowed := range reachable {
		for _, dep := range listed[pkg].Deps {
			own := dep == root || strings.HasPrefix(dep, root+"/")
			assert.True(t, !own || slices.Contains(allowed, dep), "%s reaches %s", pkg, dep)
		}
	}
	assert.NotContains(t, listed[core].Deps, quarryerr, "core reaches quarryerr; the type model names no error")
	assert.NotContains(t, listed[core].Deps, corevalue, "core reaches core/corevalue; the value rules read the model, never the reverse")
	assert.NotContains(t, listed[corevalue].Deps, quarryerr, "core/corevalue reaches quarryerr; a value rule returns a plain error")
}

// A type the root, quarryplan or exchange declares over a type of
// internal/engine
// hides nothing a caller reads. apidiff does not report a field or method
// that reaches a package through an alias, and a conversion ignores struct
// tags, so neither the release check nor the compiler sees one. An alias is
// to a type with no exported field or method, of its own or of its pointer.
// A struct type declared over the engine's struct of its name (twins) is
// one of three:
//   - opaque: the engine's struct itself, with no exported field, its
//     methods forwarded;
//   - mirrored: exported fields alone, each named, tagged and typed as the
//     engine's, in the engine's order, a type of the package standing for
//     its engine twin;
//   - wrapped: the engine's exported fields, held to the same rule, and one
//     unexported field, inner, a pointer to the engine's struct, which
//     holds the state the exported fields do not (quarryplan's plans).
func TestSurface_DeclaresWhatACallerReads(t *testing.T) {
	fset := token.NewFileSet()
	imports := exportImporter(fset, modulePackages(t))
	inner, err := imports.Import(modulePath + "/internal/engine")
	require.NoError(t, err)
	root, err := imports.Import(modulePath)
	require.NoError(t, err)
	plans, err := imports.Import(modulePath + "/quarryplan")
	require.NoError(t, err)
	exchange, err := imports.Import(modulePath + "/exchange")
	require.NoError(t, err)

	rootSurface := declaredSurface(root, inner, nil)
	planSurface := declaredSurface(plans, inner, map[string]string{"Description": "PlanDescription"})
	exchangeSurface := declaredSurface(exchange, inner, nil)
	// One of each, so a change in what export data records cannot leave the
	// test checking nothing.
	assert.Contains(t, rootSurface.aliases, "Target", "the root's aliases to the engine")
	assert.Contains(t, rootSurface.opaque, "ListRequest", "the root's defined types over the engine's opaque structs")
	assert.Contains(t, rootSurface.mirrored, "Scope", "the root's structs that mirror the engine's")
	assert.Contains(t, planSurface.aliases, "ScanOption", "quarryplan's aliases to the engine")
	assert.Contains(t, planSurface.mirrored, "CreateChunk", "quarryplan's structs that mirror the engine's")
	assert.Contains(t, planSurface.wrapped, "ListPlan", "quarryplan's plans over the engine's")
	assert.Contains(t, exchangeSurface.opaque, "SchemaRegistry", "exchange's defined types over the engine's opaque structs")
	assert.Empty(t, rootSurface.violations, "declare in the root what a caller reads of an engine type")
	assert.Empty(t, planSurface.violations, "declare in quarryplan what a caller reads of an engine type")
	assert.Empty(t, exchangeSurface.violations, "declare in exchange what a caller reads of an engine type")
}

// surface is what a package declares over the engine's types, by case, and
// what breaks the cases' rules.
type surface struct {
	aliases, opaque, mirrored, wrapped, violations []string
}

// declaredSurface sorts pkg's exported types declared over inner's, the
// engine. twins names the engine's type where its name differs from pkg's.
func declaredSurface(pkg, inner *types.Package, twins map[string]string) surface {
	var found surface
	twinOf := func(declared *types.TypeName) *types.TypeName {
		name := cmp.Or(twins[declared.Name()], declared.Name())
		twin, ok := inner.Scope().Lookup(name).(*types.TypeName)
		if !ok || twin.IsAlias() {
			return nil
		}
		return twin
	}
	for _, name := range pkg.Scope().Names() {
		declared, ok := pkg.Scope().Lookup(name).(*types.TypeName)
		if !ok || !declared.Exported() {
			continue
		}
		if declared.IsAlias() {
			target, ok := types.Unalias(declared.Type()).(*types.Named)
			if !ok {
				continue
			}
			targetPkg := target.Obj().Pkg()
			if targetPkg != inner {
				continue
			}
			found.aliases = append(found.aliases, name)
			found.violations = append(found.violations, readableMembers(name, target)...)
			continue
		}
		named := declared.Type().(*types.Named)
		typeParams := named.TypeParams().Len()
		if typeParams > 0 {
			continue
		}
		own, ok := named.Underlying().(*types.Struct)
		if !ok {
			continue
		}
		twin := twinOf(declared)
		if twin == nil {
			continue
		}
		theirs, ok := twin.Type().Underlying().(*types.Struct)
		if !ok {
			continue
		}
		if types.Identical(own, theirs) && hasUnexportedField(own) {
			found.opaque = append(found.opaque, name)
			found.violations = append(found.violations, exportedFields(name, own)...)
			continue
		}
		var hidden []*types.Var
		for field := range own.Fields() {
			if !field.Exported() {
				hidden = append(hidden, field)
			}
		}
		if len(hidden) == 0 {
			found.mirrored = append(found.mirrored, name)
			found.violations = append(found.violations, fieldMismatches(name, own, theirs, false, twinOf)...)
			continue
		}
		found.wrapped = append(found.wrapped, name)
		innerField := types.NewPointer(twin.Type())
		wraps := len(hidden) == 1 && hidden[0].Name() == "inner" && types.Identical(hidden[0].Type(), innerField)
		if !wraps {
			found.violations = append(found.violations, fmt.Sprintf("%s's unexported fields are not one inner %s", name, types.TypeString(innerField, nil)))
		}
		found.violations = append(found.violations, fieldMismatches(name, own, theirs, true, twinOf)...)
	}
	return found
}

// fieldMismatches compares own's exported fields with the fields of
// theirs, the engine twin, in order, by name, tag and type: every field of
// theirs, or only its exported ones when exported is set.
func fieldMismatches(name string, own, theirs *types.Struct, exported bool, twinOf func(*types.TypeName) *types.TypeName) []string {
	type field struct {
		name, tag string
		typ       types.Type
	}
	fields := func(s *types.Struct, exportedOnly bool) []field {
		var listed []field
		for i := range s.NumFields() {
			v := s.Field(i)
			if exportedOnly && !v.Exported() {
				continue
			}
			listed = append(listed, field{name: v.Name(), tag: s.Tag(i), typ: v.Type()})
		}
		return listed
	}
	ours := fields(own, true)
	twins := fields(theirs, exported)
	var found []string
	if len(ours) != len(twins) {
		found = append(found, fmt.Sprintf("%s has %d fields a caller reads; the engine's has %d", name, len(ours), len(twins)))
		return found
	}
	for i := range ours {
		o, e := ours[i], twins[i]
		if o.name != e.name || o.tag != e.tag {
			found = append(found, fmt.Sprintf("%s's field %d is %s `%s`; the engine's is %s `%s`", name, i, o.name, o.tag, e.name, e.tag))
			continue
		}
		if !correspondingTypes(o.typ, e.typ, twinOf) {
			found = append(found, fmt.Sprintf("%s's field %s is a %s; the engine's is a %s", name, o.name, types.TypeString(o.typ, nil), types.TypeString(e.typ, nil)))
		}
	}
	return found
}

// correspondingTypes reports whether own, a field type of a declaring
// package, is theirs, the engine's, or is built the same way from types
// whose engine twins theirs is built from.
func correspondingTypes(own, theirs types.Type, twinOf func(*types.TypeName) *types.TypeName) bool {
	if types.Identical(own, theirs) {
		return true
	}
	switch o := own.(type) {
	case *types.Pointer:
		t, ok := theirs.(*types.Pointer)
		if !ok {
			return false
		}
		corresponds := correspondingTypes(o.Elem(), t.Elem(), twinOf)
		return corresponds
	case *types.Slice:
		t, ok := theirs.(*types.Slice)
		if !ok {
			return false
		}
		corresponds := correspondingTypes(o.Elem(), t.Elem(), twinOf)
		return corresponds
	case *types.Named:
		t, ok := theirs.(*types.Named)
		if !ok {
			return false
		}
		twin := twinOf(o.Obj())
		corresponds := twin != nil && twin == t.Obj()
		return corresponds
	}
	return false
}

// readableMembers names what a caller reads of target through the alias
// name: an exported field, an exported method of target or its pointer, or
// an exported method of an interface.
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

// exportedFields names the exported fields of s, a struct declared as name.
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
