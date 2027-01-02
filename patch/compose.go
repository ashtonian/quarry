package patch

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/jsonmerge"
	"github.com/ashtonian/quarry/internal/patchplan"
	"github.com/ashtonian/quarry/quarryerr"
)

// ComposedPatch is a parsed patch composed into the update it makes of a
// row, decided once for every store that applies it: the columns it
// assigns and what each becomes, the server's stamps and counters, the RFC
// 6902 preconditions the stored row decides, and the relation operations.
// patchsql.Render renders one for a SQL dialect, and a store that holds rows
// itself applies one to a row's stored values (Apply), so both make the same
// decisions and refuse the same patches. It is immutable and safe for
// concurrent use.
type ComposedPatch struct {
	// columns are the patch's columns, in first-touched order.
	columns []*columnChange
	// sets are the columns the update writes as its own change, in the
	// order they were named (WithSetTimestamp, WithSetNull).
	sets []patchplan.Set
	// stamps are the stamped columns, in the order they were named.
	stamps []patchplan.Stamp
	// increments are the counted columns, in the order they were named.
	increments    []string
	preconditions []Precondition
	relations     []RelationPatchOp
	// touch marks the update of a row whose memberships moved (Touch): it
	// writes the row with nothing of its own to assign.
	touch bool
}

// ComposePatch composes p for any store, with the options that decide what
// the update writes beyond the patch: WithSetTimestamp, WithSetNull,
// WithAutoTimestamp, WithAutoTimestampAt, WithMonotonicTimestamp,
// WithAutoTimestampSQL, WithIncrement, WithCatalogColumns and
// WithTimeFunc, and with WithFindingsJudged, which admits a patch with
// findings.
//
// Scalar-column operations fold, in order, into one change per column:
// replace and add set the column to the value, remove sets it to NULL,
// array_append and an add at a native array's end ("/tags/-") append, and
// an RFC 7396 merge merges into whatever the column holds at that point in
// the sequence. Operations before a column's final replace, add or remove
// are overwritten. Columns appear in first-touched order. An add, replace or
// remove below a JSON document field changes the stored document, sibling
// members kept, with the RFC 6902 preconditions the patch's earlier
// operations do not settle in Preconditions. Operations on a relation
// (PathSchema.Relation) split off into RelationOps, for the store to apply to
// the pairs of the rows it wrote, in the same transaction.
//
// What no store writes is refused, never skipped, so a patch is refused alike
// whatever applies it: test (E2068), move and copy, an array element other
// than an add at a native array's end, a member whose name reads as an array
// index where the document's type does not make its parent an object,
// array_append below a field or on a document (E2070), a member operation
// the patch's own operations make fail, a relation operation's target key
// above int64 (E2077), a relation verb a relation does not take, a patch no
// parser produced (ErrUnparsed), and one with findings nothing judged
// (ErrUnjudged). Apply a patch refused as E2068 or E2070 through the typed
// document instead (ApplyValidatedPatch).
func ComposePatch(p *ParsedPatch, opts ...ComposeOption) (*ComposedPatch, error) {
	cfg := newComposeConfig(opts)
	composed, err := compose(p, cfg)
	return composed, err
}

// Plan is the update as data, for the package that renders it
// (patchsql.Render): what it writes of each column, none where the update
// does not write the row. It is quarry's own: its type is internal, and it
// shares the composition's memory, so nothing may write to it.
func (c *ComposedPatch) Plan() patchplan.Update {
	if !c.writes() {
		return patchplan.Update{}
	}
	columns := make([]*patchplan.Column, len(c.columns))
	for i, ch := range c.columns {
		columns[i] = &ch.Column
	}
	plan := patchplan.Update{Columns: columns, Sets: c.sets, Stamps: c.stamps, Increments: c.increments}
	return plan
}

