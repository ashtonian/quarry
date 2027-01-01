//go:build unit

package quarrygen

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/quarrygen/testdata/shapes"
)

type imports struct {
	models *types.Package
	std    types.Importer
}

func (i imports) Import(path string) (*types.Package, error) {
	modelsPath := i.models.Path()
	if path == modelsPath {
		return i.models, nil
	}
	pkg, err := i.std.Import(path)
	return pkg, err
}

func TestGeneratedCatalog(t *testing.T) {
	data, err := os.ReadFile("../testdata/filter_conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct{ Schemas map[string]json.RawMessage }
	err = json.Unmarshal(data, &corpus)
	if err != nil {
		t.Fatal(err)
	}
	patchData, err := os.ReadFile("../testdata/patch_conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var patchCorpus struct{ Schema json.RawMessage }
	err = json.Unmarshal(patchData, &patchCorpus)
	if err != nil {
		t.Fatal(err)
	}
	corpus.Schemas["conf_patches"] = patchCorpus.Schema
	corpus.Schemas["schema_only"] = json.RawMessage(`{"version":2,"resource":"schema_only"}`)
	// path_devices expands paths through its commands; flat_devices, the
	// same relation, does not.
	commands := `"filter":{"fields":{"commands":{"name":"commands","data_type":"array","expandable":true,"expand_limit":20,"relation":{"kind":"has_many","target":"path_commands"}}}}`
	corpus.Schemas["path_devices"] = json.RawMessage(`{"version":2,"resource":"path_devices",` + commands +
		`,"list":{"default_page_size":50,"max_page_size":200,"max_expand_rows":500,"expand_depth":2}}`)
	corpus.Schemas["flat_devices"] = json.RawMessage(`{"version":2,"resource":"flat_devices",` + commands + `}`)
	corpus.Schemas["path_commands"] = json.RawMessage(`{"version":2,"resource":"path_commands"}`)
	corpus.Schemas["grouped_rows"] = json.RawMessage(`{"version":2,"resource":"grouped_rows","filter":{"fields":{` +
		`"at":{"name":"at","data_type":"timestamp","groupable":true,"aggregates":["count","min","max"]},` +
		`"qty":{"name":"qty","data_type":"int","groupable":true}}}}`)
	var list []json.RawMessage
	rows := map[string]string{"conf_tags": "example.org/f.ConfTags"}
	for _, name := range slices.Sorted(maps.Keys(corpus.Schemas)) {
		list = append(list, corpus.Schemas[name])
		rows[name] = "example.org/f." + identifier(name)
	}
	wire, err := json.Marshal(map[string]any{"schemas": list})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err = WriteSchema(dir, wire, rows)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	std := catalogImporter(t, fset)
	models := types.NewPackage("example.org/f", "model")
	for name := range rows {
		decl := types.NewTypeName(token.NoPos, models, identifier(name), nil)
		types.NewNamed(decl, types.NewStruct(nil, nil), nil)
		models.Scope().Insert(decl)
	}
	models.MarkComplete()
	conf := types.Config{Importer: imports{models: models, std: std}}
	for _, tt := range []struct {
		name, catalog, expr string
		valid               bool
	}{
		{"schema without fields", "schema_onlyq", "_ = Patch{}", true},
		{"declared operators", "conf_entitiesq", `Name.OptionalLike(nil); Count.Gte(0); Tags.Some(Tags.Element().Eq("x"))`, true},
		{"declared relation target", "conf_entitiesq", `Parts.None(client.NewText[pkg0.Parts]("state").Eq("ok"))`, true},
		{"wrong relation target", "conf_entitiesq", `Parts.None(Name.Eq("x"))`, false},
		{"missing field", "conf_entitiesq", `Absent.Eq(1)`, false},
		{"value type", "conf_entitiesq", `Count.Eq("3")`, false},
		{"disallowed operator", "conf_entitiesq", `Status.Like("x%")`, false},
		{"wrong resource", "conf_entitiesq", `_ = client.ListParams[pkg0.Parts]{Filter:Name.Eq("x")}`, false},
		{"write-only array", "conf_patchesq", `Tags.Append("red"); Members.Add("one"); Members.Replace("two"); Members.Remove("one")`, true},
		{"wrong member key", "conf_patchesq", `Members.Add(100)`, false},
		{"merge document", "conf_patchesq", `_ = Patch{Name: client.Set("new")}`, true},
		{"relation outside merge", "conf_patchesq", `_ = Patch{Members: client.Set([]string{"x"})}`, false},
		{"undeclared append", "conf_entitiesq", `Tags.Append("x")`, false},
		{"path through a relation", "path_devicesq", `var _ client.ExpandField[pkg0.PathDevices] = Commands.Then(client.ExpandField[pkg0.PathCommands]("receipts"))`, true},
		{"path through another row's relation", "path_devicesq", `_ = Commands.Then(client.ExpandField[pkg0.PathDevices]("receipts"))`, false},
		{"path where the resource expands none", "flat_devicesq", `_ = Commands.Then(client.ExpandField[pkg0.PathCommands]("receipts"))`, false},
		{"declared grouping and aggregates", "conf_entitiesq", `_ = client.ListParams[pkg0.ConfEntities]{GroupBy: []string{Status.Group()}, Aggregate: []string{Price.Count(), Price.Sum(), Price.Avg(), Price.Min(), Price.Max()}}`, true},
		{"undeclared grouping", "conf_entitiesq", `_ = Name.Group()`, false},
		{"undeclared aggregate", "conf_entitiesq", `_ = Status.Sum()`, false},
		{"calendar and width buckets", "grouped_rowsq", `_ = []string{At.Bucket(client.UnitDay), Qty.Bucket("10"), At.Min()}`, true},
		{"a width for a calendar bucket", "grouped_rowsq", `width := "10"; _ = At.Bucket(width)`, false},
		{"a unit for a width bucket", "grouped_rowsq", `_ = Qty.Bucket(client.UnitDay)`, false},
		{"an aggregate its type lacks", "grouped_rowsq", `_ = At.Sum()`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, tt.catalog, "catalog_gen.go")
			file, readErr := parser.ParseFile(fset, path, nil, 0)
			if readErr != nil {
				t.Fatal(readErr)
			}
			src := "package " + tt.catalog + "\nimport client \"" + clientPath + "\"\nimport pkg0 \"example.org/f\"\nvar _ client.Cond[pkg0.Parts]\nfunc _(){" + tt.expr + "}"
			snippet, parseErr := parser.ParseFile(fset, "snippet.go", src, 0)
			if parseErr != nil {
				t.Fatal(parseErr)
			}
			_, checkErr := conf.Check("example.org/"+tt.catalog, fset, []*ast.File{file, snippet}, nil)
			if (checkErr == nil) != tt.valid {
				t.Fatalf("type checking %s: %v", tt.expr, checkErr)
			}
		})
	}
	// Go compiles a generic type's whole method set again for each row type
	// that names it, so a catalog builds its conditions through client's
	// functions of no row type and names a row only in the types that mark
	// what is the row's.
	t.Run("no handle type over a row type", func(t *testing.T) {
		catalogs, globErr := filepath.Glob(filepath.Join(dir, "*", "catalog_gen.go"))
		if globErr != nil {
			t.Fatal(globErr)
		}
		if len(catalogs) != len(list) {
			t.Fatalf("%d catalogs written for %d schemas", len(catalogs), len(list))
		}
		for _, path := range catalogs {
			catalog := filepath.Base(filepath.Dir(path))
			file, readErr := parser.ParseFile(fset, path, nil, 0)
			if readErr != nil {
				t.Fatal(readErr)
			}
			info := &types.Info{Instances: map[*ast.Ident]types.Instance{}}
			_, checkErr := conf.Check("example.org/"+catalog, fset, []*ast.File{file}, info)
			if checkErr != nil {
				t.Fatalf("type checking %s: %v", catalog, checkErr)
			}
			for ident, instance := range info.Instances {
				named := clientTypesOver(instance.Type, models)
				for _, handle := range named {
					methods := handle.NumMethods()
					if methods > 1 {
						t.Errorf("%s: %s names %s, whose %d methods compile again for the row type", catalog, ident.Name, handle, methods)
					}
				}
			}
		}
	})
}

