package filtersql

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/canonical"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/internal/dialect"
	"github.com/ashtonian/quarry/internal/jsonmerge"
)

// ChangedCondition is column IS DISTINCT FROM expr and, where a type's
// equality is coarser than the text a read returns, their texts compared
// under "C" collation; a document compares by its canonical jsonb text,
// whatever its column's type, a decimal by value alone, and bytes and what a
// type writes itself by the column's text (pgStoredChanged). It is one
// operand, which a caller may AND or OR.
func (postgresDialect) ChangedCondition(column, expr string, t core.TypeInfo) (string, error) {
	changedCondition, err := pgChangedCondition(column, expr, t)
	return changedCondition, err
}

func pgChangedCondition(column, expr string, t core.TypeInfo) (string, error) {
	if t.WritesItself() || t.Type == core.FieldTypeBytes {
		changedCondition := pgStoredChanged(column, expr)
		return changedCondition, nil
	}
	kind, byForm := canonical.KindOf(t)
	switch {
	case byForm && kind == canonical.Document:
		changedCondition := pgDocumentChanged(column, expr)
		return changedCondition, nil
	case equalityIsExact(t.Type):
		changedCondition := column + " IS DISTINCT FROM " + expr
		return changedCondition, nil
	}
	// The type's equality can be coarser than the text a read returns, so the
	// text decides. The equality goes first because PostgreSQL types a
	// placeholder at its first use and the WHERE precedes the SET clause: it
	// types the placeholder as the column (an enum, a domain), where a first
	// use as text would not. Parenthesized, the OR stays one operand when a
	// caller ANDs it beside a tenant predicate.
	changedCondition := "(" + column + " IS DISTINCT FROM " + expr + " OR " + column + `::text COLLATE "C" IS DISTINCT FROM (` + expr + ")::text)"
	return changedCondition, nil
}

// equalityIsExact reports whether PostgreSQL holds two values of type t equal
// only when a read returns one value for both, so the equality alone says what
// changed and no row's value is written out as text. It does not for a float's
// zero sign, an interval's units, citext, a nondeterministic collation, or an
// array of any of them. A decimal's value has no scale (core.DecimalText binds
// 1.50 as 1.5), and a numeric(p,s) column pads every value to s, so its text
// would differ from the bound value's on every write.
func equalityIsExact(t core.FieldType) bool {
	switch t {
	case core.FieldTypeDecimal, core.FieldTypeInt, core.FieldTypeBool, core.FieldTypeUUID,
		core.FieldTypeTimestamp, core.FieldTypeDate, core.FieldTypeTime:
		return true
	}
	return false
}

// pgStoredChanged compares a column of bytes, or one whose type writes its
// own value (core.TypeInfo.WritesItself), with expr by the text the column's
// type gives each. It asks nothing else of either: the value may be no JSON, and
// the column's type may have no equality operator, as json has none.
func pgStoredChanged(column, expr string) string {
	written := pgTypedAs(column, expr)
	storedChanged := column + `::text COLLATE "C" IS DISTINCT FROM (` + written + ")::text"
	return storedChanged
}

// pgTypedAs is expr, a value written to column, typed as the column where it
// is a bare placeholder: a cast would type the placeholder itself, which the
// SET clause then assigns, and a CASE gives its branches one type without
// comparing them.
func pgTypedAs(column, expr string) string {
	if !pgPlaceholder(expr) {
		return expr
	}
	typed := "(CASE WHEN false THEN " + column + " ELSE " + expr + " END)"
	return typed
}

// pgPlaceholder reports whether expr is a bare placeholder ($n).
func pgPlaceholder(expr string) bool {
	digits, ok := strings.CutPrefix(expr, "$")
	matched := ok && digits != "" && strings.Trim(digits, "0123456789") == ""
	return matched
}

// MonotonicStamp is the later of bound and the stored stamp plus step
// (pgMonotonicStamp).
func (postgresDialect) MonotonicStamp(column, bound string, step time.Duration) (string, error) {
	stamp := pgMonotonicStamp(column, bound, step)
	return stamp, nil
}

// pgMonotonicStamp is GREATEST(bound, column + INTERVAL 'n microseconds'),
// which PostgreSQL and CockroachDB read alike. GREATEST skips a NULL
// stored stamp, and an UPDATE that waited for the row's lock evaluates it
// on the version it locks, so the writer that locks the row second stamps
// it later whichever read its clock first.
func pgMonotonicStamp(column, bound string, step time.Duration) string {
	micros := strconv.FormatInt(step.Microseconds(), 10)
	stamp := "GREATEST(" + bound + ", " + column + " + INTERVAL '" + micros + " microseconds')"
	return stamp
}

