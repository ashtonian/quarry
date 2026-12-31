//go:build unit

package wire_test

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/doctable"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// exampleMarker precedes a fenced block that shows what an example prints:
//
//	<!-- output of Example_jsonDocuments -->
//	<!-- output of quarryplan.ExampleList -->
//	<!-- output of quarrysql.Example_quickStart -->
//	<!-- output of filter/filtersql.Example -->
//
// An example of the root package is named alone, and another package's by
// its directory first, whichever document quotes it: quarryplan's, a provider
// module's (an example that runs on a database is the provider's), and those
// filter, filter/filtersql and patch open their READMEs with. The block is
// that example's Output under one elision rule: "…" stands for any run of
// characters, line breaks included, and nothing else is elided. The
// example's own Output comment is checked by go test, so a change to what
// the compiler prints fails the example, then the document.
var exampleMarker = regexp.MustCompile(`^<!-- output of (?:(quarryplan|quarrysql|quarrypgx|filter/filtersql|filter|patch)\.)?(Example\w*) -->$`)

// compilerOutput is a line only compiler output holds: SQL, bound
// arguments' dialect labels, or a refused request's code.
var compilerOutput = regexp.MustCompile(`\b(SELECT|INSERT INTO|UPDATE|DELETE FROM|WHERE|SET)\b|^(postgres|sqlite)\b|\[E\d{4}\]`)

// writtenByReader reports whether a block of lang holds what a reader types,
// Go code or shell commands: it shows no output, whatever words it holds.
func writtenByReader(lang string) bool {
	switch lang {
	case "go", "bash", "sh":
		return true
	}
	return false
}

// The root README, the guides, and the READMEs of the packages an
// application uses without a resource, each opening with its package's own
// example.
func TestGuideBlocksMatchTheirExamples(t *testing.T) {
	read := map[string]map[string]string{}
	examples := func(pkg string) (map[string]string, bool) {
		outputs, ok := read[pkg]
		if !ok {
			outputs = exampleOutputs(t, pkg)
			read[pkg] = outputs
		}
		matched := outputs != nil
		return outputs, matched
	}
	_, rootBeside := examples("")
	require.True(t, rootBeside, "the root package's examples are read from the module root")
	var guides []string
	walkErr := filepath.WalkDir("../../../docs", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		extension := filepath.Ext(path)
		if extension == ".md" {
			guides = append(guides, path)
		}
		return nil
	})
	require.NoError(t, walkErr)
	require.NotEmpty(t, guides, "the guides are under the module's docs directory")
	documents := []string{
		"../../../README.md",
		"../../../filter/README.md",
		"../../../filter/filtersql/README.md",
		"../../../patch/README.md",
	}
	documents = append(documents, guides...)
	for _, document := range documents {
		raw, readErr := os.ReadFile(document)
		require.NoError(t, readErr)
		for _, problem := range guideProblems(string(raw), examples) {
			t.Errorf("%s:%s", document, problem)
		}
	}
}

// guideProblems are a document's blocks that show compiler output without
// naming an example, name an example its package lacks, or are not its
// output. examples returns the Output of a package's examples by name ("" is
// the root package), and false for a provider package whose module is not
// beside quarry's, as in quarry's module archive: its blocks are not checked.
func guideProblems(doc string, examples func(pkg string) (map[string]string, bool)) []string {
	var problems []string
	for _, b := range fencedBlocks(doc) {
		if b.example == "" {
			if !writtenByReader(b.lang) && compilerOutput.MatchString(b.body) {
				problems = append(problems, fmt.Sprintf("%d: a block showing compiler output names no example: precede it with <!-- output of ExampleName -->", b.line))
			}
			continue
		}
		outputs, beside := examples(b.pkg)
		if !beside {
			continue
		}
		output, ok := outputs[b.example]
		if !ok {
			problems = append(problems, fmt.Sprintf("%d: %s is no example of %s with an Output comment", b.line, b.example, cmp.Or(b.pkg, "quarry")))
			continue
		}
		p := elided(b.body)
		if !p.MatchString(output) {
			problems = append(problems, fmt.Sprintf("%d: the block is not %s's output, with … for any run of characters; the example prints:\n%s", b.line, b.example, output))
		}
	}
	return problems
}