// clientTypesOver are the instantiated types of quarry/client that typ
// names, as itself, its element or a parameter or result of its, with a
// type of rows among their type arguments.
func clientTypesOver(typ types.Type, rows *types.Package) []*types.Named {
	switch of := typ.(type) {
	case *types.Pointer:
		elem := of.Elem()
		named := clientTypesOver(elem, rows)
		return named
	case *types.Slice:
		elem := of.Elem()
		named := clientTypesOver(elem, rows)
		return named
	case *types.Signature:
		var named []*types.Named
		for _, tuple := range []*types.Tuple{of.Params(), of.Results()} {
			for v := range tuple.Variables() {
				inner := clientTypesOver(v.Type(), rows)
				named = append(named, inner...)
			}
		}
		return named
	case *types.Named:
		var named []*types.Named
		overRow := false
		for arg := range of.TypeArgs().Types() {
			inner := clientTypesOver(arg, rows)
			named = append(named, inner...)
			argNamed, isNamed := arg.(*types.Named)
			if !isNamed {
				continue
			}
			argPkg := argNamed.Obj().Pkg()
			if argPkg == rows {
				overRow = true
			}
		}
		pkg := of.Obj().Pkg()
		if !overRow || pkg == nil {
			return named
		}
		path := pkg.Path()
		if path == clientPath {
			named = append(named, of)
		}
		return named
	}
	return nil
}