// Columns are the columns the update assigns, in the order patchsql.Render's
// SET clause assigns them: the patch's, first-touched, then the sets, the
// stamps and the increments. None when the update does not write the row:
// an empty patch, or one of relation operations or stamped and counted
// columns alone, without a set, which stamps and counts nothing either. A
// Touch's are its stamps and increments.
func (c *ComposedPatch) Columns() []string {
	if !c.writes() {
		return nil
	}
	out := make([]string, 0, len(c.columns)+len(c.sets)+len(c.stamps)+len(c.increments))
	for _, ch := range c.columns {
		out = append(out, ch.Name)
	}
	for _, set := range c.sets {
		out = append(out, set.Column)
	}
	for _, stamp := range c.stamps {
		out = append(out, stamp.Column)
	}
	out = append(out, c.increments...)
	return out
}

// Assigns reports whether the update assigns a column (Columns): one the
// patch writes or a set, beside the stamps and counters, or a Touch's
// stamps and counters.
func (c *ComposedPatch) Assigns() bool {
	if !c.writes() {
		return false
	}
	assigns := len(c.columns)+len(c.sets)+len(c.stamps)+len(c.increments) > 0
	return assigns
}

// writes reports whether the update writes the row, so that its stamps and
// counters apply: it assigns a column of its own, one the patch writes or
// a set, or it is a Touch.
func (c *ComposedPatch) writes() bool {
	writes := len(c.columns) > 0 || len(c.sets) > 0 || c.touch
	return writes
}

// written are the stamps and the counters the update writes: none unless
// it writes the row (writes).
func (c *ComposedPatch) written() ([]patchplan.Stamp, []string) {
	if !c.writes() {
		return nil, nil
	}
	return c.stamps, c.increments
}

// Touch is the update of a row whose relation memberships the patch moves
// and whose columns it does not write: a membership is part of the row a
// read answers, so its change is a write of the row. It assigns the
// stamps and the counters alone, the stamps at the instant the patch's
// are, so the row is stamped and counted as a write of its columns would
// stamp and count it. A patch composed without stamps or counters has a
// Touch that assigns nothing (Assigns): the row is written, and nothing
// of it changes. Its preconditions, relation operations and change
// predicate are none.
func (c *ComposedPatch) Touch() *ComposedPatch {
	touch := &ComposedPatch{stamps: c.stamps, increments: c.increments, touch: true}
	return touch
}

// Preconditions are what the stored row must hold for the patch's member
// operations to apply, in patch order: a row that fails one is one the
// patch does not apply to, and the first it fails names the operation
// (Precondition.Err).
func (c *ComposedPatch) Preconditions() []Precondition {
	preconditions := slices.Clone(c.preconditions)
	return preconditions
}

// RelationOps are the patch's relation membership changes, in patch order.
func (c *ComposedPatch) RelationOps() []RelationPatchOp {
	relationOps := slices.Clone(c.relations)
	return relationOps
}

// columnChange is what one column's operations fold to: what a store that
// renders it reads (patchplan.Column), and what Apply reads beside it.
type columnChange struct {
	patchplan.Column

	// op is the first of the column's operations (Column.First), which holds
	// what a merge writes of its objects (mergeInto).
	op *PatchOperation
	// merging computes mergeDocument once, in merged or mergeErr: the
	// applications of one composed patch may run together.
	merging  sync.Once
	merged   any
	mergeErr error
	// whole is the change Column.Whole is of.
	whole *columnChange
	// needs are the preconditions Column.Edits' operations have of the
	// document they apply to, by position.
	needs []Precondition
}

// mergeDocument is Merge as the JSON document it decodes to, computed when it
// is first asked for.
func (ch *columnChange) mergeDocument() (any, error) {
	ch.merging.Do(func() {
		ch.merged, ch.mergeErr = documentOf(ch.Merge)
	})
	return ch.merged, ch.mergeErr
}

// named is op as an error names it.
func named(op *PatchOperation) patchplan.Operation {
	operation := patchplan.Operation{Op: string(op.Op), Path: op.Path}
	return operation
}

// namesMember reports whether op writes or reads below its field, where it has
// memberTokens.
func namesMember(op *PatchOperation) bool {
	tokens := memberTokens(op)
	below := len(tokens) > 0
	return below
}