func TestGuideProblems(t *testing.T) {
	outputs := map[string]string{"Example_x": "{\"a\":1}\npostgres WHERE (a = $1) ORDER BY id [1]\nsqlite   WHERE (a = ?1) ORDER BY id [1]"}
	examples := func(pkg string) (map[string]string, bool) {
		switch pkg {
		case "":
			return outputs, true
		case "quarryplan":
			plans := map[string]string{"ExampleList": "SELECT 1"}
			return plans, true
		case "quarrysql":
			provider := map[string]string{"Example_quickStart": "d1 switch"}
			return provider, true
		case "filter/filtersql":
			builders := map[string]string{"Example": "WHERE (a = $1)"}
			return builders, true
		}
		return nil, false
	}
	pinned := func(body string) string {
		pinned := "Text.\n\n<!-- output of Example_x -->\n```text\n" + body + "\n```\n"
		return pinned
	}
	tests := []struct {
		name     string
		doc      string
		problems int
	}{
		{"the whole output", pinned("{\"a\":1}\npostgres WHERE (a = $1) ORDER BY id [1]\nsqlite   WHERE (a = ?1) ORDER BY id [1]"), 0},
		{"an elision within a line", pinned("{\"a\":1}\npostgres WHERE (a = $1) … [1]\nsqlite   WHERE (a = ?1) … [1]"), 0},
		{"an elision across lines", pinned("{\"a\":1}\npostgres WHERE (a = $1) …"), 0},
		{"trailing spaces", pinned("{\"a\":1}  \npostgres … [1]\t"), 0},
		{"a block that stops short", pinned("{\"a\":1}\npostgres WHERE (a = $1) ORDER BY id [1]"), 1},
		{"a block that starts late", pinned("postgres WHERE (a = $1) …"), 1},
		{"a changed character", pinned("{\"a\":1}\npostgres WHERE (a = $2) …"), 1},
		{"metacharacters are literal", pinned("{.\"a\":1}\npostgres WHERE (a = $1) …"), 1},
		{"an example the package lacks", "<!-- output of Example_y -->\n```text\nx\n```\n", 1},
		{"quarryplan's example", "<!-- output of quarryplan.ExampleList -->\n```text\nSELECT 1\n```\n", 0},
		{"a provider's example", "<!-- output of quarrysql.Example_quickStart -->\n```text\nd1 switch\n```\n", 0},
		{"a provider's example it lacks", "<!-- output of quarrysql.Example_y -->\n```text\nd1 switch\n```\n", 1},
		{"a provider module not beside this one", "<!-- output of quarrypgx.Example_y -->\n```text\nx\n```\n", 0},
		{"a package's own example", "<!-- output of filter/filtersql.Example -->\n```text\nWHERE (a = $1)\n```\n", 0},
		{"a package's own example it lacks", "<!-- output of filter/filtersql.Example_y -->\n```text\nWHERE (a = $1)\n```\n", 1},
		{"a package the guides do not quote", "<!-- output of core.Example_x -->\n```text\nWHERE x\n```\n", 1},
		{"compiler output with no marker", "```text\npostgres WHERE (a = $1)\n```\n", 1},
		{"a marker a line away from its block", "<!-- output of Example_x -->\n\n```sql\nSELECT 1\n```\n", 1},
		{"a refused request with no marker", "```text\n[E2071] field 'x' is not filterable\n```\n", 1},
		{"Go code is not output", "```go\nq := `SELECT 1 WHERE x`\n```\n", 0},
		{"shell commands are not output", "```bash\ngo test ./quarrysql/ # SQLite's UPDATE\n```\n", 0},
		{"requests are not output", "```text\n{\"tags\":{\"$some\":{}}}\n```\n", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Len(t, guideProblems(tt.doc, examples), tt.problems)
		})
	}
}

type fencedBlock struct {
	line    int // of the opening fence, 1-based
	lang    string
	pkg     string // the example's package: "" for this one
	example string
	body    string
}