// ChangedDocumentCondition compares the column and the jsonb document a
// merge or the member methods built by their canonical jsonb text, whatever
// type the column has.
func (postgresDialect) ChangedDocumentCondition(column, doc string) (string, error) {
	changedDocumentCondition := pgDocumentChanged(column, doc)
	return changedDocumentCondition, nil
}

// pgDocumentChanged compares a document column with expr as documents, the
// column read as jsonb: json has no equality operator, a text column's
// equality is its text's, and jsonb's text is canonical — key order and
// whitespace do not count, a number's written form does. A text column
// that holds no JSON fails the cast, and so the statement. The cast
// alone would type a placeholder as json, which a batch's CASE over its
// rows cannot hold beside a jsonb or text column, so it takes the column's
// type first.
func pgDocumentChanged(column, expr string) string {
	written := pgTypedAs(column, expr)
	documentChanged := column + `::jsonb::text COLLATE "C" IS DISTINCT FROM (` + written + ")::json::jsonb::text"
	return documentChanged
}

// AssignedDocument is doc in its column's type, where the dialect's catalog
// (WithCatalog) declares it (pgAssignedDocument), and doc otherwise: jsonb
// and a typed array compare by value.
func (d postgresDialect) AssignedDocument(table, column, doc string, t core.TypeInfo) string {
	assigned := pgAssignedDocument(d.catalog, table, column, doc, t)
	return assigned
}

// AssignedValue is value as MarshalValue binds it, as text where the catalog
// the dialect holds declares column of table json, jsonb or one of text, and
// as a native array's elements where it declares one, whatever the list's type
// writes itself.
func (d postgresDialect) AssignedValue(table, column string, value any, t core.TypeInfo) (any, error) {
	bound, err := pgAssignedValue(d.catalog, table, column, value, t)
	return bound, err
}

// pgAssignedValue is value as MarshalValue binds it for column as catalog,
// nil for none, declares it (core.TypeInfo.StoredIn), but for bytes, a byte
// column's or those a type writes its text as, bound as a string for a column
// declared json, jsonb or one of text: pgx sends bytes to a parameter whose
// type it does not know (a citext, a CockroachDB domain, any parameter in the
// exec and simple protocol modes) as bytea's hex.
func pgAssignedValue(catalog *core.Catalog, table, column string, value any, t core.TypeInfo) (any, error) {
	var declared core.CatalogColumn
	if catalog != nil {
		declared, _ = catalog.Column(table, column)
	}
	t = t.StoredIn(declared)
	bound, err := pgMarshalValue(value, t)
	if err != nil {
		return nil, err
	}
	if !readsDocumentText(declared) {
		return bound, nil
	}
	written := bound
	_, valuer := bound.(driver.Valuer)
	if valuer && t.WritesItself() {
		written, err = corevalue.StorageValue(t, bound)
		if err != nil {
			return nil, err
		}
	}
	raw, isBytes := written.([]byte)
	if !isBytes {
		return bound, nil
	}
	if t.Type == core.FieldTypeBytes && core.SQLType(declared.Base).IsJSON() {
		var encoded []byte
		encoded, err = json.Marshal(raw)
		if err != nil {
			return nil, err
		}
		document := string(encoded)
		return document, nil
	}
	text := string(raw)
	return text, nil
}

// readsDocumentText reports whether declared, a column's type, reads a
// document from its text, through any domain: json, jsonb or one of text.
func readsDocumentText(declared core.CatalogColumn) bool {
	reads := declared.Base == "json" || declared.Base == "jsonb" || textTypeName(declared.Base)
	return reads
}

// pgAssignedDocument is doc, the jsonb document a merge or the member
// methods built, cast to json or text where catalog declares column of table
// one, through any domain. A SET clause assigns jsonb to either, but a batch
// assigns through a CASE beside the stored column, whose branches need one
// type. Every type of text but citext takes text: a cast to the column's own
// would cut the document to a character's default width of one. CockroachDB
// reads no placeholder as both citext and text, so citext takes its own.
func pgAssignedDocument(catalog *core.Catalog, table, column, doc string, t core.TypeInfo) string {
	if catalog == nil || !core.IsDocument(t.Type) {
		return doc
	}
	declared, _ := catalog.Column(table, column)
	switch {
	case declared.Base == "json", declared.Base == "citext":
		assigned := doc + "::" + declared.Base
		return assigned
	case textTypeName(declared.Base):
		assigned := doc + "::text"
		return assigned
	}
	return doc
}

