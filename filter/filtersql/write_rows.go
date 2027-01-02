package filtersql

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"uuid"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/internal/dialect"
)

// UpdateRows is the rows' columns and texts as one array each, unnested in step
// (pgUpdateRows).
func (d postgresDialect) UpdateRows(table, alias string, columns []string, types []core.TypeInfo, texts int) (dialect.UpdateRows, error) {
	updateRows, err := newPGUpdateRows(d, table, alias, columns, types, texts)
	return updateRows, err
}

// UpdateRows is postgresDialect.UpdateRows: CockroachDB reads the same SQL.
func (d cockroachDialect) UpdateRows(table, alias string, columns []string, types []core.TypeInfo, texts int) (dialect.UpdateRows, error) {
	updateRows, err := newPGUpdateRows(d, table, alias, columns, types, texts)
	return updateRows, err
}

// pgUpdateRows is an update's rows on PostgreSQL and CockroachDB: one array
// per column and per text, unnested in step, so one statement text writes any
// number of them.
type pgUpdateRows struct {
	columns writtenColumns
	alias   string
	from    string
}

// newPGUpdateRows is nil where the catalog does not declare a column, whose
// array then has no type.
func newPGUpdateRows(d postgresFamily, table, alias string, columns []string, types []core.TypeInfo, texts int) (dialect.UpdateRows, error) {
	written, err := newWrittenColumns(d, table, columns, types)
	if err != nil {
		return nil, err
	}
	if !written.declared() {
		return nil, nil
	}
	names := make([]string, 0, len(columns)+texts)
	for i := range columns {
		names = append(names, dialect.RowValue(alias, i+1))
	}
	text := newWrittenColumn("", core.TypeInfo{Type: core.FieldTypeString}, core.CatalogColumn{Type: "text", Base: "text"}, "")
	for i := range texts {
		written = append(written, text)
		names = append(names, dialect.RowText(alias, i+1))
	}
	for i := range columns {
		if written[i].comparesLoosely() {
			written[i].array = columnArray{own: true, bind: bindLiteral}
		}
	}
	from, err := written.unnest(d, table, alias, names)
	if err != nil {
		return nil, err
	}
	rows := &pgUpdateRows{columns: written, alias: alias, from: from}
	return rows, nil
}

func (p *pgUpdateRows) With(int) string { return "" }

func (p *pgUpdateRows) From() string { return p.from }

func (p *pgUpdateRows) Value(i int) string {
	value := castTo(dialect.RowValue(p.alias, i+1), p.columns[i].array.cast)
	return value
}

func (p *pgUpdateRows) Params(int) int {
	params := len(p.columns)
	return params
}

func (p *pgUpdateRows) Args(rows [][]any) ([]any, error) {
	args, err := p.columns.arrays(rows)
	return args, err
}

// UpdateRows is a VALUES list, a parameter per value and text, each bound as
// InsertRows binds it. A WITH clause holds it: the placeholders number
// themselves (sqliteInsertRows), so they come before any other.
func (sqliteDialect) UpdateRows(_, alias string, columns []string, types []core.TypeInfo, texts int) (dialect.UpdateRows, error) {
	bound := make([]core.TypeInfo, 0, len(types)+texts)
	bound = append(bound, types...)
	named := make([]string, 0, len(types)+texts)
	for i := range columns {
		named = append(named, dialect.RowValue(alias, i+1))
	}
	for i := range texts {
		bound = append(bound, core.TypeInfo{Type: core.FieldTypeString})
		named = append(named, dialect.RowText(alias, i+1))
	}
	rows := &sqliteUpdateRows{
		values: &sqliteInsertRows{types: bound},
		alias:  alias,
		head:   "WITH " + alias + "(" + strings.Join(named, ", ") + ") AS (",
	}
	return rows, nil
}

// sqliteUpdateRows is an update's rows on SQLite.
type sqliteUpdateRows struct {
	values      *sqliteInsertRows
	alias, head string
}

func (v *sqliteUpdateRows) With(rows int) string {
	with := v.head + v.values.SQL(rows) + ")"
	return with
}

func (v *sqliteUpdateRows) From() string { return v.alias }

func (v *sqliteUpdateRows) Value(i int) string {
	value := dialect.RowValue(v.alias, i+1)
	return value
}