// fencedBlocks are a Markdown file's fenced code blocks, each with the
// example the line before its fence names.
func fencedBlocks(doc string) []fencedBlock {
	lines := strings.Split(doc, "\n")
	var blocks []fencedBlock
	for i := 0; i < len(lines); i++ {
		fence, ok := strings.CutPrefix(lines[i], "```")
		if !ok {
			continue
		}
		b := fencedBlock{line: i + 1, lang: strings.TrimSpace(fence)}
		if i > 0 {
			m := exampleMarker.FindStringSubmatch(lines[i-1])
			if m != nil {
				b.pkg, b.example = m[1], m[2]
			}
		}
		var body []string
		for i++; i < len(lines) && !strings.HasPrefix(lines[i], "```"); i++ {
			body = append(body, lines[i])
		}
		b.body = strings.Join(body, "\n")
		blocks = append(blocks, b)
	}
	return blocks
}

// elided is the pattern a block's text stands for: itself, each "…" any run
// of characters. Trailing spaces are not compared, as go test compares an
// example's output.
func elided(block string) *regexp.Regexp {
	parts := strings.Split(trimLines(block), "…")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	p := regexp.MustCompile(`\A` + strings.Join(parts, `(?s:.*?)`) + `\z`)
	return p
}

func trimLines(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	joined := strings.Join(lines, "\n")
	return joined
}

// The code the package documentation opens with, from declaring a resource
// to serving its requests, is the row type and the statements of the example
// it names, which go test runs, so they compile and work as written.
func TestPackageDoc_ShowsItsExamplesStatements(t *testing.T) {
	example, err := os.ReadFile("../../../quarrysql/example_test.go")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("quarrysql is a module of its own, in the repository beside this one; a module archive does not carry it")
	}
	require.NoError(t, err)
	_, fields, found := strings.Cut(string(example), "\ntype Device struct {\n")
	require.True(t, found)
	fields, _, found = strings.Cut(fields, "\n}\n")
	require.True(t, found)
	rowType := "type Device struct {\n" + fields + "\n}\n"
	_, body, found := strings.Cut(string(example), "\nfunc Example_configuredProvider() {\n")
	require.True(t, found)
	body, _, found = strings.Cut(body, "\n}\n")
	require.True(t, found)
	written := map[string]bool{}
	for line := range strings.Lines(rowType + body) {
		statement := strings.TrimSpace(line)
		written[statement] = true
	}

	text, err := os.ReadFile("../../../doc.go")
	require.NoError(t, err)
	_, sections, found := strings.Cut(string(text), "// # Declare a resource")
	require.True(t, found)
	sections, _, found = strings.Cut(sections, "// # Where the rest is")
	require.True(t, found)
	shown := 0
	for line := range strings.Lines(sections) {
		code, isCode := strings.CutPrefix(strings.TrimSpace(line), "//\t")
		if !isCode {
			continue
		}
		statement := strings.TrimSpace(code)
		shown++
		assert.True(t, written[statement], "doc.go shows %q, which quarrysql's Example_configuredProvider does not run", statement)
	}
	assert.NotZero(t, shown)
}

// exampleOutputs are the Output comments of the examples of pkg ("" for
// the root package), by function name, as go test reads them; nil when
// pkg's directory is not beside quarry's module.
func exampleOutputs(t *testing.T, pkg string) map[string]string {
	t.Helper()
	dir := filepath.Join("../../..", pkg)
	_, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	names, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	require.NoError(t, err)
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		require.NoError(t, err)
		files = append(files, f)
	}
	outputs := map[string]string{}
	for _, ex := range doc.Examples(files...) {
		if !ex.EmptyOutput && ex.Output != "" {
			outputs["Example"+ex.Name] = trimLines(ex.Output)
		}
	}
	return outputs
}

// docTablesUpdate is the command that rewrites the guides' tables
// TestDocTables renders, as each table's opening line names it.
const docTablesUpdate = "go test -tags=unit -run TestDocTables ./internal/apitest/wire -update"

