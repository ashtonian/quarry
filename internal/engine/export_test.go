//go:build unit || concurrency

package engine

import (
	"context"
	"reflect"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/jsonkeys"
	"github.com/ashtonian/quarry/internal/sqlplan"
	"github.com/ashtonian/quarry/patch"
)

// The tests of this directory build resources through the root package,
// which imports this one, so most of them are package engine_test. These
// export what they check.

const (
	DecodeBytes     = decodeBytes
	DecodeDriver    = decodeDriver
	DecodeElements  = decodeElements
	DecodeJSON      = decodeJSON
	DecodeTimestamp = decodeTimestamp
)

type (
	BuiltDocument = builtDocument
	RowDecode     = rowDecode
)

// RowDecodeOf is how a scan decodes a column of type t.
func RowDecodeOf(t reflect.Type, json, array bool, d filtersql.Dialect) (rowDecode, error) {
	decode, err := rowDecodeOf(t, json, array, d)
	return decode, err
}

// SameStoredValue reports whether sent stores as stored does.
func SameStoredValue(t core.TypeInfo, stored, sent []byte) (bool, error) {
	same, err := sameStoredValue(t, stored, sent)
	return same, err
}

// Checked runs c's catalog check.
func Checked(ctx context.Context, c *Core) error {
	err := c.checked(ctx)
	return err
}

// Ready runs c's catalog check and the check of s's lookups.
func Ready(ctx context.Context, c *Core, s Scope) error {
	err := c.ready(ctx, s)
	return err
}

// ComposeExists is the list an exists request of key under s sends.
func ComposeExists(c *Core, key Key, s Scope) (backend.ListRequest, keyTarget, error) {
	list, target, err := c.composeExists(key, s)
	return list, target, err
}

// ComposeReplace is the patch a replace request sends.
func ComposeReplace(ctx context.Context, c *Core, req *ReplaceRequest) (*patch.ParsedPatch, error) {
	parsed, err := c.composeReplace(ctx, req)
	return parsed, err
}

// ScanRowsOver scans rows as c's rows.
func ScanRowsOver(c *Core, rows backend.Rows, columns []string, capacity int) (RowSlice, error) {
	scanned, err := c.scanRowsOver(rows, columns, capacity)
	return scanned, err
}

// KeyColumnsOf is c's key.
func KeyColumnsOf(c *Core) keyColumns {
	kc := c.keyColumns()
	return kc
}

// Typing is the catalog p types columns by.
func Typing(p *Provider) core.Catalog {
	catalog := p.typing()
	return catalog
}

// PointHeld points h at target.
func PointHeld(h *heldDocument, target reflect.Value) {
	h.point(target)
}

// DecodeHeld decodes h into its target.
func DecodeHeld(h *heldDocument) error {
	err := h.decode()
	return err
}

// CheckTargets checks that rows, the keys of a batch's targets, are c's keys
// want, in any order, when the database compares texts as compare says.
func CheckTargets(c *Core, want, rows []Key, compare backend.CompareTexts) error {
	target, err := c.keyTarget(want, "update batch key")
	if err != nil {
		return err
	}
	sink := &batchSink{r: c, pairs: c.newKeyPairs(target)}
	sink.match, err = sink.pairs.pair(rows, compare)
	if err != nil {
		return err
	}
	err = sink.Check()
	return err
}

// CompareKeys orders a and b as kc's canonical order does.
func CompareKeys(kc keyColumns, a, b Key) (int, error) {
	order, err := kc.compare(a, b)
	return order, err
}

// KeyIdentity is key's identity under kc.
func KeyIdentity(kc keyColumns, key Key) (string, error) {
	id, err := kc.identity(key)
	return id, err
}

// NewHeldDocument is a held document of the JSON column name, its member
// spelling checked by keys when keys is not nil.
func NewHeldDocument(name string, keys jsonkeys.Validator) heldDocument {
	held := heldDocument{column: &rowColumn{name: name, keys: keys}}
	return held
}