// compose is ComposePatch under cfg.
func compose(p *ParsedPatch, cfg *composeConfig) (*ComposedPatch, error) {
	server, err := serverColumns(cfg)
	if err != nil {
		return nil, err
	}
	err = checkParsed(p)
	if err != nil {
		return nil, err
	}
	if !cfg.findingsJudged {
		err = checkJudged(p)
		if err != nil {
			return nil, err
		}
	}
	c := &ComposedPatch{sets: slices.Clone(cfg.sets)}
	operations := p.inOrder()
	var (
		columns   = make([]string, 0, len(operations)) // first-touched order
		columnOps = make(map[string][]*PatchOperation, len(operations))
	)
	for i, op := range operations {
		if op.Schema != nil && op.Schema.Relation != nil {
			rop, err := buildRelationPatchOp(op)
			if err != nil {
				return nil, err
			}
			c.relations = append(c.relations, rop)
			continue
		}
		err := checkSQLCompilable(op)
		if err != nil {
			return nil, err
		}
		if namesMember(op) {
			err := checkMemberPath(p.schema, op)
			if err != nil {
				return nil, err
			}
		}
		col, err := columnName(op)
		if err != nil {
			return nil, err
		}
		if server[col] {
			// The server owns its stamped and counted columns; its value wins.
			continue
		}
		ops, seen := columnOps[col]
		if !seen {
			columns = append(columns, col)
			// Most columns have one operation: a slice of the patch's own,
			// at its capacity, so that a second one is appended to a copy.
			columnOps[col] = operations[i : i+1 : i+1]
			continue
		}
		columnOps[col] = append(ops, op)
	}
	f := &folder{operations: operations, catalog: cfg.catalog}
	c.columns = make([]*columnChange, 0, len(columns))
	for _, col := range columns {
		ch, err := f.column(col, columnOps[col])
		if err != nil {
			return nil, err
		}
		c.columns = append(c.columns, ch)
	}
	// Columns fold one after another, so the preconditions are put back in
	// patch order: the first one a row fails is the operation that fails.
	slices.SortFunc(f.preconditions, func(x, y Precondition) int {
		compare := cmp.Compare(x.Op, y.Op)
		return compare
	})
	c.preconditions = f.preconditions
	// A patch that writes no column keeps its stamps and counters too: they
	// are its Touch's, which writes a row whose memberships it moves.
	c.stamps = composeStamps(cfg)
	c.increments = slices.Clone(cfg.increments)
	return c, nil
}

// composeStamps are cfg's stamps as an update writes them: a fixed one at
// its time, and every clocked one at one instant, the clock read once.
func composeStamps(cfg *composeConfig) []patchplan.Stamp {
	if len(cfg.stamps) == 0 {
		return nil
	}
	clocked := slices.ContainsFunc(cfg.stamps, func(s stampOption) bool {
		ok := s.sql == "" && !s.fixed
		return ok
	})
	var now time.Time
	if clocked {
		now = cfg.now()
	}
	stamps := make([]patchplan.Stamp, len(cfg.stamps))
	for i, s := range cfg.stamps {
		stamped := patchplan.Stamp{Column: s.column, SQL: s.sql, Step: s.step}
		switch {
		case s.fixed:
			stamped.At = s.at
		case s.sql == "":
			stamped.At = now
		}
		stamps[i] = stamped
	}
	return stamps
}

// folder folds each column's operations: operations are the patch's, and
// preconditions are the member operations' the stored rows decide.
type folder struct {
	operations []*PatchOperation
	// positions are operations' positions in the patch, which preconditions
	// alone name (position).
	positions     map[*PatchOperation]int
	preconditions []Precondition
	// catalog is what the database's catalog declares of the columns, by
	// name (WithCatalogColumns).
	catalog map[string]core.CatalogColumn
}

// position is op's position in the patch.
func (f *folder) position(op *PatchOperation) int {
	if f.positions == nil {
		f.positions = make(map[*PatchOperation]int, len(f.operations))
		for i, operation := range f.operations {
			f.positions[operation] = i
		}
	}
	position := f.positions[op]
	return position
}

// columnType is the type of the column col whose field schema declares, as
// the column stores it (core.TypeInfo.StoredIn).
func (f *folder) columnType(col string, schema *PathSchema) core.TypeInfo {
	stored := schema.column.StoredIn(f.catalog[col])
	return stored
}