// TestDocTables holds the guides' tables that quarry's code
// determines to it (doctable.Table).
func TestDocTables(t *testing.T) {
	tables := []doctable.Table{
		{File: "../../../docs/reference/filter-grammar.md", Name: "operators", Header: []string{"Type", "Operators", "Default when `filter_ops` is omitted", "As the key"}, Rows: operatorRows},
		{File: "../../../docs/guides/patch-validation.md", Name: "patch-operations", Header: []string{"Type", "Default operations"}, Rows: patchOperationRows},
		{File: "../../../docs/reference/parser-options.md", Name: "parser-options", Header: []string{"Option", "Type", "Default", "Description"}, Rows: parserOptionRows},
		{File: "../../../docs/reference/error-codes.md", Name: "error-codes", Header: []string{"Code", "HTTP", "Class", "Meaning"}, Rows: errorCodeRows},
		{File: "../../../docs/reference/grammar-mapping.md", Name: "mapping-operators", Header: []string{"Operator", "Flat parameter", "PostgREST", "django-filter", "ent", "sqlc"}, Rows: mappingOperatorRows},
		{File: "../../../docs/reference/grammar-mapping.md", Name: "mapping-list-parameters", Header: []string{"Parameter", "PostgREST", "django-filter and DRF", "ent", "sqlc"}, Rows: mappingListParameterRows},
		{File: "../../../docs/reference/grammar-mapping.md", Name: "mapping-patch-operations", Header: []string{"Operation", "quarry", "PostgREST", "DRF", "ent", "sqlc"}, Rows: mappingPatchOperationRows},
		{File: "../../../docs/reference/grammar-mapping.md", Name: "mapping-gaps", Header: []string{"Request", "quarry's answer"}, Rows: mappingGapRows},
	}
	references := optionTables()
	for _, reference := range references {
		table := doctable.Table{
			File:   "../../../docs/reference/options.md",
			Name:   reference.name,
			Header: []string{"Option", "Type", "Default", "Summary", "Guide"},
			Rows:   optionRows(reference.types),
		}
		tables = append(tables, table)
	}
	t.Run("options-covered", func(t *testing.T) {
		var tabled []string
		for _, reference := range references {
			tabled = append(tabled, reference.types...)
		}
		all := doctable.DeclaredFuncs(t, rootDir, func(fn doctable.Func) bool {
			option := strings.HasSuffix(fn.Returns, "Option")
			return option
		})
		for _, fn := range all {
			assert.Contains(t, tabled, fn.Returns, "%s returns %s, which no table of docs/reference/options.md holds: add the type to optionTables", fn.Name, fn.Returns)
		}
	})
	for _, table := range tables {
		t.Run(table.Name, func(t *testing.T) {
			table.Update = docTablesUpdate
			doctable.Check(t, table, *updateRendered)
		})
	}
}

// operatorRows is a row per field type: the operators it may declare,
// those a bare quarry:"filter" field gets, and those a key column of the
// type takes.
func operatorRows(t *testing.T, kept doctable.Kept) [][]string {
	defaults := filter.DefaultFilterOps()
	var rows [][]string
	for _, ft := range fieldTypes(t) {
		key := "not a key"
		if core.IsKeyType(ft) {
			key = words(filter.KeyOperators(core.TypeInfo{Type: ft}))
		}
		rows = append(rows, []string{string(ft), words(filter.OperatorsFor(ft, false)), words(defaults[ft]), key})
		// The relation row says a relation compares its target's key with
		// the key type's operators but $contains.
		withoutContains := slices.DeleteFunc(filter.OperatorsFor(ft, false), func(op filter.FilterOperator) bool {
			del := op == filter.OpContains
			return del
		})
		assert.Equal(t, withoutContains, filter.OperatorsFor(ft, true), "relation operators on a %s key", ft)
	}
	schema, err := filter.GenerateFilterSchema[docRelationOwner](core.NewSchemaGenerator())
	require.NoError(t, err)
	level, ok := schema.RequestField("level")
	require.True(t, ok)
	levelKey := core.TypeInfo{Type: level.DataType, Enum: level.Enum}
	rows = append(rows, []string{"string, `storage:\"enum\"`", words(filter.FieldOperators(level)), words(level.AllowedOperators), words(filter.KeyOperators(levelKey))})
	tags, ok := schema.RequestField("tags")
	require.True(t, ok)
	rows = append(rows, []string{"relation", kept.Cell("relation", 1), words(tags.AllowedOperators), "not a key"})
	return rows
}

