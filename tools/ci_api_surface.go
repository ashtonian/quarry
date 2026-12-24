//go:build ignore

// Command ci_api_surface lists the types of internal packages that the
// packages it is given export. An application cannot import an internal
// package, but it uses every type of one that an exported declaration
// reaches: through an alias, a signature, a field, an embedded type, a
// method, a type argument or a type parameter's constraint.
// tools/ci_api_check.py runs it in a module's directory
// with the module's importable packages, and holds each type it prints to the
// module's last release.
//
// It follows the types of this repository's modules, the main modules of the
// build, and prints one line per type of an internal package among them: the
// package's path, a tab and the type's name, in order. A type with no
// exported name is one of them, since an application calls the exported
// methods of a value it is handed.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// listTimeout bounds go list, which compiles what the build cache lacks. It
// is under the time tools/ci_api_check.py gives this program, so that the
// failure names go list.
const listTimeout = 10 * time.Minute

// listedPackage is what go list says of one package.
type listedPackage struct {
	ImportPath string
	Export     string
	Module     *listedModule
}

type listedModule struct {
	Main bool
}

// build is the packages' build: where each package's export data is, and
// which packages are this repository's.
type build struct {
	exports map[string]string
	ours    map[string]bool
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	err := run(ctx, os.Args[1:], os.Stdout)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "ci_api_surface:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, packages []string, out io.Writer) error {
	if len(packages) == 0 {
		return nil
	}
	built, err := list(ctx, packages)
	if err != nil {
		return err
	}
	source := importer.ForCompiler(token.NewFileSet(), "gc", built.open)
	found := surface{ours: built.ours, seen: map[types.Type]bool{}, types: map[string]bool{}}
	var pkg *types.Package
	for _, path := range packages {
		pkg, err = source.Import(path)
		if err != nil {
			err = fmt.Errorf("importing %s: %w", path, err)
			return err
		}
		found.exported(pkg)
	}
	lines := make([]string, 0, len(found.types))
	for line := range found.types {
		lines = append(lines, line)
	}
	slices.Sort(lines)
	for _, line := range lines {
		_, err = fmt.Fprintln(out, line)
		if err != nil {
			return err
		}
	}
	return nil
}

// open is the export data of the package at path, as the importer reads it.
func (b build) open(path string) (io.ReadCloser, error) {
	file := b.exports[path]
	if file == "" {
		err := fmt.Errorf("go list gave no export data for %s", path)
		return nil, err
	}
	data, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// list builds the packages and everything they import.
func list(ctx context.Context, packages []string) (build, error) {
	args := []string{"list", "-export", "-deps", "-json=ImportPath,Export,Module"}
	args = append(args, packages...)
	cmd := exec.CommandContext(ctx, "go", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	listing, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("go list: %w\n%s", err, stderr.String())
		return build{}, err
	}
	built := build{exports: map[string]string{}, ours: map[string]bool{}}
	decoder := json.NewDecoder(bytes.NewReader(listing))
	for {
		var listed listedPackage
		err = decoder.Decode(&listed)
		if errors.Is(err, io.EOF) {
			return built, nil
		}
		if err != nil {
			err = fmt.Errorf("decoding go list's output: %w", err)
			return build{}, err
		}
		built.exports[listed.ImportPath] = listed.Export
		built.ours[listed.ImportPath] = listed.Module != nil && listed.Module.Main
	}
}

// surface collects the types of internal packages that exported declarations reach.
type surface struct {
	ours  map[string]bool
	seen  map[types.Type]bool
	types map[string]bool
}

// exported follows every exported declaration of pkg.
func (s *surface) exported(pkg *types.Package) {
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		object := scope.Lookup(name)
		if object.Exported() {
			s.follow(object.Type())
		}
	}
}

// follow records t when it is a type of an internal package, and follows
// what a value of t gives its holder: its elements, its fields, its methods
// and their signatures.
func (s *surface) follow(t types.Type) {
	if t == nil || s.seen[t] {
		return
	}
	s.seen[t] = true
	switch typed := t.(type) {
	case *types.Alias:
		s.follow(types.Unalias(typed))
	case *types.Named:
		s.named(typed)
	case *types.Pointer:
		s.follow(typed.Elem())
	case *types.Slice:
		s.follow(typed.Elem())
	case *types.Array:
		s.follow(typed.Elem())
	case *types.Chan:
		s.follow(typed.Elem())
	case *types.Map:
		s.follow(typed.Key())
		s.follow(typed.Elem())
	case *types.Signature:
		s.parameters(typed.TypeParams())
		s.follow(typed.Params())
		s.follow(typed.Results())
	case *types.Tuple:
		for i := range typed.Len() {
			s.follow(typed.At(i).Type())
		}
	case *types.Struct:
		for i := range typed.NumFields() {
			field := typed.Field(i)
			// An embedded field promotes its exported members whatever its name.
			if field.Exported() || field.Embedded() {
				s.follow(field.Type())
			}
		}
	case *types.Interface:
		for i := range typed.NumEmbeddeds() {
			s.follow(typed.EmbeddedType(i))
		}
		for i := range typed.NumMethods() {
			method := typed.Method(i)
			if method.Exported() {
				s.follow(method.Type())
			}
		}
	case *types.TypeParam:
		s.follow(typed.Constraint())
	case *types.Union:
		for i := range typed.Len() {
			s.follow(typed.Term(i).Type())
		}
	}
}

// parameters follows the constraints of a generic declaration's type
// parameters, which every type an application instantiates it with meets.
func (s *surface) parameters(list *types.TypeParamList) {
	for i := range list.Len() {
		s.follow(list.At(i))
	}
}

// named follows a defined type's arguments, and the type itself when it is
// one of this repository's: another module's types are that module's API.
func (s *surface) named(t *types.Named) {
	arguments := t.TypeArgs()
	for i := range arguments.Len() {
		s.follow(arguments.At(i))
	}
	object := t.Obj()
	pkg := object.Pkg()
	if pkg == nil {
		return
	}
	path := pkg.Path()
	if !s.ours[path] {
		return
	}
	if internal(path) {
		s.types[path+"\t"+object.Name()] = true
	}
	origin := t.Origin()
	s.parameters(origin.TypeParams())
	s.follow(origin.Underlying())
	for i := range origin.NumMethods() {
		method := origin.Method(i)
		if method.Exported() {
			s.follow(method.Type())
		}
	}
}

// internal reports whether an application cannot import the package at path.
func internal(path string) bool {
	elements := strings.Split(path, "/")
	found := slices.Contains(elements, "internal")
	return found
}
