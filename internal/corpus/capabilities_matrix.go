//go:build integration

package corpus

import (
	"go/ast"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/corpus/reads"
	"github.com/ashtonian/quarry/internal/doctable"
	"github.com/ashtonian/quarry/patch"
)

// matrixUpdate is the command, run in the quarry module, that rewrites the
// capability matrix, as each of its tables' opening line names it. -update
// follows the package: go test hands the test binary every argument after
// a flag it does not know, the package included.
const matrixUpdate = "go test -tags=integration -run TestCapabilityMatrix ./internal/corpus/ -update"

// corpusDir is the corpus's directory in the module, as the path of every
// file of the corpus holds it, whatever the build trims from the path.
const corpusDir = "/internal/corpus/"

// matrixFile is the document the matrix renders into, from this package's
// directory, and matrixToModule the module's root as that document's links
// reach it.
const (
	matrixFile     = "../../docs/reference/capabilities.md"
	matrixToModule = "../.."
)

// kindTitle is the matrix's column heading for an engine of kind k: the
// provider it is.
func kindTitle(k kit.Kind) string {
	switch k {
	case kit.SQLite:
		return "SQLite"
	case kit.Postgres:
		return "PostgreSQL"
	case kit.Cockroach:
		return "CockroachDB"
	}
	return ""
}

// CheckCapabilityMatrix holds the matrix's declaration to the code it names
// (every field type and JSON Patch operation is a row, and every case
// covers declared rows), and renders it into docs/reference/capabilities.md: each
// cell is what its engine does with the row and links every case covering
// it there, so a row no case covers on an engine, and a renamed or moved
// case, fails until the guide is rewritten.
// The corpus's TestCapabilityMatrix runs it, from the package's directory,
// which the paths it reads are relative to; with -update it rewrites the
// guide's tables instead of comparing them (kit.Updating).
func CheckCapabilityMatrix(t *testing.T) {
	tables := kit.CapabilityTables()
	cases := allCases()
	rows := map[kit.Capability]kit.CapabilityRow{}
	for _, table := range tables {
		for _, row := range table.Rows {
			_, twice := rows[row.Capability]
			require.False(t, twice, "capability %q is declared twice", row.Capability)
			rows[row.Capability] = row
			for k, s := range row.Support {
				assert.Contains(t, kit.Kinds(), k, "%q: no engine %q", row.Capability, k)
				assert.Contains(t, []kit.Support{kit.Implemented, kit.Experimental, kit.Unsupported}, s, "%q on %s", row.Capability, k)
			}
		}
	}
	for _, k := range kit.Kinds() {
		assert.NotEmpty(t, kindTitle(k), "the matrix has no column for %s", k)
	}

	t.Run("each field type's filters are a row", func(t *testing.T) {
		var declared []core.FieldType
		for _, s := range doctable.DeclaredConstants(t, "../../core", func(_ string, typ ast.Expr) bool {
			ident, ok := typ.(*ast.Ident)
			keep := ok && ident.Name == "FieldType"
			return keep
		}) {
			declared = append(declared, core.FieldType(s))
		}
		assert.Equal(t, declared, kit.FieldTypes(), "fieldTypes are core's FieldType constants, in their order")
	})

	t.Run("each JSON Patch operation is a row", func(t *testing.T) {
		for _, op := range patch.Ops() {
			assert.Contains(t, rows, kit.PatchOp(op))
		}
	})

	t.Run("each case covers rows of the matrix", func(t *testing.T) {
		for _, c := range cases {
			for _, covered := range c.Covers {
				assert.Contains(t, rows, covered, "%s covers a capability the matrix does not declare", c.Name)
			}
		}
	})

	t.Run("capabilities-search-folds", func(t *testing.T) {
		header := []string{"Query", "SQLite, CockroachDB"}
		for _, c := range reads.SearchCollations() {
			name := "`" + c.Name + "`"
			if c.Name == reads.DefaultCollation {
				name = "`en_US.utf8`, the database's default"
			}
			header = append(header, "PostgreSQL, "+name)
		}
		doctable.Check(t, doctable.Table{
			File: matrixFile, Name: "capabilities-search-folds", Update: matrixUpdate, Header: header,
			Rows: func(_ *testing.T, _ doctable.Kept) [][]string {
				var out [][]string
				for _, c := range reads.SearchFoldCases() {
					cells := []string{"`" + c.Query + "`", reads.SearchFoldCell(c.IDs)}
					for _, collation := range reads.SearchCollations() {
						cells = append(cells, reads.SearchFoldCell(c.IDsOn(kit.Postgres, collation.Name)))
					}
					out = append(out, cells)
				}
				return out
			},
		}, kit.Updating())
	})

	for _, table := range tables {
		t.Run(table.Name, func(t *testing.T) {
			header := []string{table.Header}
			for _, k := range kit.Kinds() {
				header = append(header, kindTitle(k))
			}
			doctable.Check(t, doctable.Table{
				File: matrixFile, Name: table.Name, Update: matrixUpdate, Header: header,
				Rows: func(t *testing.T, _ doctable.Kept) [][]string {
					var out [][]string
					for _, row := range table.Rows {
						cells := []string{string(row.Capability)}
						for _, k := range kit.Kinds() {
							cells = append(cells, matrixCell(t, row, k, cases))
						}
						out = append(out, cells)
					}
					return out
				},
			}, kit.Updating())
		})
	}
}

// matrixCell is what an engine of kind k does with row, then a link to each
// case covering it there.
func matrixCell(t *testing.T, row kit.CapabilityRow, k kit.Kind, cases []kit.Case) string {
	t.Helper()
	var links []string
	for _, c := range cases {
		if c.RunsOn(k) && slices.Contains(c.Covers, row.Capability) {
			links = append(links, "["+c.Name+"]("+matrixToModule+corpusDir+runFile(t, c)+")")
		}
	}
	if !assert.NotEmpty(t, links, "no case covers %q on %s: name it in the covers of a case that runs there", row.Capability, k) {
		return ""
	}
	cell := string(row.On(k)) + ": " + strings.Join(links, ", ")
	return cell
}

// runFile is the corpus file declaring c's run function, as its path under
// the corpus's directory.
func runFile(t *testing.T, c kit.Case) string {
	t.Helper()
	fn := runtime.FuncForPC(reflect.ValueOf(c.Run).Pointer())
	require.NotNil(t, fn, c.Name)
	file, _ := fn.FileLine(fn.Entry())
	_, under, found := strings.Cut(filepath.ToSlash(file), corpusDir)
	require.True(t, found, "%s: %s is no file of the corpus", c.Name, file)
	return under
}