// patchOperationRows is a row per field type: the operations a bare
// quarry:"patch" field gets.
func patchOperationRows(t *testing.T, _ doctable.Kept) [][]string {
	defaults := patch.DefaultPatchOps()
	var rows [][]string
	for _, ft := range fieldTypes(t) {
		rows = append(rows, []string{string(ft), words(defaults[ft])})
	}
	schema, err := patch.GeneratePatchSchema[docRelationOwner](core.NewSchemaGenerator())
	require.NoError(t, err)
	tags, ok := schema.Path("/tags")
	require.True(t, ok)
	rows = append(rows, []string{"relation", words(tags.AllowedOps) + " (junction rows)"})
	return rows
}

// docRelationOwner has a relation the operator tables read their relation
// row from, and a database enum the operators table reads its row from.
type docRelationOwner struct {
	ID    string   `json:"id"    db:"id"`
	Tags  []string `json:"tags"  db:"-" quarry:"filter,patch" relation:"owner_tags,owner_id,tag_id"`
	Level string   `json:"level" db:"level" quarry:"filter" storage:"enum" enum:"low,high"`
}

// rootDir is quarry's root package, whose options docs/reference/options.md
// tables.
const rootDir = "../../.."

// rootDoc is the root package's documentation, which each option's row
// links to for its whole doc comment.
const rootDoc = "https://pkg.go.dev/github.com/ashtonian/quarry"

// optionTable is a table of docs/reference/options.md and the option types
// it holds, in order.
type optionTable struct {
	name  string
	types []string
}

// optionTables are docs/reference/options.md's tables. Every option type of
// the root package is in one.
func optionTables() []optionTable {
	tables := []optionTable{
		{"options-resource", []string{"ResourceOption", "DefaultOption"}},
		{"options-relation", []string{"RelationOption"}},
		{"options-bind", []string{"BindOption", "ModelBindOption"}},
		{"options-parse", []string{"ListParseOption", "PatchOption"}},
		{"options-read", []string{"ReadOption", "GetOption", "CountOption", "TotalOption"}},
		{"options-write", []string{"WriteOption", "CreateOption", "UpdateOption", "DeleteOption", "TargetOption", "Expectation", "MergeOption"}},
	}
	return tables
}

// optionRows renders a row per option of the root package that returns one
// of types, by type in that order and then as the source declares them:
// the call, linked to its doc comment, its type and the comment's first
// sentence. The default and the guide are prose.
func optionRows(types []string) func(*testing.T, doctable.Kept) [][]string {
	render := func(t *testing.T, kept doctable.Kept) [][]string {
		funcs := doctable.DeclaredFuncs(t, rootDir, func(fn doctable.Func) bool {
			ok := slices.Contains(types, fn.Returns)
			return ok
		})
		var rows [][]string
		for _, typ := range types {
			for _, fn := range funcs {
				if fn.Returns != typ {
					continue
				}
				option := fmt.Sprintf("[`%s`](%s#%s)", fn.Call("quarry"), rootDoc, fn.Name)
				summary := strings.ReplaceAll(fn.Synopsis, "|", `\|`)
				rows = append(rows, []string{option, "`" + typ + "`", kept.Cell(option, 2), summary, kept.Cell(option, 4)})
			}
		}
		return rows
	}
	return render
}

// parserOption is a row of the parser options table: the option, and the
// option applied to a value, by which the test finds the field it sets.
type parserOption struct {
	cell string
	fn   any
	set  core.Option
}