func (v *sqliteUpdateRows) Params(rows int) int {
	params := v.values.Params(rows)
	return params
}

func (v *sqliteUpdateRows) Args(rows [][]any) ([]any, error) {
	args, err := v.values.Args(rows)
	return args, err
}

// writtenColumns are the columns a write gives several rows values of on
// PostgreSQL and CockroachDB, which bind as one array each.
type writtenColumns []writtenColumn

func newWrittenColumns(d postgresFamily, table string, columns []string, types []core.TypeInfo) (writtenColumns, error) {
	written := make(writtenColumns, len(columns))
	for j, column := range columns {
		declared, err := d.declaredColumn(table, column)
		if err != nil {
			err = fmt.Errorf("column %s: %w", column, err)
			return nil, err
		}
		written[j] = newWrittenColumn(column, types[j], declared, d.assignedCast(declared))
	}
	return written, nil
}

// declared reports whether the catalog declares every column.
func (w writtenColumns) declared() bool {
	for _, column := range w {
		if column.declared.Base == "" {
			return false
		}
	}
	return true
}

// unnest is the columns' arrays, the statement's first parameters, read in step
// as the FROM item alias, a column of names each.
func (w writtenColumns) unnest(d postgresFamily, table, alias string, names []string) (string, error) {
	arrays := make([]string, len(w))
	for j, column := range w {
		param := d.Placeholder(j + 1)
		if !column.array.own {
			arrays[j] = param + "::" + column.array.element + "[]"
			continue
		}
		typed, err := pgColumnTyped(d, table, column.name, param, true)
		if err != nil {
			return "", err
		}
		arrays[j] = typed
	}
	item := "unnest(" + strings.Join(arrays, ", ") + ") AS " + alias + "(" + strings.Join(names, ", ") + ")"
	return item, nil
}

// arrays are rows as one array per column.
func (w writtenColumns) arrays(rows [][]any) ([]any, error) {
	err := sameWidth(rows, len(w))
	if err != nil {
		return nil, err
	}
	args := make([]any, len(w))
	stored := make([]any, len(rows))
	for j, column := range w {
		for i, row := range rows {
			stored[i] = row[j]
		}
		array, at, err := column.array.bind(column, stored)
		if err != nil {
			err = w.refused(at, j, err)
			return nil, err
		}
		args[j] = array
	}
	return args, nil
}

// refused is err, which the value of column j of row i gave.
func (w writtenColumns) refused(i, j int, err error) error {
	refused := fmt.Errorf("row %d: column %s: %w", i, w[j].name, err)
	return refused
}

// castTo is expr cast to a type, and itself for none.
func castTo(expr, to string) string {
	if to == "" {
		return expr
	}
	cast := expr + "::" + to
	return cast
}

// writtenColumn is a column a write gives values of: what the resource (kind)
// and the catalog (declared, its zero where it lacks the column) say it holds,
// which decide how a value in its storage form (corevalue.StorageValue) is
// bound.
type writtenColumn struct {
	name     string
	kind     core.TypeInfo
	declared core.CatalogColumn
	// assigned is the type a VALUES list's parameter is cast to, "" for none.
	assigned string
	array    columnArray
}

func newWrittenColumn(name string, t core.TypeInfo, declared core.CatalogColumn, assigned string) writtenColumn {
	column := writtenColumn{name: name, kind: t.StoredIn(declared), declared: declared, assigned: assigned}
	column.array = column.arrayOf()
	return column
}

// columnArray is how a column's values of several rows bind: as an array of
// element, each then cast to cast, "" for a value the column takes as it is.
// bind is the array of the values, nil for NULL, or the position of the one it
// refuses.
//
// own types the array as its column is typed, collation and length among it
// (pgColumnTyped), in place of element: an update compares a value with its
// column, which a text compares with otherwise, or not at all (comparesLoosely).
type columnArray struct {
	element, cast string
	own           bool
	bind          func(column writtenColumn, stored []any) (array any, at int, err error)
}