// column folds one column's ordered operations into one change. A merge
// patch writes a column with one operation, the only kind that merges, so a
// merge applies to the stored column. Operations on members of a document
// fold in document. Other JSON Patch operations fold: the last whole-value
// operation (replace/add/remove) sets the base and earlier ones are
// overwritten, and appends after it (array_append, or an add at a native
// array's end) fold onto its value, so one value is written; appends with
// no base apply to the stored column.
func (f *folder) column(col string, ops []*PatchOperation) (*columnChange, error) {
	t := f.columnType(col, ops[len(ops)-1].columnSchema())
	if slices.ContainsFunc(ops, func(op *PatchOperation) bool { return op.Merge }) {
		if len(ops) != 1 {
			err := fmt.Errorf("patch: column %s: a merge shares its column with another operation, which no parser produces", col)
			return nil, err
		}
		obj, ok := ops[0].Value.(map[string]any)
		if !ok {
			err := fmt.Errorf("merge value is %s, not an object", corebase.JSONKind(ops[0].Value))
			err = fmt.Errorf("%s for %s: %w", ops[0].Op, ops[0].Path, err)
			return nil, err
		}
		merged := &columnChange{
			Column: patchplan.Column{Name: col, Kind: patchplan.KindMerge, First: named(ops[0]), Type: t, Merge: obj, Drops: ops[0].emptiable},
			op:     ops[0],
		}
		wholes, err := absentWholes(ops[0])
		if err != nil {
			return nil, err
		}
		replaced, err := replacedWholes(ops[0], obj)
		if err != nil {
			return nil, err
		}
		merged.Wholes = jsonmerge.Wholes{Absent: wholes, Replaced: replaced}
		if ops[0].mergedWhole != nil {
			whole, err := f.setChange(col, ops, ops[0], ops[0].mergedWhole)
			if err != nil {
				return nil, err
			}
			merged.whole, merged.Whole = whole, &whole.Column
		}
		if ops[0].wholeRefusal != nil {
			// Where the column holds no document the merge would write its
			// object whole, which is refused: the row must hold one.
			need := Precondition{Op: f.position(ops[0]), Path: ops[0].Path, Column: col, refusal: ops[0].wholeRefusal}
			f.preconditions = append(f.preconditions, need)
		}
		for _, absent := range ops[0].absent {
			refusal := absent.refusal(ops[0].Op, ops[0].Path)
			if refusal == nil {
				continue
			}
			// So below it: the row must hold the object the merge merges into.
			need := Precondition{Op: f.position(ops[0]), Path: ops[0].Path, Column: col, Member: absent.member, refusal: refusal}
			f.preconditions = append(f.preconditions, need)
		}
		return merged, nil
	}
	if slices.ContainsFunc(ops, namesMember) {
		column, err := f.document(col, ops)
		return column, err
	}
	start := -1
	for i, op := range slices.Backward(ops) {
		if !op.appends() {
			start = i
			break
		}
	}
	later := ops[start+1:]
	for _, op := range later {
		if op.Op == PatchOpArrayAppend && op.Schema.DataType != "" && op.Schema.DataType != core.FieldTypeArray {
			// A JSON-document array (jsonb on PostgreSQL) has no native
			// array_append; the document path applies it.
			notNative := quarryerr.NewError(quarryerr.CodeOpNotSQLCompilable, fmt.Sprintf("array_append on %s (a %s field) compiles to SQL only for native array columns — apply via ApplyValidatedPatch", op.Path, op.Schema.DataType),
				quarryerr.WithPath(op.Path))
			return nil, notNative
		}
	}
	if start < 0 {
		err := appendToWrittenText(t, later[0])
		if err != nil {
			return nil, err
		}
		appends := make([]patchplan.Append, len(later))
		for i, op := range later {
			appends[i] = patchplan.Append{Operation: named(op), Element: op.appended()}
		}
		appended := &columnChange{
			Column: patchplan.Column{Name: col, Kind: patchplan.KindAppend, First: named(ops[0]), Type: t, Appends: appends},
			op:     ops[0],
		}
		return appended, nil
	}
	base := ops[start]
	value, _ := wholeValue(base)
	for _, op := range later {
		var elems []any
		if value != nil {
			arr, ok := corevalue.AnySlice(value)
			if !ok {
				err := fmt.Errorf("array append for %s: base value is %s, not an array", base.Path, corebase.JSONKind(value))
				return nil, err
			}
			elems = slices.Clone(arr)
		}
		// An element no store holds names the operation appending it.
		err := corevalue.StoredInteger(op.appended())
		if err != nil {
			err = patchplan.StorageError(op.Path, err)
			return nil, err
		}
		elems = append(elems, op.appended())
		value = elems
	}
	column, err := f.setChange(col, ops, base, value)
	return column, err
}