// MergePatch compiles the merge level by level over jsonb (pgMerge.level):
// PostgreSQL has no RFC 7396 function. The document is read as jsonb
// whatever its column's type (MemberDocument), since no cast makes a json
// or text column a jsonb function's argument, and the jsonb result assigns
// back to a jsonb, json or text column.
func (d postgresDialect) MergePatch(doc string, patch map[string]any, wholes jsonmerge.Wholes, bind func(any) string) (string, error) {
	mergePatch, err := pgMergePatch(d, doc, patch, wholes, bind)
	return mergePatch, err
}

func pgMergePatch(d postgresFamily, doc string, patch map[string]any, wholes jsonmerge.Wholes, bind func(any) string) (string, error) {
	doc, err := d.MemberDocument(doc)
	if err != nil {
		return "", err
	}
	m := &pgMerge{wholes: wholes, bind: bind}
	mergePatch, err := m.level(doc, patch, nil)
	return mergePatch, err
}

// pgMerge compiles one merge patch (postgresDialect.MergePatch): wholes
// are the objects of the patch written whole, by pointer, and levels counts
// the levels that name their target, each alias its own.
type pgMerge struct {
	wholes jsonmerge.Wholes
	bind   func(any) string
	levels int
}

// level compiles the merge of patch, the patch's object at at, into the
// document target: the target when it is an object (else {}), minus the
// deleted keys, joined with one bound jsonb object holding the scalar and
// array members and the objects written whole whatever the target holds
// (jsonmerge.Wholes.Replaced), and one two-argument jsonb_build_object per
// object that merges, which, where the target may hold none
// (jsonmerge.Wholes.Absent), is the nested merge where the target holds an
// object there and its whole document where it holds none. A level with
// objects that merge names its target once in a scalar subquery, and each
// nested level reads its own target from that name, so target is evaluated
// once, the SQL and its arguments grow linearly with the patch, and no
// call nears PostgreSQL's 100-argument limit however wide a level is.
func (m *pgMerge) level(target string, patch map[string]any, at []string) (string, error) {
	self := "COALESCE(jsonb_path_query_first(" + target + `, 'strict $ ? (@.type() == "object")'), '{}'::jsonb)`
	alias := ""
	if m.nests(patch, at) {
		alias = fmt.Sprintf("_merge%d", m.levels)
		m.levels++
		self, target = alias+".doc", self
	}
	var deleted []string
	members := map[string]any{}
	var nested []string
	for _, k := range corebase.SortedKeys(patch) {
		switch v := patch[k].(type) {
		case nil:
			deleted = append(deleted, k)
		case map[string]any:
			below := append(slices.Clip(at), k)
			replaced, whole := m.wholes.Replaced[core.FormatPointer(below...)]
			if whole {
				members[k] = replaced
				continue
			}
			key := m.bind(k) + "::text"
			member := "(" + self + " -> " + key + ")"
			sub, err := m.level(member, v, below)
			if err != nil {
				return "", err
			}
			absent, mayBeAbsent := m.wholes.Absent[core.FormatPointer(below...)]
			if mayBeAbsent {
				sub = "(CASE WHEN COALESCE(jsonb_typeof(" + member + ") = 'object', FALSE) THEN " + sub + " ELSE " + m.bind(string(absent)) + "::jsonb END)"
			}
			nested = append(nested, "jsonb_build_object("+key+", "+sub+")")
		default:
			members[k] = v
		}
	}
	var expr strings.Builder
	expr.WriteString(self)
	if len(deleted) > 0 {
		removed := pgArray(deleted)
		expr.WriteString(" - ")
		expr.WriteString(m.bind(removed))
		expr.WriteString("::text[]")
	}
	if len(members) > 0 {
		doc, err := coretext.Marshal(members)
		if err != nil {
			err = fmt.Errorf("merge members: %w", err)
			return "", err
		}
		expr.WriteString(" || ")
		expr.WriteString(m.bind(string(doc)))
		expr.WriteString("::jsonb")
	}
	for _, n := range nested {
		expr.WriteString(" || ")
		expr.WriteString(n)
	}
	if alias == "" {
		merge := "(" + expr.String() + ")"
		return merge, nil
	}
	merge := "(SELECT " + expr.String() + " FROM (SELECT " + target + " AS doc) AS " + alias + ")"
	return merge, nil
}