// arrayOf is an array of the column's own type where the values' storage form
// is a Go value pgx writes in that type's binary form, which the database
// reads without parsing a text. Any other column takes an array of its values'
// texts, each cast to its type: a value of another type than its column (an
// integer in a column of text), or one whose storage form is text. An array
// column's values are texts too, its literals, since unnest would flatten an
// array of arrays.
func (c writtenColumn) arrayOf() columnArray {
	base := c.declared.Base
	switch c.kind.Type {
	case core.FieldTypeInt:
		if base == "bigint" || base == "integer" || base == "smallint" {
			array := columnArray{element: "bigint", bind: bindNative[int64]}
			return array
		}
	case core.FieldTypeFloat:
		// A real column rounds the text, which rounding the double would
		// round twice.
		if base == "double precision" {
			array := columnArray{element: base, bind: bindNative[float64]}
			return array
		}
	case core.FieldTypeBool:
		if base == "boolean" {
			array := columnArray{element: base, bind: bindNative[bool]}
			return array
		}
	case core.FieldTypeTimestamp:
		if base == "timestamp with time zone" {
			array := columnArray{element: base, bind: bindInstants}
			return array
		}
	case core.FieldTypeUUID:
		if base == "uuid" {
			array := columnArray{element: base, bind: bindUUIDs}
			return array
		}
	}
	if c.holdsBytes() {
		array := columnArray{element: "bytea", bind: bindBytes}
		return array
	}
	array := columnArray{element: "text", cast: castable(base), bind: bindTexts}
	if array.cast == "text" {
		array.cast = ""
	}
	return array
}

// bindNative binds values whose storage form is a T. Where one is not, such as
// an integer a type of string holds, the array binds as its literal.
func bindNative[T any](c writtenColumn, stored []any) (array any, at int, err error) {
	values := make([]T, len(stored))
	null := make([]bool, len(stored))
	for i, held := range stored {
		if held == nil {
			null[i] = true
			continue
		}
		value, ok := held.(T)
		if !ok {
			array, at, err = bindLiteral(c, stored)
			return array, at, err
		}
		values[i] = value
	}
	array = nullable(values, null)
	return array, 0, nil
}

// bindInstants binds timestamps as the microsecond the database rounds their
// texts to. One halfway between two is the database's to round, so an array that
// holds one binds as its literal.
func bindInstants(c writtenColumn, stored []any) (array any, at int, err error) {
	texts, null, at, err := c.texts(stored)
	if err != nil {
		return nil, at, err
	}
	values := make([]time.Time, len(texts))
	for i, text := range texts {
		if null[i] {
			continue
		}
		instant, err := time.Parse(corevalue.TimestampLayout, text)
		if err != nil {
			return nil, i, err
		}
		pastMicrosecond := instant.Nanosecond() % 1000
		if pastMicrosecond == 500 {
			literal := pgArrayLiteral(texts, null)
			return literal, 0, nil
		}
		values[i] = instant.Round(time.Microsecond)
	}
	array = nullable(values, null)
	return array, 0, nil
}

// bindUUIDs binds UUIDs as dialect.UUIDs.
func bindUUIDs(c writtenColumn, stored []any) (array any, at int, err error) {
	texts, null, at, err := c.texts(stored)
	if err != nil {
		return nil, at, err
	}
	ids := make(dialect.UUIDs, len(texts))
	for i, text := range texts {
		if null[i] {
			continue
		}
		id, err := uuid.Parse(text)
		if err != nil {
			return nil, i, err
		}
		ids[i] = sql.Null[uuid.UUID]{V: id, Valid: true}
	}
	return ids, 0, nil
}

// bindBytes binds values of bytes, of which a nil slice is NULL. Where a type
// wrote a text in their place, the array binds as its literal.
func bindBytes(c writtenColumn, stored []any) (array any, at int, err error) {
	values := make([][]byte, len(stored))
	for i, held := range stored {
		if held == nil {
			continue
		}
		raw, ok := held.([]byte)
		if !ok {
			array, at, err = bindLiteral(c, stored)
			return array, at, err
		}
		values[i] = raw
	}
	return values, 0, nil
}

// bindTexts binds the values' texts.
func bindTexts(c writtenColumn, stored []any) (array any, at int, err error) {
	texts, null, at, err := c.texts(stored)
	if err != nil {
		return nil, at, err
	}
	array = nullable(texts, null)
	return array, 0, nil
}

// bindLiteral binds the values' texts as the literal of their array.
func bindLiteral(c writtenColumn, stored []any) (array any, at int, err error) {
	texts, null, at, err := c.texts(stored)
	if err != nil {
		return nil, at, err
	}
	literal := pgArrayLiteral(texts, null)
	return literal, 0, nil
}