// absentWholes are the JSON texts of the objects below op's field, a
// merge's, that it writes whole where the stored document holds none
// (PatchOperation.absent), each by its pointer below the field, nil where
// it writes none. One whose whole write is refused is left out: the update
// holds the row to an object there (Precondition), into which it merges.
func absentWholes(op *PatchOperation) (map[string]json.RawMessage, error) {
	var wholes map[string]json.RawMessage
	for _, absent := range op.absent {
		if len(absent.failures) > 0 {
			continue
		}
		pointer := core.FormatPointer(absent.member...)
		text, err := encodeJSON(absent.whole)
		if err != nil {
			err = fmt.Errorf("patch: %s: encoding the object at %s written whole: %w", op.Path, pointer, err)
			return nil, err
		}
		if wholes == nil {
			wholes = make(map[string]json.RawMessage, len(op.absent))
		}
		wholes[pointer] = text
	}
	return wholes, nil
}

// replacedWholes are the JSON texts of the objects of merge, op's merge
// object, that it writes whole whatever the stored document holds
// (PatchOperation.replaced), each by its pointer below the field, nil where
// it writes none.
func replacedWholes(op *PatchOperation, merge map[string]any) (map[string]json.RawMessage, error) {
	if len(op.replaced) == 0 {
		return nil, nil
	}
	wholes := make(map[string]json.RawMessage, len(op.replaced))
	for _, member := range op.replaced {
		pointer := core.FormatPointer(member...)
		object, _ := documentMember(merge, member)
		text, err := encodeJSON(object)
		if err != nil {
			err = fmt.Errorf("patch: %s: encoding the object at %s written whole: %w", op.Path, pointer, err)
			return nil, err
		}
		wholes[pointer] = text
	}
	return wholes, nil
}

// appendToWrittenText refuses op, the first append to a list the column
// stores (changeAppend), where the column, of type t as the catalog has it,
// holds the text the list's type writes (core.TypeInfo.WritesItself): the
// database cannot append to that text. A native array holds the list's
// elements, and a list the patch writes whole first is appended to here,
// before it is written. Declaring the column JSON would make the list a
// document, whose elements no update reaches either, so the refusal names
// a native array.
func appendToWrittenText(t core.TypeInfo, op *PatchOperation) error {
	if !t.WritesItself() {
		return nil
	}
	message := fmt.Sprintf("%s of '%s': the field is stored as the text its value writes for itself, which need not be an array, so the database cannot append to it; write the list whole",
		op.Op, op.Path)
	err := quarryerr.NewError(quarryerr.CodePatchValueInvalid, message, quarryerr.WithPath(op.Path))
	return err
}

// setChange is the change writing col whole as value, nil for NULL, bound
// and compared as base's path declares it. Operations fold over a document's
// and a list's elements, so a column whose type writes itself takes the
// value as that type here, once it is whole.
func (f *folder) setChange(col string, ops []*PatchOperation, base *PatchOperation, value any) (*columnChange, error) {
	ch := &columnChange{
		Column: patchplan.Column{Name: col, Kind: patchplan.KindSet, First: named(ops[0]), Type: f.columnType(col, base.Schema)},
		op:     ops[0],
	}
	if value == nil {
		return ch, nil
	}
	value, err := typeWritten(ch.Type, base.Schema, value)
	if err != nil {
		refused := operationFailures(invalidValue(err), base.Op, base.Path, position{})
		return nil, refused
	}
	ch.Value, ch.Base = value, named(base)
	return ch, nil
}

// typeWritten is value, what a write sets the field schema declares to whole,
// as its type's driver.Valuer writes it where its column, of type t, holds
// that (core.TypeInfo.WritesItself), and value itself elsewhere.
func typeWritten(t core.TypeInfo, schema *PathSchema, value any) (any, error) {
	if !t.WritesItself() {
		return value, nil
	}
	written, err := writingItself(columnType(schema.GoType), value)
	return written, err
}