// nests reports whether patch, the merge's object at at, holds an object
// that merges.
func (m *pgMerge) nests(patch map[string]any, at []string) bool {
	for k, v := range patch {
		_, object := v.(map[string]any)
		if !object {
			continue
		}
		_, replaced := m.wholes.Replaced[core.FormatPointer(append(slices.Clip(at), k)...)]
		if !replaced {
			return true
		}
	}
	return false
}

// ArrayAppend is array_append over the array, a NULL one as the untyped
// '{}', which takes the column's array type, so BIGINT[] and UUID[] columns
// append as well as TEXT[]. The element binds as a value of the column's
// element type (MarshalValue), which types the parameter. It keeps element
// order; the UPDATE's row lock serialises concurrent appenders without
// losing values.
func (d postgresDialect) ArrayAppend(table, column, array string, element any, t core.TypeInfo, bind func(any) string) (string, error) {
	declared, err := d.declaredColumn(table, column)
	if err != nil {
		return "", err
	}
	arrayAppend, err := pgArrayAppend(d, declared, array, element, t, bind)
	return arrayAppend, err
}

func pgArrayAppend(d postgresFamily, declared core.CatalogColumn, array string, element any, t core.TypeInfo, bind func(any) string) (string, error) {
	value, err := d.MarshalValue(element, t)
	if err != nil {
		return "", err
	}
	appended := pgElement(declared, bind(value))
	arrayAppend := "array_append(COALESCE(" + array + ", '{}'), " + appended + ")"
	return arrayAppend, nil
}

// pgElement is param as an element of an array column declared as declared: a
// placeholder takes the element's type where it stands, and a text an update of
// several rows reads (dialect.RowText) is cast to it.
func pgElement(declared core.CatalogColumn, param string) string {
	element, array := strings.CutSuffix(declared.Base, "[]")
	if !array || pgPlaceholder(param) {
		return param
	}
	cast := castTo(param, castable(element))
	return cast
}

// MemberDocument reads expr as jsonb, whatever type its column has (jsonb,
// json or text): jsonb_set, #- and #> take jsonb.
func (postgresDialect) MemberDocument(expr string) (string, error) {
	memberDocument, err := pgMemberDocument(expr)
	return memberDocument, err
}

func pgMemberDocument(expr string) (string, error) {
	memberDocument := expr + "::jsonb"
	return memberDocument, nil
}

// SetMember is jsonb_set, which creates a missing last member: the
// member's path bound as text[], its value as jsonb.
func (postgresDialect) SetMember(doc string, member []string, value json.RawMessage, bind func(any) string) (string, error) {
	setMember, err := pgSetMember(doc, member, value, bind)
	return setMember, err
}

func pgSetMember(doc string, member []string, value json.RawMessage, bind func(any) string) (string, error) {
	path := pgMemberPath(member, bind)
	setMember := "jsonb_set(" + doc + ", " + path + ", " + bind(string(value)) + "::jsonb, true)"
	return setMember, nil
}

// RemoveMember is #-, the member's path bound as text[].
func (postgresDialect) RemoveMember(doc string, member []string, bind func(any) string) (string, error) {
	removeMember, err := pgRemoveMember(doc, member, bind)
	return removeMember, err
}

func pgRemoveMember(doc string, member []string, bind func(any) string) (string, error) {
	removeMember := "(" + doc + " #- " + pgMemberPath(member, bind) + ")"
	return removeMember, nil
}

// HasMember reads the member with #>, NULL where it is missing.
func (postgresDialect) HasMember(doc string, member []string, bind func(any) string) (string, error) {
	s, err := pgHasMember(doc, member, bind)
	return s, err
}

func pgHasMember(doc string, member []string, bind func(any) string) (string, error) {
	s := "((" + doc + " #> " + pgMemberPath(member, bind) + ") IS NOT NULL)"
	return s, nil
}

// IsObject is jsonb_typeof of the member, read with #>.
func (postgresDialect) IsObject(doc string, member []string, bind func(any) string) (string, error) {
	isObject, err := pgIsObject(doc, member, bind)
	return isObject, err
}

func pgIsObject(doc string, member []string, bind func(any) string) (string, error) {
	if len(member) > 0 {
		doc = "(" + doc + " #> " + pgMemberPath(member, bind) + ")"
	}
	isObject := "COALESCE(jsonb_typeof(" + doc + ") = 'object', FALSE)"
	return isObject, nil
}

