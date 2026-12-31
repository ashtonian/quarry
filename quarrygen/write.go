// Package quarrygen writes Go query catalogs from Quarry schema documents.
package quarrygen

import (
	"bytes"
	"errors"
	"fmt"
	"go/format"
	"go/scanner"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/ashtonian/pkg/gowalker"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
)

// Definition supplies the application's Go row type and public schema.
type Definition interface {
	Schema() *client.Schema
	RowType() reflect.Type
}

// Options controls where a catalog lives and what a write removes.
type Options struct {
	// OwnPackage emits Fields in dir, which must be the row's package.
	OwnPackage bool
	// Prune has a write remove each orphan under dir once its catalogs are
	// written: a generated catalog in a place the write puts catalogs, dir's
	// own subdirectories or dir itself under OwnPackage, that no resource of
	// the write generates. Its directory goes too when that leaves it empty.
	// A catalog_gen.go without quarrygen's header is left as it is. A check
	// reports every orphan, whatever Prune says.
	Prune bool
}

// Write emits one sibling package under dir for each definition.
func Write(dir string, defs ...Definition) error {
	err := (Options{}).Write(dir, defs...)
	return err
}

// Write renders all documents before replacing any catalog.
func (o Options) Write(dir string, defs ...Definition) error {
	models, err := definitionModels(defs)
	if err != nil {
		return err
	}
	err = o.write(dir, models)
	return err
}

// models are the catalogs of one run: those it generates, and every model a
// relation of theirs may name, by resource.
type models struct {
	chosen  []model
	targets map[string]model
}

func definitionModels(defs []Definition) (models, error) {
	run := models{targets: map[string]model{}}
	for _, d := range defs {
		value := reflect.ValueOf(d)
		kind := value.Kind()
		if d == nil || kind == reflect.Pointer && value.IsNil() {
			err := fmt.Errorf("quarrygen: nil definition")
			return models{}, err
		}
		doc := d.Schema()
		m, err := schemaModel(doc, d)
		if err != nil {
			return models{}, err
		}
		run.chosen = append(run.chosen, m)
		run.targets[m.schema.Resource] = m
	}
	return run, nil
}

// WriteModel emits sibling catalogs for every definition in a related model.
func WriteModel(dir string, graph *quarry.Model) error {
	err := (Options{}).WriteModel(dir, graph)
	return err
}

// WriteModel emits the selected definitions, or the whole model when none are
// selected. Every model member remains available to resolve a relation target.
func (o Options) WriteModel(dir string, graph *quarry.Model, selected ...quarry.AnyDefinition) error {
	models, err := graphModels(graph, selected)
	if err != nil {
		return err
	}
	err = o.write(dir, models)
	return err
}

func graphModels(graph *quarry.Model, selected []quarry.AnyDefinition) (models, error) {
	if graph == nil {
		err := fmt.Errorf("quarrygen: nil model")
		return models{}, err
	}
	declarations := graph.Declarations()
	members := make(map[*quarry.Declaration]model, len(declarations))
	run := models{targets: make(map[string]model, len(declarations))}
	for _, decl := range declarations {
		doc := graph.Schema(decl)
		m, err := schemaModel(doc, decl)
		if err != nil {
			return models{}, err
		}
		members[decl] = m
		run.targets[m.schema.Resource] = m
	}
	chosen := declarations
	if len(selected) > 0 {
		chosen = make([]*quarry.Declaration, 0, len(selected))
		for _, def := range selected {
			// A nil definition has no declaration, and belongs to no model.
			var decl *quarry.Declaration
			if def != nil {
				decl = def.Declaration()
			}
			chosen = append(chosen, decl)
		}
	}
	for _, decl := range chosen {
		m, ok := members[decl]
		if !ok {
			err := fmt.Errorf("quarrygen: selected definition does not belong to the model")
			return models{}, err
		}
		run.chosen = append(run.chosen, m)
	}
	return run, nil
}