// pathType is the column type a path schema declares: its field type and
// storage, and a typed array's element and a number's Go kind.
func pathType(schema *PathSchema) core.TypeInfo {
	t := core.TypeInfo{Type: schema.DataType, SQLType: schema.SQLType}
	if schema.GoType == nil {
		return t
	}
	declared := core.TypeOf(schema.GoType)
	if schema.DataType == core.FieldTypeArray {
		t.Elem = declared.Elem
	}
	t.NumberKind = declared.NumberKind
	t.Valuer = declared.Valuer
	return t
}

// documentFold folds the operations of one JSON document column when some
// of them write a member. Until an operation writes the whole field, the
// document is the stored one: edits are applied to it, and facts hold what
// the earlier member operations settled, so an operation's precondition is
// decided from them or left to the stored row. Once one writes the whole
// field, the document is known: the rest apply to it here, and a
// precondition they fail fails the patch for every row.
type documentFold struct {
	f   *folder
	col string

	known bool
	// doc is the known document as encoding/json decodes it, nil for a
	// removed field; base is the operation that wrote the field whole.
	doc  any
	base *PatchOperation
	// folded marks member operations applied to doc, which is then written
	// in place of base's value.
	folded bool

	// edits are the member writes over the stored document, and needs each
	// one's precondition, by position.
	edits []patchplan.Edit
	needs []Precondition
	facts map[string]memberFact
	// overwritten marks an operation a later whole-field write replaces:
	// RFC 6902 still requires its precondition, but it writes nothing.
	overwritten bool
	// drops are what the member operations since the last whole-field write
	// may leave empty (patchplan.Column.Drops), each once, and dropping holds
	// each one's pointer.
	drops    [][]string
	dropping map[string]bool
}

// A memberFact is what earlier operations made of one member of the stored
// document: absent, or a value.
type memberFact struct {
	absent bool
	value  any
}

// document folds the operations of the document column col, some of which
// write a member. When an operation writes the document whole and the
// members fold onto its value, the column is written whole, as that
// operation's path declares it; otherwise its members are written over the
// stored document.
func (f *folder) document(col string, ops []*PatchOperation) (*columnChange, error) {
	d := &documentFold{f: f, col: col, facts: map[string]memberFact{}, dropping: map[string]bool{}}
	whole := -1
	for i, op := range ops {
		if !namesMember(op) {
			whole = i
		}
	}
	for i, op := range ops {
		d.overwritten = i < whole
		err := d.apply(op)
		if err != nil {
			return nil, err
		}
	}
	if !d.known {
		members := &columnChange{
			Column: patchplan.Column{Name: col, Kind: patchplan.KindMembers, First: named(ops[0]), Edits: d.edits, Drops: d.drops},
			op:     ops[0],
			needs:  d.needs,
		}
		return members, nil
	}
	if d.folded {
		dropEmptied(d.doc, d.drops)
	}
	value := d.doc
	if !d.folded {
		value, _ = wholeValue(d.base)
	}
	document, err := f.setChange(col, ops, d.base, value)
	return document, err
}

func (d *documentFold) apply(op *PatchOperation) error {
	member := memberTokens(op)
	if len(member) == 0 {
		if op.Op != PatchOpReplace && op.Op != PatchOpAdd && op.Op != PatchOpRemove {
			err := notCompilable(op, fmt.Sprintf("%s on %s compiles to SQL only for a native array column", op.Op, op.Path))
			return err
		}
		// Members written next start from what the write leaves: a
		// cleared map is an empty object they are added to.
		value, _ := wholeValue(op)
		doc, err := documentOf(value)
		if err != nil {
			err = fmt.Errorf("%s for %s: %w", op.Op, op.Path, err)
			return err
		}
		d.known, d.doc, d.base, d.folded = true, doc, op, false
		clear(d.facts)
		d.drops = nil
		clear(d.dropping)
		return nil
	}
	if op.Op != PatchOpAdd && op.Op != PatchOpReplace && op.Op != PatchOpRemove {
		err := notCompilable(op, fmt.Sprintf("%s on member %s does not compile to SQL", op.Op, op.Path))
		return err
	}
	var value any
	if op.Op != PatchOpRemove {
		var err error
		value, err = documentOf(op.Value)
		if err != nil {
			err = fmt.Errorf("%s for %s: %w", op.Op, op.Path, err)
			return err
		}
	}
	d.drop(op)
	if d.known {
		doc, ok := applyMember(d.doc, op.Op, member, value)
		if !ok {
			err := d.need(op, member).Err()
			return err
		}
		d.doc, d.folded = doc, true
		return nil
	}
	err := d.require(op, member)
	if err != nil {
		return err
	}
	if !d.overwritten {
		err := d.edit(op, member, value)
		if err != nil {
			err = fmt.Errorf("%s for %s: %w", op.Op, op.Path, err)
			return err
		}
	}
	d.record(op.Op, member, value)
	return nil
}