// DropEmptyMember names doc once in a scalar subquery, as pgMerge names a
// level's target, and compares the member with jsonb's empty object and
// array.
func (postgresDialect) DropEmptyMember(doc string, member []string, bind func(any) string) (string, error) {
	dropped, err := pgDropEmptyMember(doc, member, bind)
	return dropped, err
}

func pgDropEmptyMember(doc string, member []string, bind func(any) string) (string, error) {
	path := pgMemberPath(member, bind)
	dropped := "(SELECT CASE WHEN _emptied.doc #> " + path + " IN ('{}'::jsonb, '[]'::jsonb) THEN _emptied.doc #- " + path +
		" ELSE _emptied.doc END FROM (SELECT " + doc + " AS doc) AS _emptied)"
	return dropped, nil
}

// pgMemberPath binds member as the text[] path #>, #- and jsonb_set take.
// No token holds U+0000, which a text element cannot: patch refuses one
// where it parses the path.
func pgMemberPath(member []string, bind func(any) string) string {
	path := pgArray(member)
	memberPath := bind(path) + "::text[]"
	return memberPath
}

// RelationRows reads the owners and the values back as rows of their key
// columns alone (keySetOn.pgRows), each column's values one parameter
// typed as rel.JoinTable's column: a key's Go type does not name its
// column's type (a string key of a uuid column), but for a number wider than
// its column, typed as a comparison types it (comparedType). No other column
// of the pair table is read, so one the pairs leave out takes its default
// whatever its type. The tenant binds as one parameter typed as its
// column (pgColumnTyped).
func (d postgresDialect) RelationRows(rel *core.RelationSchema, owners, values []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error) {
	relationRows, err := pgRelationRows(d, rel, owners, values, tenant, bind)
	return relationRows, err
}

func pgRelationRows(d postgresFamily, rel *core.RelationSchema, owners, values []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error) {
	read := aliasColumns(d, "")
	ownerSet, err := newKeySet(rel.JoinTable, read, rel.SourceColumns, rel.SourceTypes, owners)
	if err != nil {
		err = fmt.Errorf("owners: %w", err)
		return core.PairRows{}, err
	}
	valueSet, err := newKeySet(rel.JoinTable, read, rel.TargetColumns, rel.TargetTypes, values)
	if err != nil {
		err = fmt.Errorf("values: %w", err)
		return core.PairRows{}, err
	}
	ownerRows, err := ownerSet.pgRows(d, "o", rel.SourceColumns, bind)
	if err != nil {
		err = fmt.Errorf("owners: %w", err)
		return core.PairRows{}, err
	}
	valueRows, err := valueSet.pgRows(d, "v", rel.TargetColumns, bind)
	if err != nil {
		err = fmt.Errorf("values: %w", err)
		return core.PairRows{}, err
	}
	rows := core.PairRows{
		Sources: make([]string, len(rel.SourceColumns)),
		Targets: make([]string, len(rel.TargetColumns)),
		From:    " FROM " + ownerRows + ", " + valueRows,
	}
	for i, c := range rel.SourceColumns {
		rows.Sources[i] = qualified(d, "o", c)
	}
	for i, c := range rel.TargetColumns {
		rows.Targets[i] = qualified(d, "v", c)
	}
	rows.Tenant, err = pgPairTenant(d, rel, tenant, bind)
	if err != nil {
		return core.PairRows{}, err
	}
	return rows, nil
}

// RelationPairRows reads the pairs back as rows of the pair table's source
// and target columns, each column's values one parameter typed as
// RelationRows types owners and values.
func (d postgresDialect) RelationPairRows(rel *core.RelationSchema, pairs []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error) {
	pairRows, err := pgRelationPairRows(d, rel, pairs, tenant, bind)
	return pairRows, err
}

func pgRelationPairRows(d postgresFamily, rel *core.RelationSchema, pairs []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error) {
	columns := slices.Concat(rel.SourceColumns, rel.TargetColumns)
	types := slices.Concat(rel.SourceTypes, rel.TargetTypes)
	read := aliasColumns(d, "")
	set, err := newKeySet(rel.JoinTable, read, columns, types, pairs)
	if err != nil {
		err = fmt.Errorf("pairs: %w", err)
		return core.PairRows{}, err
	}
	names := pairColumnNames(columns)
	pairRows, err := set.pgRows(d, "p", names, bind)
	if err != nil {
		err = fmt.Errorf("pairs: %w", err)
		return core.PairRows{}, err
	}
	rows := core.PairRows{
		Sources: make([]string, len(rel.SourceColumns)),
		Targets: make([]string, len(rel.TargetColumns)),
		From:    " FROM " + pairRows,
	}
	for i := range rel.SourceColumns {
		rows.Sources[i] = qualified(d, "p", names[i])
	}
	for i := range rel.TargetColumns {
		rows.Targets[i] = qualified(d, "p", names[len(rel.SourceColumns)+i])
	}
	rows.Tenant, err = pgPairTenant(d, rel, tenant, bind)
	if err != nil {
		return core.PairRows{}, err
	}
	return rows, nil
}