type localRow struct {
	OwnerID string `json:"owner_id" db:"owner_id"`
	ID      string `json:"id" db:"id" quarry:"filter"`
	Name    string `json:"name" db:"name" quarry:"filter,patch"`
}

func TestOwnPackage(t *testing.T) {
	def, err := quarry.Define[localRow]("local_rows")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	err = (Options{OwnPackage: true}).Write(dir, def.Declaration())
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	filename := filepath.Join(dir, "catalog_gen.go")
	file, err := parser.ParseFile(fset, filename, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if file.Name.Name != "quarrygen" {
		t.Fatalf("package %s", file.Name.Name)
	}
	src, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	generated := string(src)
	for _, tt := range []struct {
		name, fragment string
		want           bool
	}{
		{"fields", "var Fields struct", true}, {"local row", "client.Cond[localRow]", true},
		{"patch field", "Name client.Nullable[string]", true}, {"read only", "ID client.Nullable", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := strings.Contains(generated, tt.fragment)
			if got != tt.want {
				t.Errorf("generated contains %q: %t", tt.fragment, got)
			}
		})
	}
}

type localOwner struct {
	ID string `json:"id" db:"id" quarry:"filter"`
}

func TestModelOwnPackageSelection(t *testing.T) {
	rows, err := quarry.Define[localRow]("local_rows")
	if err != nil {
		t.Fatal(err)
	}
	owners, err := quarry.Define[localOwner]("local_owners")
	if err != nil {
		t.Fatal(err)
	}
	reference := quarry.BelongsTo(owners, "owner_id")
	relation := quarry.Related(rows, "owner", reference)
	graph, err := quarry.NewModel(relation)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	opts := Options{OwnPackage: true}
	err = opts.WriteModel(dir, graph, rows)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "catalog_gen.go")
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got := string(src)
	if !strings.Contains(got, "Is(v client.Cond[localOwner]) client.Cond[localRow]") {
		t.Fatal("selected catalog does not take its related model row")
	}
	outside, err := quarry.Define[localRow]("unrelated_rows")
	if err != nil {
		t.Fatal(err)
	}
	err = opts.WriteModel(dir, graph, outside)
	if err == nil {
		t.Fatal("accepted a definition outside the model")
	}
}