func schemaModel(schema *client.Schema, def interface{ RowType() reflect.Type }) (model, error) {
	if schema == nil {
		err := fmt.Errorf("quarrygen: definition has no schema")
		return model{}, err
	}
	row := def.RowType()
	text := gowalker.TypeText(row)
	if !namedRow(row) {
		err := fmt.Errorf("quarrygen: %s needs a named struct row, got %s", schema.Resource, text)
		return model{}, err
	}
	pkg, _, _ := strings.Cut(text, ".")
	fields := core.JSONFieldsOf
	source, mapped := def.(interface {
		StructFields(reflect.Type) (*core.StructFields, error)
	})
	if mapped {
		fields = source.StructFields
	}
	m := model{schema: *schema, pkg: pkg, path: row.PkgPath(), name: row.Name(), typ: row, fields: fields}
	return m, nil
}

func namedRow(row reflect.Type) bool {
	kind := kindOf(row)
	if kind != reflect.Struct {
		return false
	}
	name := row.Name()
	valid := name != "" && !strings.Contains(name, "[")
	return valid
}

type model struct {
	schema          client.Schema
	pkg, path, name string
	typ             reflect.Type
	fields          func(reflect.Type) (*core.StructFields, error)
}

// catalogName is the file every catalog is written to, in its package's
// directory.
const catalogName = "catalog_gen.go"

// files are the catalogs of run, each by the path under dir it is written to.
func (o Options) files(dir string, run models) (map[string][]byte, error) {
	files := make(map[string][]byte, len(run.chosen))
	for _, m := range run.chosen {
		pkg := strings.ToLower(m.schema.Resource) + "q"
		dest := filepath.Join(dir, pkg, catalogName)
		if o.OwnPackage {
			pkg = m.pkg
			dest = filepath.Join(dir, catalogName)
		}
		if !token.IsIdentifier(pkg) || pkg == "_" {
			err := fmt.Errorf("quarrygen: invalid package name %q", pkg)
			return nil, err
		}
		_, exists := files[dest]
		if exists {
			err := fmt.Errorf("quarrygen: multiple catalogs would write %s", dest)
			return nil, err
		}
		src, err := render(m, pkg, o.OwnPackage, run.targets)
		if err != nil {
			err = fmt.Errorf("generating %s: %w", m.schema.Resource, err)
			return nil, err
		}
		files[dest] = src
	}
	return files, nil
}

// write writes the catalogs of run under dir, all staged before any is
// replaced, and then removes the orphans Prune names.
func (o Options) write(dir string, run models) error {
	files, err := o.files(dir, run)
	if err != nil {
		return err
	}
	err = writeCatalogs(files)
	if err != nil || !o.Prune {
		return err
	}
	err = o.prune(dir, files)
	return err
}

func writeCatalogs(files map[string][]byte) error {
	paths := maps.Keys(files)
	var pending []catalogFile
	defer func() {
		for _, file := range pending {
			_ = os.Remove(file.temp)
		}
	}()
	for _, dest := range slices.Sorted(paths) {
		file, err := stageCatalog(dest, files[dest])
		if file.temp != "" {
			pending = append(pending, file)
		}
		if err != nil {
			err = fmt.Errorf("preparing %s: %w", dest, err)
			return err
		}
	}
	err := publishCatalogs(pending)
	return err
}

type catalogFile struct {
	dest string
	temp string
}

func checkCatalog(dest string) ([]byte, error) {
	old, err := os.ReadFile(dest)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(old, []byte(header)) {
		err = fmt.Errorf("quarrygen: %s is not a generated catalog", dest)
		return nil, err
	}
	return old, nil
}

func stageCatalog(dest string, src []byte) (catalogFile, error) {
	old, err := checkCatalog(dest)
	if err != nil || bytes.Equal(old, src) {
		return catalogFile{}, err
	}
	dir := filepath.Dir(dest)
	err = os.MkdirAll(dir, 0755)
	if err != nil {
		return catalogFile{}, err
	}
	tmp, err := os.CreateTemp(dir, ".catalog-*.go.tmp")
	if err != nil {
		return catalogFile{}, err
	}
	file := catalogFile{dest: dest, temp: tmp.Name()}
	_, err = tmp.Write(src)
	closeErr := tmp.Close()
	err = errors.Join(err, closeErr)
	if err != nil {
		return file, err
	}
	err = os.Chmod(file.temp, 0644)
	return file, err
}