// RelationOwnerRows joins the owners with the targets read back as rows of
// the pair table's target columns, typed as RelationRows types values, and of
// their owners' positions.
func (d postgresDialect) RelationOwnerRows(rel *core.RelationSchema, owners dialect.OwnerRows, targets []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error) {
	ownerRows, err := pgRelationOwnerRows(d, rel, owners, targets, tenant, bind)
	return ownerRows, err
}

func pgRelationOwnerRows(d postgresFamily, rel *core.RelationSchema, owners dialect.OwnerRows, targets []core.Key, tenant *core.PairTenant, bind func(any) string) (core.PairRows, error) {
	set, err := newKeySet(rel.JoinTable, aliasColumns(d, ""), rel.TargetColumns, rel.TargetTypes, targets)
	if err != nil {
		err = fmt.Errorf("values: %w", err)
		return core.PairRows{}, err
	}
	arrays, err := set.pgArrays(d, bind)
	if err != nil {
		err = fmt.Errorf("values: %w", err)
		return core.PairRows{}, err
	}
	rows := core.PairRows{
		Sources: make([]string, len(rel.SourceColumns)),
		Targets: make([]string, len(rel.TargetColumns)),
	}
	names := slices.Clone(rel.TargetColumns)
	if owners.At != nil {
		names = append(names, owners.Position)
		arrays = append(arrays, bind(owners.At)+"::bigint[]")
		rows.Where = []string{qualified(d, owners.Alias, owners.Position) + " = " + qualified(d, "v", owners.Position)}
	}
	rows.From = " FROM " + d.QuoteIdent(owners.Alias) + ", " + pgUnnested(d, "v", names, arrays)
	for i, c := range rel.SourceColumns {
		rows.Sources[i] = qualified(d, owners.Alias, c)
	}
	for i, c := range rel.TargetColumns {
		rows.Targets[i] = qualified(d, "v", c)
	}
	rows.Tenant, err = pgPairTenant(d, rel, tenant, bind)
	if err != nil {
		return core.PairRows{}, err
	}
	return rows, nil
}

// NoneOf is an anti-join on the key's columns, which is hashed. NOT IN is not
// one: it must answer NULL for a NULL, which PostgreSQL hashes only within
// work_mem, and CockroachDB compares row by row.
func (postgresDialect) NoneOf(row, given []string, rows core.PairRows) string {
	none := pgNoneOf(row, given, rows)
	return none
}

func pgNoneOf(row, given []string, rows core.PairRows) string {
	conds := slices.Clone(rows.Where)
	for i := range row {
		conds = append(conds, given[i]+" = "+row[i])
	}
	none := "NOT EXISTS (SELECT 1" + rows.From + " WHERE " + strings.Join(conds, " AND ") + ")"
	return none
}

// pairColumnNames are the names pairs' rows read columns, a pair table's
// source and then its target columns, under: each its own, but the second
// of a column that holds the tenant in both keys, named apart.
func pairColumnNames(columns []string) []string {
	names := make([]string, len(columns))
	for i, c := range columns {
		names[i] = c
		if slices.Contains(columns[:i], c) {
			names[i] = dialect.NameApart(c, func(name string) bool {
				held := dialect.NamedIn(columns, name)
				return held
			})
		}
	}
	return names
}

// pgPairTenant is the tenant every pair is written for, bound as one
// parameter typed as rel's tenant column (pgColumnTyped); empty without
// one.
func pgPairTenant(d postgresFamily, rel *core.RelationSchema, tenant *core.PairTenant, bind func(any) string) (string, error) {
	if tenant == nil {
		return "", nil
	}
	value := tenant.Value
	var err error
	if value != nil {
		value, err = d.param(core.TypeOf(reflect.TypeOf(value)), value)
		if err != nil {
			err = fmt.Errorf("tenant: %w", err)
			return "", err
		}
	}
	typed, err := pgColumnTyped(d, rel.JoinTable, rel.TenantColumn, bind(value), false)
	if err != nil {
		return "", err
	}
	return typed, nil
}