var parserOptions = []parserOption{
	{"`WithMaxDepth(n)`", core.WithMaxDepth, core.WithMaxDepth(7)},
	{"`WithMaxCost(n)`", core.WithMaxCost, core.WithMaxCost(7)},
	{"`WithMaxInputSize(n)`", core.WithMaxInputSize, core.WithMaxInputSize(7)},
	{"`WithMaxListBodySize(n)`", core.WithMaxListBodySize, core.WithMaxListBodySize(7)},
	{"`WithMaxConditions(n)`", core.WithMaxConditions, core.WithMaxConditions(7)},
	{"`WithMaxArraySize(n)`", core.WithMaxArraySize, core.WithMaxArraySize(7)},
	{"`WithMaxDocumentDepth(n)`", core.WithMaxDocumentDepth, core.WithMaxDocumentDepth(7)},
	{"`WithMaxPatternLength(n)`", core.WithMaxPatternLength, core.WithMaxPatternLength(7)},
	{"`WithMaxPatchCopyBytes(n)`", core.WithMaxPatchCopyBytes, core.WithMaxPatchCopyBytes(7)},
	{"`WithJSONDecoder(d)`", core.WithJSONDecoder, core.WithJSONDecoder(core.StdlibJSON{})},
	{"`WithGeneratorOptions(o...)`", core.WithGeneratorOptions, core.WithGeneratorOptions(core.WithSQLTableName("t"))},
}

// parserOptionRows is a row per Option: its parameter's type, and the
// default DefaultConfig holds for a limit. The other defaults are fallbacks
// a nil field selects, described in prose.
func parserOptionRows(t *testing.T, kept doctable.Kept) [][]string {
	def := reflect.ValueOf(*core.DefaultConfig())
	configType := def.Type()
	setBy := map[string]string{}
	var rows [][]string
	for _, o := range parserOptions {
		var cfg core.ParserConfig
		o.set(&cfg)
		v := reflect.ValueOf(cfg)
		var fields []string
		for i := range configType.NumField() {
			field := v.Field(i)
			if !field.IsZero() {
				fields = append(fields, configType.Field(i).Name)
			}
		}
		require.Len(t, fields, 1, "%s sets one ParserConfig field", o.cell)
		field := fields[0]
		require.NotContains(t, setBy, field, "%s and %s both set %s", setBy[field], o.cell, field)
		setBy[field] = o.cell

		value := def.FieldByName(field)
		var dflt string
		switch {
		case value.CanInt() && value.Int() != 0:
			dflt = fmt.Sprintf("`%d`", value.Int())
		case value.CanInt() && field == "MaxListBodySize":
			cfg := core.DefaultConfig()
			unlimited := &core.ParserConfig{MaxInputSize: 0}
			dflt = fmt.Sprintf("`0`: derived, `MaxInputSize` + `%d` (`%d` at the default input size), or `%d` when `MaxInputSize` is unlimited",
				cfg.ListBodyLimit()-cfg.MaxInputSize, cfg.ListBodyLimit(), unlimited.ListBodyLimit())
		case value.IsZero():
			dflt = kept.Cell(o.cell, 2)
		default:
			t.Fatalf("DefaultConfig sets %s: render its default", field)
		}
		rows = append(rows, []string{o.cell, parameterType(reflect.TypeOf(o.fn)), dflt, kept.Cell(o.cell, 3)})
	}
	for i := range configType.NumField() {
		f := configType.Field(i)
		// A resource's clock is Bind's (WithClock), so no Option sets it.
		if f.IsExported() && f.Name != "Clock" {
			assert.Contains(t, setBy, f.Name, "no row's option sets ParserConfig.%s", f.Name)
		}
	}
	return rows
}

// parameterType is an option's parameter type as the table writes it: a
// basic type bare, any other in code, core's types unqualified.
func parameterType(fn reflect.Type) string {
	p := fn.In(0)
	if fn.IsVariadic() {
		s := "`..." + strings.TrimPrefix(p.Elem().String(), "core.") + "`"
		return s
	}
	matched := p.PkgPath() == "" && p.Kind() <= reflect.Complex128
	if matched {
		pString := p.String()
		return pString
	}
	s := "`" + strings.TrimPrefix(p.String(), "core.") + "`"
	return s
}