// nullable is values as an array parameter, null marking those that are NULL:
// values itself where none is, which pgx writes without reflection, and
// pointers to them, nil for NULL, otherwise.
func nullable[T any](values []T, null []bool) any {
	if !slices.Contains(null, true) {
		return values
	}
	pointers := make([]*T, len(values))
	for i := range values {
		if !null[i] {
			pointers[i] = &values[i]
		}
	}
	return pointers
}

// texts are the values' texts (text), null marking those that are NULL, or the
// position of the value that has none.
func (c writtenColumn) texts(stored []any) (texts []string, null []bool, at int, err error) {
	texts = make([]string, len(stored))
	null = make([]bool, len(stored))
	for i, held := range stored {
		text, present, err := c.text(held)
		if err != nil {
			return nil, nil, i, err
		}
		texts[i], null[i] = text, !present
	}
	return texts, null, 0, nil
}

// param is stored as a VALUES list's parameter: bytes as they are for a column
// that holds them, and any other value as its text, which the column's input
// reads in every query mode, as an update binds it (pgAssignedValue).
func (c writtenColumn) param(stored any) (any, error) {
	raw, isBytes := stored.([]byte)
	if isBytes && c.holdsBytes() {
		return raw, nil
	}
	text, present, err := c.text(stored)
	if err != nil || !present {
		return nil, err
	}
	return text, nil
}

// holdsBytes reports whether the column holds the bytes a byte field, or a type
// that writes itself, stores: one the catalog declares bytea does, and where it
// declares none the driver learns the column's type from the database.
func (c writtenColumn) holdsBytes() bool {
	if core.IsKeyType(c.kind.Type) {
		return false
	}
	holds := c.declared.Base == "bytea" || c.declared.Base == ""
	return holds
}

// text is stored as the text the column's input reads, present false for NULL.
// What a type writes in a document's place is its text whatever it spells,
// bytes included.
func (c writtenColumn) text(stored any) (text string, present bool, err error) {
	if stored == nil {
		return "", false, nil
	}
	switch {
	case storedAsJSON(c.kind):
		text, present, err = c.documentText(stored)
	case core.IsKeyType(c.kind.Type):
		text, present, err = c.scalarText(stored)
	case c.kind.Type == core.FieldTypeArray:
		text, err = c.listText(stored)
		present = true
	default:
		text, err = c.writtenText(stored)
		present = true
	}
	if err != nil || !present {
		return "", false, err
	}
	if c.holdsText() && !utf8.ValidString(text) {
		err = errors.New("the stored text is not valid UTF-8, which no column of text holds")
		return "", false, err
	}
	return text, true, nil
}

// holdsJSON reports whether the catalog declares the column json or jsonb, and
// holdsText one of text.
func (c writtenColumn) holdsJSON() bool {
	holds := core.SQLType(c.declared.Base).IsJSON()
	return holds
}

// comparesLoosely reports a column of text that may hold two texts equal, or
// compares only with text of its own collation: one of a collation the database
// does not default to, or a char(n).
func (c writtenColumn) comparesLoosely() bool {
	loosely := c.array.element == "text" && c.array.cast == "" && !c.declared.Bytewise && c.holdsText()
	return loosely
}

func (c writtenColumn) holdsText() bool {
	holds := textTypeName(c.declared.Base)
	return holds
}

// scalarText is a scalar's text (pgValueText), in a column of JSON as the JSON
// string of it. An integer no column stores is an error.
func (c writtenColumn) scalarText(stored any) (text string, present bool, err error) {
	if c.kind.Type == core.FieldTypeInt {
		err = corevalue.StoredInteger(stored)
		if err != nil {
			return "", false, err
		}
	}
	text, present, err = pgValueText(c.kind, stored)
	if err != nil || !present || !c.holdsJSON() {
		return text, present, err
	}
	document, err := json.Marshal(text)
	if err != nil {
		return "", false, err
	}
	text = string(document)
	return text, true, nil
}