func publishCatalogs(files []catalogFile) error {
	for i, file := range files {
		// Another process may have written the destination during staging.
		_, err := checkCatalog(file.dest)
		if err == nil {
			err = os.Rename(file.temp, file.dest)
		}
		if err != nil {
			err = fmt.Errorf("publishing %s after replacing %d of %d catalogs: %w", file.dest, i, len(files), err)
			return err
		}
	}
	return nil
}

const header = "// Code generated by quarrygen. DO NOT EDIT.\n"

type catalog struct {
	bytes.Buffer
	imports   map[string]string
	local     string
	modelPath string
	fieldsOf  func(reflect.Type) (*core.StructFields, error)
	names     map[string]bool
}

func (c *catalog) qualify(path, name string) string {
	if path == "" || path == c.local {
		return name
	}
	alias := c.imports[path]
	if alias == "" {
		// These aliases cannot be shadowed by generated method parameters or locals.
		switch path {
		case clientPath:
			alias = "client"
		case "encoding/json":
			alias = "json"
		case "time":
			alias = "time"
		case c.modelPath:
			alias = "model"
		default:
			alias = "pkg" + strconv.Itoa(len(c.imports))
		}
		c.imports[path] = alias
	}
	qualified := alias + "." + name
	return qualified
}

func (c *catalog) rowName(m model) (string, error) {
	if m.path != c.local && (m.pkg == "main" || !token.IsExported(m.name)) {
		err := fmt.Errorf("row %s.%s is accessible only from its own package", m.pkg, m.name)
		return "", err
	}
	name := c.qualify(m.path, m.name)
	return name, nil
}

func render(m model, pkg string, own bool, targets map[string]model) ([]byte, error) {
	c := &catalog{modelPath: m.path, fieldsOf: m.fields, imports: map[string]string{}, names: map[string]bool{"Fields": true, "Patch": true}}
	if own {
		c.local = m.path
	}
	row, err := c.rowName(m)
	if err != nil {
		return nil, err
	}
	handles, err := c.fields(m, row, targets)
	if err != nil {
		return nil, err
	}
	if own {
		fmt.Fprintln(&c.Buffer, "var Fields struct {")
	} else {
		fmt.Fprintln(&c.Buffer, "var (")
	}
	for _, h := range handles {
		fmt.Fprintf(&c.Buffer, "%s %s\n", h.name, h.typ)
	}
	if own {
		fmt.Fprintln(&c.Buffer, "}")
	} else {
		fmt.Fprintln(&c.Buffer, ")")
	}
	err = c.patch(m)
	if err != nil {
		return nil, err
	}
	var src bytes.Buffer
	fmt.Fprintf(&src, "%spackage %s\n", header, pkg)
	for _, path := range c.usedImports() {
		fmt.Fprintf(&src, "import %s %q\n", c.imports[path], path)
	}
	body := c.Bytes()
	src.Write(body)
	source := src.Bytes()
	formatted, err := format.Source(source)
	return formatted, err
}

// A candidate type may appear only in disabled methods. Inspect tokens so
// a quoted grammar path or a struct tag cannot keep an unused import alive.
func (c *catalog) usedImports() []string {
	var lex scanner.Scanner
	set := token.NewFileSet()
	body := c.Bytes()
	file := set.AddFile("catalog", -1, len(body))
	lex.Init(file, body, nil, 0)
	used := map[string]bool{}
	previous := ""
	for {
		_, tok, literal := lex.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.PERIOD {
			used[previous] = true
		}
		previous = ""
		if tok == token.IDENT {
			previous = literal
		}
	}
	var paths []string
	for path, alias := range c.imports {
		if used[alias] {
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	return paths
}

func identifier(s string) string {
	var out strings.Builder
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { separator := !unicode.IsLetter(r) && !unicode.IsDigit(r); return separator }) {
		if part == "id" || part == "url" || part == "uuid" {
			upper := strings.ToUpper(part)
			out.WriteString(upper)
			continue
		}
		runes := []rune(part)
		runes[0] = unicode.ToUpper(runes[0])
		out.WriteString(string(runes))
	}
	id := out.String()
	return id
}