// drop keeps what op may leave empty (PatchOperation.emptiable) among the
// members the column's update drops once they are empty.
func (d *documentFold) drop(op *PatchOperation) {
	for _, member := range op.emptiable {
		pointer := core.FormatPointer(member...)
		if d.dropping[pointer] {
			continue
		}
		d.dropping[pointer] = true
		d.drops = append(d.drops, member)
	}
}

// need is the precondition op, a member operation, has of the document.
func (d *documentFold) need(op *PatchOperation, member []string) Precondition {
	need := Precondition{Op: d.f.position(op), Path: op.Path, Column: d.col, Member: member, Exists: op.Op != PatchOpAdd}
	return need
}

// require decides op's precondition from the facts, or leaves it to the
// stored row.
func (d *documentFold) require(op *PatchOperation, member []string) error {
	need := d.need(op, member)
	target := member
	if !need.Exists {
		target = member[:len(member)-1]
	}
	if len(target) > 0 {
		state, v := d.lookup(target)
		switch state {
		case memberAbsent:
			err := need.Err()
			return err
		case memberPresent:
			_, object := v.(map[string]any)
			if need.Exists || object {
				return nil
			}
			err := need.Err()
			return err
		}
	}
	d.f.preconditions = append(d.f.preconditions, need)
	return nil
}

type memberState uint8

const (
	memberUnknown memberState = iota
	memberAbsent
	memberPresent
)

// lookup is what the facts settle about member: absent, present with its
// value, or unknown, which only the stored row tells. Earlier operations on
// other members leave it as stored.
func (d *documentFold) lookup(member []string) (memberState, any) {
	for i := len(member); i > 0; i-- {
		fact, ok := d.facts[core.FormatPointer(member[:i]...)]
		if !ok {
			continue
		}
		if fact.absent {
			return memberAbsent, nil
		}
		v, found := documentMember(fact.value, member[i:])
		if found {
			return memberPresent, v
		}
		return memberAbsent, nil
	}
	return memberUnknown, nil
}

// record keeps what op made of member: in the value of the fact on an
// ancestor when there is one, else as the member's own fact, replacing any
// on its descendants.
func (d *documentFold) record(op PatchOp, member []string, value any) {
	for i := len(member) - 1; i > 0; i-- {
		key := core.FormatPointer(member[:i]...)
		fact, ok := d.facts[key]
		if ok {
			fact.value, _ = applyMember(fact.value, op, member[i:], value)
			d.facts[key] = fact
			return
		}
	}
	key := core.FormatPointer(member...)
	for k := range d.facts {
		if strings.HasPrefix(k, key+"/") {
			delete(d.facts, k)
		}
	}
	d.facts[key] = memberFact{absent: op == PatchOpRemove, value: value}
}

// edit writes op over the stored document: a set writes an object's member
// whether or not it exists, which the preconditions make an add's or a
// replace's.
func (d *documentFold) edit(op *PatchOperation, member []string, value any) error {
	e := patchplan.Edit{Operation: named(op), Member: member, Remove: op.Op == PatchOpRemove}
	if !e.Remove {
		text, err := encodeJSON(value)
		if err != nil {
			return err
		}
		e.Value = text
	}
	d.edits = append(d.edits, e)
	d.needs = append(d.needs, d.need(op, member))
	return nil
}