// moduleDir is a directory of the quarry module the go command can run in: a
// writable consumer directory when the tests run from a module archive.
func moduleDir(t *testing.T) string {
	t.Helper()
	workspace := os.Getenv("GOWORK")
	if workspace != "off" {
		root, err := filepath.Abs("..")
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	dir := t.TempDir()
	mod, err := os.ReadFile("../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(filepath.Join(dir, "go.mod"), mod, 0600)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// A generated SDK writes a list of bytes' values as the server reads a list.
func TestGeneratedCatalog_ListsOfAByteType(t *testing.T) {
	const modulePath = "github.com/ashtonian/quarry/"
	schema := []byte(`{"version":2,"resource":"levels","filter":{"fields":{` +
		`"level":{"name":"level","data_type":"int","number_kind":"uint8","operators":["eq","in","nin"]},` +
		`"levels":{"name":"levels","data_type":"array","elem":"int","number_kind":"uint8","operators":["contains"]}}}}`)
	written := t.TempDir()
	rows := map[string]string{"levels": modulePath + "bytelists/model.Row"}
	err := WriteSchema(written, schema, rows)
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{
		"model/model.go": "package model\n\ntype Row struct{}\n",
		"main.go": `package main

import (
	"encoding/json"
	"fmt"

	"` + modulePath + `bytelists/levelsq"
)

func main() {
	data, err := json.Marshal([]any{levelsq.Level.Eq(1), levelsq.Level.In(1, 2), levelsq.Level.In(), levelsq.Level.Nin(3), levelsq.Levels.Contains(1, 2)})
	fmt.Print(string(data), err)
}
`,
	}
	module := moduleDir(t)
	program := filepath.Join(module, "bytelists")
	files := map[string]string{filepath.Join(program, "levelsq", "catalog_gen.go"): filepath.Join(written, "levelsq", "catalog_gen.go")}
	for name, source := range sources {
		path := filepath.Join(written, filepath.Base(name))
		err = os.WriteFile(path, []byte(source), 0600)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Join(program, name)] = path
	}
	overlay, err := json.Marshal(map[string]any{"Replace": files})
	if err != nil {
		t.Fatal(err)
	}
	overlayPath := filepath.Join(written, "overlay.json")
	err = os.WriteFile(overlayPath, overlay, 0600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "run", "-overlay", overlayPath, "./bytelists")
	cmd.Dir = module
	// The go command's own messages are not the program's output.
	var messages strings.Builder
	cmd.Stderr = &messages
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("running the generated catalog: %v: %s", err, messages.String())
	}
	const want = `[{"level":{"$eq":1}},{"level":{"$in":[1,2]}},{"level":{"$in":[]}},{"level":{"$nin":[3]}},{"levels":{"$contains":[1,2]}}]<nil>`
	got := string(output)
	if got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func catalogImporter(t *testing.T, fset *token.FileSet) types.Importer {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-export", "-f", "{{.ImportPath}}={{.Export}}", clientPath)
	cmd.Dir = moduleDir(t)
	exports, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("reading Go export data: %v: %s", err, exports)
	}
	archives := map[string]string{}
	for line := range strings.SplitSeq(string(exports), "\n") {
		path, archive, _ := strings.Cut(line, "=")
		archives[path] = archive
	}
	lookup := func(path string) (io.ReadCloser, error) { f, openErr := os.Open(archives[path]); return f, openErr }
	std := importer.ForCompiler(fset, "gc", lookup)
	return std
}

func TestDefinitionCatalogTypes(t *testing.T) {
	nameTag := core.WithFieldNameTag("bson")
	generator := core.WithGeneratorOptions(nameTag)
	options := quarry.ParserOptions(generator)
	def, err := quarry.Define[shapes.Row]("rows", options)
	if err != nil {
		t.Fatal(err)
	}
	const modelPath = "github.com/ashtonian/quarry/quarrygen/testdata/shapes"
	const useCatalog = `package %[1]s
%[2]s
import client "%[3]s"
func use(row %[4]sRow) {
	_ = Patch{Spec: client.Set(row.Document), Stamped: client.Set(row.Stamped), Archive: client.Set(row.Archive), Inline: client.Set(row.Inline)}
	%[5]sParts.Some(%[5]sParts.Member_Contains().Eq("x"))
	%[5]sSpec.Eq(row.Document)
	%[5]sInline.Eq(row.Inline)
	%[5]sTags.Some(%[5]sTags.Element().Eq("a"))
	%[5]sTagsValue.Eq("a")
	_ = []client.Operation{%[5]sMarks.Append("a"), %[5]sEvents.Append(map[string]any{"kind": "start"}), %[5]sRaw.Append(1)}
}`
	for _, tt := range []struct {
		name, pkg, subdir, modelImport, qualifier, handles string
		own                                                bool
	}{
		{"sibling", "rowsq", "rowsq", `import model "` + modelPath + `"`, "model.", "", false},
		{"own", "shapes", "", "", "", "Fields.", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			opts := Options{OwnPackage: tt.own}
			writeErr := opts.Write(dir, def.Declaration())
			if writeErr != nil {
				t.Fatal(writeErr)
			}
			fset := token.NewFileSet()
			std := catalogImporter(t, fset)
			modelFile, parseErr := parser.ParseFile(fset, "testdata/shapes/row.go", nil, 0)
			if parseErr != nil {
				t.Fatal(parseErr)
			}
			config := types.Config{Importer: std}
			files := []*ast.File{modelFile}
			if !tt.own {
				models, checkErr := config.Check(modelPath, fset, files, nil)
				if checkErr != nil {
					t.Fatal(checkErr)
				}
				config.Importer = imports{models: models, std: std}
				files = nil
			}
			file := filepath.Join(dir, tt.subdir, "catalog_gen.go")
			generated, parseErr := parser.ParseFile(fset, file, nil, 0)
			if parseErr != nil {
				t.Fatal(parseErr)
			}
			source := fmt.Sprintf(useCatalog, tt.pkg, tt.modelImport, clientPath, tt.qualifier, tt.handles)
			use, parseErr := parser.ParseFile(fset, "use.go", source, 0)
			if parseErr != nil {
				t.Fatal(parseErr)
			}
			files = append(files, generated, use)
			_, checkErr := config.Check("example.org/"+tt.pkg, fset, files, nil)
			if checkErr != nil {
				t.Fatal(checkErr)
			}
		})
	}
}