// documentText is a document's text. The JSON null is SQL NULL, as every other
// write stores it, but in a column declared JSON, and in one of text where the
// type wrote the text itself.
func (c writtenColumn) documentText(stored any) (text string, present bool, err error) {
	text, err = c.writtenText(stored)
	if err != nil {
		return "", false, err
	}
	keepsNull := c.kind.SQLType.IsJSON() || c.kind.Valuer && c.holdsText()
	if text == "null" && !keepsNull {
		return "", false, nil
	}
	return text, true, nil
}

// writtenText is stored, text or bytes, as its text. Bytes of a byte field are
// their base64 text in a column of JSON, as encoding/json writes them and a read
// of the column decodes them. A scalar a type writes in a document's place is
// its JSON text, a string's unquoted outside a column of JSON.
func (c writtenColumn) writtenText(stored any) (string, error) {
	text, isText := stored.(string)
	if isText {
		return text, nil
	}
	raw, isBytes := stored.([]byte)
	if isBytes && (c.kind.Type != core.FieldTypeBytes || !c.holdsJSON()) {
		written := string(raw)
		return written, nil
	}
	written, err := coretext.Marshal(stored)
	if err != nil {
		return "", err
	}
	if written[0] != '"' || c.holdsJSON() {
		document := string(written)
		return document, nil
	}
	err = json.Unmarshal(written, &text)
	return text, err
}

// listText is a list's stored text, JSON, as the column holds it: that text in
// a column of JSON or of text, and in any other the array literal (pgArray) of
// its elements' texts.
func (c writtenColumn) listText(stored any) (string, error) {
	if c.holdsJSON() || c.holdsText() {
		text, err := c.writtenText(stored)
		return text, err
	}
	texts, err := storedElements(stored)
	if err != nil {
		return "", err
	}
	literal := pgArray(texts)
	return literal, nil
}

// storedAsJSON reports whether the storage form of a value of type t
// (corevalue.StorageValue) is JSON text, or the text a Valuer writes in its
// place: a document's, and a list's that writes itself.
func storedAsJSON(t core.TypeInfo) bool {
	stored := core.IsDocument(t.Type) || t.Type == core.FieldTypeGeo || t.SQLType.IsJSON() || t.WritesItself()
	return stored
}

// storedElements are a native array's elements' texts, read from its storage
// form, its JSON text: a string as itself, a number or a boolean as its
// literal, an object or an array as its JSON text. A NULL element is an error,
// as an array parameter refuses one.
func storedElements(stored any) ([]string, error) {
	text, ok := stored.(string)
	if !ok {
		err := fmt.Errorf("an array column's stored value is %s, not its JSON text", gowalker.TypeText(reflect.TypeOf(stored)))
		return nil, err
	}
	var elements []json.RawMessage
	err := json.Unmarshal([]byte(text), &elements)
	if err != nil {
		err = fmt.Errorf("an array column's stored value is no JSON array: %w", err)
		return nil, err
	}
	texts := make([]string, len(elements))
	for i, element := range elements {
		switch element[0] {
		case 'n':
			err = fmt.Errorf("array element %d is NULL, which an array parameter cannot hold", i)
			return nil, err
		case '"':
			err = json.Unmarshal(element, &texts[i])
			if err != nil {
				return nil, err
			}
		default:
			texts[i] = string(element)
		}
	}
	return texts, nil
}

// textTypeName reports whether base, a type as format_type names it without
// its length (core.CatalogColumn.Base), is one of text.
func textTypeName(base string) bool {
	switch base {
	case "text", "character varying", "character", "bpchar", "citext", "name", `"char"`:
		return true
	}
	return false
}

// valuesList is the VALUES list of rows rows of columns parameters, each as
// param writes it, given its column's position and its own number, then exprs.
func valuesList(rows, columns int, exprs []string, param func(column, number int) string) string {
	var b strings.Builder
	b.WriteString("VALUES ")
	number := 0
	for i := range rows {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteByte('(')
		for j := range columns {
			if j > 0 {
				b.WriteString(", ")
			}
			number++
			b.WriteString(param(j, number))
		}
		for _, expr := range exprs {
			b.WriteString(", " + expr)
		}
		b.WriteByte(')')
	}
	list := b.String()
	return list
}

// sameWidth refuses a row that holds another number of values than columns.
func sameWidth(rows [][]any, columns int) error {
	for i, row := range rows {
		if len(row) != columns {
			err := fmt.Errorf("row %d holds %d values for %d columns", i, len(row), columns)
			return err
		}
	}
	return nil
}