// NewTimestampColumn is a timestamp column scanning into target.
func NewTimestampColumn(target reflect.Value) timestampColumn {
	column := timestampColumn{target: target}
	return column
}

// NewKeyColumns is the key of the columns names, of types.
func NewKeyColumns(names []string, types []core.TypeInfo) keyColumns {
	kc := keyColumns{names: names, types: types}
	return kc
}

// ProviderOf is the provider c runs on.
func ProviderOf(c *Core) *Provider {
	return c.provider
}

// DialectOf is the dialect c compiles to.
func DialectOf(c *Core) filtersql.Dialect {
	return c.dialect
}

// TextDocuments are the fields c scans from a document's text.
func TextDocuments(c *Core) []string {
	return c.textDocuments
}

// CachedDocument is the schema document c's cache holds, nil before one
// is built.
func CachedDocument(c *Core) *builtDocument {
	doc := c.doc.built.Load()
	return doc
}

// CheckVerdict is the verdict c's catalog check holds, nil before one.
func CheckVerdict(c *Core) *checkVerdict {
	verdict := c.check.verdict.Load()
	return verdict
}

// TableFlights is the number of table reads c's catalog has started.
func TableFlights(c *Core) int {
	catalog := c.check.catalog
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	flights := len(catalog.tableFlights)
	return flights
}

// DocumentJSON is doc's encoded document.
func DocumentJSON(doc *builtDocument) []byte {
	return doc.json
}

// DocumentRevision is doc's revision.
func DocumentRevision(doc *builtDocument) string {
	return doc.revision
}

// EncodedJSON is s's encoded document.
func EncodedJSON(s EncodedSchema) []byte {
	return s.json
}

// CompiledUpdate is the statement p compiled.
func CompiledUpdate(p *UpdatePlan) *sqlplan.Update {
	return p.compiled
}

// Expansions are the expansions req reads.
func Expansions(req *ListRequest) []listExpansion {
	return req.expand
}

// RequestedPageSize is req's page size as parsed, a request for no rows
// included.
func RequestedPageSize(req *ListRequest) int {
	return req.pageSize
}

// ExpansionName is the relation or path e expands.
func ExpansionName(e listExpansion) string {
	return e.path
}

// ExpansionPerOwner is the most rows e reads for one listed row.
func ExpansionPerOwner(e listExpansion) int {
	return e.perOwner
}

// Composing is c composing every statement on each call: it keeps none.
func Composing(c *Core) *Core {
	composing := new(Core)
	*composing = *c
	composing.kept = nil
	return composing
}

// KeptGet is the statement c keeps for a get of key under s, locking its row
// when lock holds, and whether it keeps one.
func KeptGet(c *Core, key Key, s Scope, lock bool) (*sqlplan.Statement, bool, error) {
	target, err := c.keyTarget([]Key{key}, "get key")
	if err != nil {
		return nil, false, err
	}
	cfg := getConfig{lock: lock}
	list, kept, err := c.keptGetOf(nil, target.Keys[0], s, cfg)
	return list.page, kept, err
}

// KeptRow reports whether c keeps the WHERE of a write of the row of key under
// s.
func KeptRow(c *Core, key Key, s Scope) (bool, error) {
	target, err := c.keyTarget([]Key{key}, "target key")
	if err != nil {
		return false, err
	}
	scope, err := c.bindWriteScope(s, c.Cfg.Now())
	if err != nil {
		return false, err
	}
	where := c.keptRowOf(target.Keys, nil, scope, nil)
	kept := where != nil
	return kept, nil
}

// KeptCount is the number of statements c keeps, and KeptMost the most any
// resource can.
func KeptCount(c *Core) int {
	count := 0
	for i := range c.kept.gets {
		get := c.kept.gets[i].Load()
		if get != nil {
			count++
		}
	}
	for i := range c.kept.rows {
		row := c.kept.rows[i].Load()
		if row != nil {
			count++
		}
	}
	insert := c.kept.insert.Load()
	if insert != nil {
		count++
	}
	return count
}

const KeptMost = getShapes + rowShapes + 1