// errorCodeRows is a row per code: its HTTP status, and its meaning in
// prose, starting from the code's default message.
func errorCodeRows(_ *testing.T, kept doctable.Kept) [][]string {
	var rows [][]string
	for _, c := range quarryerr.Codes() {
		meaning := kept.Cell(c.String(), 3)
		if meaning == "" {
			r, size := utf8.DecodeRuneInString(c.ErrorMessage())
			meaning = string(unicode.ToUpper(r)) + c.ErrorMessage()[size:]
		}
		rows = append(rows, []string{c.String(), strconv.Itoa(exchange.Status(c)), string(c.Class()), meaning})
	}
	return rows
}

// mappingOperatorRows is a row per operator of the filter grammar: its flat
// parameter, and its counterparts in prose.
func mappingOperatorRows(_ *testing.T, kept doctable.Kept) [][]string {
	var rows [][]string
	for _, op := range grammarOperators() {
		key := "`$" + string(op) + "`"
		rows = append(rows, []string{key, flatParameter(op), kept.Cell(key, 2), kept.Cell(key, 3), kept.Cell(key, 4), kept.Cell(key, 5)})
	}
	return rows
}

// grammarOperators are the operators the filter grammar reads, in the order
// its vocabulary is documented (filter.OperatorKeys): those a field may
// declare, then the relation predicates and the logical operators.
func grammarOperators() []filter.FilterOperator {
	keys := filter.OperatorKeys()
	ops := make([]filter.FilterOperator, len(keys))
	for i, key := range keys {
		ops[i] = filter.FilterOperator(strings.TrimPrefix(key, "$"))
	}
	return ops
}

// flatParameter is the query parameter that filters a field f with op. A
// bare field name is equality; any other operator with a flat form is the
// name followed by "_" and the operator's name, the suffix FlatParamFields
// strips to find the field.
func flatParameter(op filter.FilterOperator) string {
	if op == filter.OpEq {
		return "`f`"
	}
	param := "f_" + string(op)
	flatParamFields := filter.FlatParamFields(param)
	if slices.Contains(flatParamFields, "f") {
		parameter := "`" + param + "`"
		return parameter
	}
	return "—"
}

// mappingListParameterRows is a row per list request parameter
// (filter.Param*), with its counterparts in prose.
func mappingListParameterRows(t *testing.T, kept doctable.Kept) [][]string {
	var rows [][]string
	for _, name := range doctable.DeclaredConstants(t, "../../../filter", func(name string, _ ast.Expr) bool {
		keep := strings.HasPrefix(name, "Param")
		return keep
	}) {
		// offset is a list parameter only where a resource offers it.
		require.True(t, name == filter.ParamOffset || filter.IsListParam(name), "filter.Param* %q is no list parameter", name)
		key := "`" + name + "`"
		rows = append(rows, []string{key, kept.Cell(key, 1), kept.Cell(key, 2), kept.Cell(key, 3), kept.Cell(key, 4)})
	}
	return rows
}

// mappingPatchOperationRows is a row per patch operation, with what it does
// in quarry and its counterparts in prose.
func mappingPatchOperationRows(_ *testing.T, kept doctable.Kept) [][]string {
	var rows [][]string
	for _, op := range patch.Ops() {
		key := "`" + string(op) + "`"
		rows = append(rows, []string{key, kept.Cell(key, 1), kept.Cell(key, 2), kept.Cell(key, 3), kept.Cell(key, 4), kept.Cell(key, 5)})
	}
	return rows
}

// fieldTypes are core's FieldType constants in declaration order: core lists
// them nowhere else.
func fieldTypes(t *testing.T) []core.FieldType {
	var types []core.FieldType
	for _, s := range doctable.DeclaredConstants(t, "../../../core", func(_ string, typ ast.Expr) bool {
		ident, ok := typ.(*ast.Ident)
		keep := ok && ident.Name == "FieldType"
		return keep
	}) {
		types = append(types, core.FieldType(s))
	}
	return types
}

// words is a list of operators as the tables write it, "none" for none.
func words[S ~string](ops []S) string {
	if len(ops) == 0 {
		return "none"
	}
	out := make([]string, len(ops))
	for i, op := range ops {
		out[i] = string(op)
	}
	joined := strings.Join(out, " ")
	return joined
}
