// Command generate writes the example's query catalogs from the definitions
// the server binds (catalogmodel.Define), or with -check compares the ones on
// disk with them.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ashtonian/quarry/examples/server/internal/catalogmodel"
	"github.com/ashtonian/quarry/quarrygen"
)

func main() {
	dir := flag.String("dir", "internal/catalog", "parent directory for catalogs")
	check := flag.Bool("check", false, "write nothing: fail when a catalog is stale, missing or orphaned")
	flag.Parse()
	err := generate(*dir, *check)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(dir string, check bool) error {
	defs, err := catalogmodel.Define()
	if err != nil {
		return err
	}
	if check {
		err = quarrygen.CheckModel(dir, defs.Model)
		return err
	}
	// The directory holds these catalogs alone, so one whose resource has left
	// the model goes with it.
	options := quarrygen.Options{Prune: true}
	err = options.WriteModel(dir, defs.Model)
	return err
}
