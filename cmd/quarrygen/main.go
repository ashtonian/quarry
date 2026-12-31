// Command quarrygen writes Go catalogs from saved Quarry schema documents, or
// checks the ones on disk against them.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ashtonian/quarry/quarrygen"
)

// Exit statuses. A refused command line is 2, as the flag package exits.
const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2
)

const usageMessage = "usage: quarrygen -schema FILE [-dir DIR] [-row resource=import/path.Type ...] [-check | -prune]"

// errNoSchema is a command line without -schema.
var errNoSchema = errors.New("-schema is required: the served schema or schema-list JSON file to generate from")

// errCheckPrunes is a command line with both -check and -prune.
var errCheckPrunes = errors.New("-check writes nothing, and -prune removes files: give one of them")

func main() {
	status := run(os.Args[1:], os.Stderr)
	os.Exit(status)
}

// invocation is a command line quarrygen accepts.
type invocation struct {
	schema string
	dir    string
	rows   map[string]string
	// check compares the catalogs with the files instead of writing them, and
	// prune removes the orphans once they are written.
	check, prune bool
}

// run generates or checks the catalogs args name, writing every failure to
// stderr, and returns the process's exit status.
func run(args []string, stderr io.Writer) int {
	inv, err := parseArgs(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		return exitUsage
	}
	data, err := os.ReadFile(inv.schema)
	if err == nil {
		err = inv.apply(data)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return exitFailed
	}
	return exitOK
}

// apply writes the catalogs of data, a schema file's contents, or checks them.
func (inv invocation) apply(data []byte) error {
	options := quarrygen.Options{Prune: inv.prune}
	if inv.check {
		err := options.CheckSchema(inv.dir, data, inv.rows)
		return err
	}
	err := options.WriteSchema(inv.dir, data, inv.rows)
	return err
}

// parseArgs reads args into an invocation. A command line it refuses is
// written to stderr with the usage, as the flag package writes its own.
func parseArgs(args []string, stderr io.Writer) (invocation, error) {
	inv := invocation{rows: map[string]string{}}
	fs := flag.NewFlagSet("quarrygen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, usageMessage)
		fs.PrintDefaults()
	}
	fs.StringVar(&inv.schema, "schema", "", "served schema or schema-list JSON file (required)")
	fs.StringVar(&inv.dir, "dir", ".", "parent directory for the generated packages")
	fs.Func("row", "resource=import/path.Type (repeat for each SDK row)", func(s string) error {
		name, model, ok := strings.Cut(s, "=")
		if !ok || name == "" || inv.rows[name] != "" {
			err := fmt.Errorf("expected a unique resource=import/path.Type, got %q", s)
			return err
		}
		inv.rows[name] = model
		return nil
	})
	fs.BoolVar(&inv.check, "check", false, "write nothing: name each catalog that is stale, missing or orphaned, and exit 1 when there is one")
	fs.BoolVar(&inv.prune, "prune", false, "remove each generated catalog in a subdirectory of -dir that no schema of the file generates")
	err := fs.Parse(args)
	if err != nil {
		return invocation{}, err
	}
	// A schema file given without its flag would otherwise be ignored.
	extra := fs.Args()
	if len(extra) > 0 {
		err = fmt.Errorf("unexpected argument %q: name the schema file with -schema", extra[0])
		refuse(fs, stderr, err)
		return invocation{}, err
	}
	if inv.schema == "" {
		refuse(fs, stderr, errNoSchema)
		return invocation{}, errNoSchema
	}
	if inv.check && inv.prune {
		refuse(fs, stderr, errCheckPrunes)
		return invocation{}, errCheckPrunes
	}
	return inv, nil
}

// refuse writes err and the usage to stderr.
func refuse(fs *flag.FlagSet, stderr io.Writer, err error) {
	_, _ = fmt.Fprintln(stderr, "quarrygen:", err)
	fs.Usage()
}