// A document array's elements may declare a member under any name its handle
// gives a method of its own, whether or not the array takes that method: the
// catalog compiles, the member under a name of its own.
func TestDefinitionCatalog_MembersNamedAsTheHandlesMethods(t *testing.T) {
	def, err := quarry.Define[shapes.Crowded]("crowded")
	require.NoError(t, err)
	dir := t.TempDir()
	opts := Options{OwnPackage: true}
	require.NoError(t, opts.Write(dir, def.Declaration()))

	fset := token.NewFileSet()
	generated := filepath.Join(dir, "catalog_gen.go")
	var files []*ast.File
	for _, name := range []string{"testdata/shapes/crowded.go", generated} {
		file, parseErr := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, parseErr)
		files = append(files, file)
	}
	config := types.Config{Importer: catalogImporter(t, fset)}
	pkg, err := config.Check("example.org/shapes", fset, files, nil)
	require.NoError(t, err)

	handles, ok := pkg.Scope().Lookup("Fields").Type().Underlying().(*types.Struct)
	require.True(t, ok)
	appends := map[string]bool{}
	for handle := range handles.Fields() {
		field := handle.Name()
		if field == "ID" {
			continue
		}
		methods := types.NewMethodSet(handle.Type())
		for selection := range methods.Methods() {
			method := selection.Obj().Name()
			if strings.HasPrefix(method, "Member_") {
				continue
			}
			named := methods.Lookup(pkg, "Member_"+method)
			assert.NotNil(t, named, "shapes.Step declares no member named as %s.%s", field, method)
			if method == "Append" {
				appends[field] = true
			}
		}
	}
	assert.Equal(t, map[string]bool{"Steps": true}, appends)
}

func TestCatalogPublication_ReportsALateFailure(t *testing.T) {
	dir := t.TempDir()
	var files []catalogFile
	for _, name := range []string{"one", "two"} {
		dest := filepath.Join(dir, name, "catalog_gen.go")
		file, err := stageCatalog(dest, []byte(header+"package "+name+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	err := os.Remove(files[1].temp)
	if err != nil {
		t.Fatal(err)
	}
	err = publishCatalogs(files)
	if err == nil {
		t.Fatal("published a missing staged catalog")
	}
	message := err.Error()
	if !strings.Contains(message, "after replacing 1 of 2 catalogs") || !strings.Contains(message, files[1].dest) {
		t.Fatalf("missing publication context: %v", err)
	}
	_, err = os.Stat(files[0].dest)
	if err != nil {
		t.Fatal(err)
	}
}
