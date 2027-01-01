package filtersql

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/canonical"
	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/internal/dialect"
)

// InsertRows binds one JSON array. Each row carries the values read
// through the table type and, for columns the resource or the catalog
// declares JSON, the documents to store verbatim. The SQL is independent
// of the batch size.
func (d postgresDialect) InsertRows(table string, columns []string, types []core.TypeInfo, exprs []string) (dialect.InsertRows, error) {
	insertRows, err := newPGInsertRows(d, table, columns, types, exprs)
	return insertRows, err
}

// InsertParams is one: the rows bind as one document.
func (postgresDialect) InsertParams(int, int) int { return 1 }

// ReturnsInsertOrder reports true: an INSERT … SELECT over
// the input array returns its rows in the document's order.
func (postgresDialect) ReturnsInsertOrder() bool { return true }

// StoresOverflow reports false: PostgreSQL refuses the number (22003).
func (postgresDialect) StoresOverflow() bool { return false }

// InsertRows is postgresDialect.InsertRows: CockroachDB reads the same
// SQL.
func (d cockroachDialect) InsertRows(table string, columns []string, types []core.TypeInfo, exprs []string) (dialect.InsertRows, error) {
	insertRows, err := newPGInsertRows(d, table, columns, types, exprs)
	return insertRows, err
}

// InsertParams is one, as on PostgreSQL.
func (cockroachDialect) InsertParams(int, int) int { return 1 }

// cutsPopulated reports true: json_populate_record cuts a string, or an
// array's element, to the length its column declares, where every other write
// of one too long is refused.
func (cockroachDialect) cutsPopulated() bool { return true }

// cutsPopulated reports false: json_populate_record refuses a value longer
// than its column.
func (postgresDialect) cutsPopulated() bool { return false }

// populatedColumns names the column of a table of one, as the catalog
// declares it (WithCatalog): CockroachDB names a populated row's only column
// by the row's alias.
func (d cockroachDialect) populatedColumns(table string) string {
	columns, _ := d.catalogTable(table)
	if len(columns) != 1 {
		return ""
	}
	var only string
	for column := range columns {
		only = column
	}
	named := "(" + d.QuoteIdent(only) + ")"
	return named
}

// populatedColumns names none: PostgreSQL names a populated row's columns as
// its table does.
func (postgresDialect) populatedColumns(string) string { return "" }

// ReturnsInsertOrder reports false: CockroachDB spreads an insert across
// ranges and promises no order of the rows RETURNING reports.
func (cockroachDialect) ReturnsInsertOrder() bool { return false }

// StoresOverflow reports true: CockroachDB rounds a number to a FLOAT4 without
// a check, 1e300 to +Inf and 1e-300 to 0.
func (cockroachDialect) StoresOverflow() bool { return true }

// pgInsertRows is the SELECT reading one document of any number of rows.
type pgInsertRows struct {
	source  string
	columns int
	// records are the columns read through the table type, and documents
	// those read from an object of their own.
	records, documents []insertMember
}

// json_populate_recordset turns a JSON null into SQL NULL. CockroachDB
// also interprets a JSON string as the text of another document, so "s"
// is no JSON and "{\"a\":1}" an object. Keep every column the resource or
// the catalog declares JSON in a separate object and read them with ->,
// where only an absent member is SQL NULL. A column only the catalog
// declares JSON leaves a JSON null out, so it stays SQL NULL, as every
// other write stores it. The text a type writes itself for an array
// column ({1,2}, or {}, which is JSON too) is read from there with ->>,
// since an array is populated from a JSON array's elements. So is a value
// for a column that declares a length, where the database populates a row by
// cutting it to that length (cutsPopulated): cast to the type without its
// length, it is assigned to the column whole, which refuses one too long.
func newPGInsertRows(d postgresFamily, table string, columns []string, types []core.TypeInfo, exprs []string) (*pgInsertRows, error) {
	var records, documents []insertMember
	selected := make([]string, len(columns), len(columns)+len(exprs))
	for j, column := range columns {
		declared, err := d.insertedColumn(table, column)
		if err != nil {
			err = fmt.Errorf("column %s: %w", column, err)
			return nil, err
		}
		name, err := json.Marshal(column)
		if err != nil {
			return nil, err
		}
		member := insertMember{index: j, column: column, name: name, kind: types[j].StoredIn(declared), text: textTypeName(declared.Base), binary: declared.Base == "bytea"}
		declaredJSON := member.kind.SQLType.IsJSON()
		member.holdsJSON = core.SQLType(declared.Base).IsJSON()
		if (declaredJSON || member.holdsJSON) && !member.text {
			member.nullIsNULL = !declaredJSON
			documents = append(documents, member)
			selected[j] = "src.doc -> 1 -> " + d.QuoteLiteral(column)
			continue
		}
		array := core.SQLType(declared.Base).IsArray()
		cut := declared.Length > 0 && d.cutsPopulated()
		member.literal = array && cut && !member.kind.WritesItself()
		if cut || array && member.kind.WritesItself() {
			member.text = true
			documents = append(documents, member)
			selected[j] = "(src.doc -> 1 ->> " + d.QuoteLiteral(column) + ")::" + castable(declared.Base)
			continue
		}
		records = append(records, member)
		selected[j] = "rec." + d.QuoteIdent(column)
	}
	selected = append(selected, exprs...)
	param := d.Placeholder(1) + "::json"
	rowType := "NULL::" + quoteTable(d, table)
	populated := "rec" + d.populatedColumns(table)
	from := "json_populate_recordset(" + rowType + ", " + param + ") AS " + populated
	if len(documents) != 0 {
		from = "json_array_elements(" + param + ") AS src(doc) CROSS JOIN LATERAL json_populate_record(" + rowType + ", src.doc -> 0) AS " + populated
	}
	source := "SELECT " + strings.Join(selected, ", ") + " FROM " + from
	insertRows := &pgInsertRows{source: source, columns: len(columns), records: records, documents: documents}
	return insertRows, nil
}

func (p *pgInsertRows) SQL(int) string { return p.source }

func (p *pgInsertRows) Args(rows [][]any) ([]any, error) {
	var doc strings.Builder
	doc.WriteByte('[')
	for i, row := range rows {
		if len(row) != p.columns {
			err := fmt.Errorf("insert row %d holds %d values for %d columns", i, len(row), p.columns)
			return nil, err
		}
		if i > 0 {
			doc.WriteByte(',')
		}
		if len(p.documents) != 0 {
			doc.WriteByte('[')
		}
		err := writeInsertObject(&doc, row, p.records, false)
		if err != nil {
			err = fmt.Errorf("insert row %d: %w", i, err)
			return nil, err
		}
		if len(p.documents) != 0 {
			doc.WriteByte(',')
			err = writeInsertObject(&doc, row, p.documents, true)
			if err != nil {
				err = fmt.Errorf("insert row %d: %w", i, err)
				return nil, err
			}
			doc.WriteByte(']')
		}
	}
	doc.WriteByte(']')
	args := []any{doc.String()}
	return args, nil
}

type insertMember struct {
	index  int
	column string
	name   []byte
	kind   core.TypeInfo
	// text marks a member that keeps a document's text (pgTextValue), as a
	// column the catalog declares one of text does, and binary one of a
	// column it declares bytea.
	text, binary bool
	// literal marks a list's member written as the text of an array literal
	// (pgArray), which a cast to the column's type reads.
	literal bool
	// holdsJSON marks a member of a column the catalog declares json or
	// jsonb.
	holdsJSON bool
	// nullIsNULL marks a member read with -> whose JSON null is SQL NULL:
	// one of a column only the catalog declares JSON.
	nullIsNULL bool
}

// value is stored, the member's column's value in its storage form, as the
// member holds it: what a type writes itself as bytes is bytes to a bytea
// column, whatever they spell, and text to any other. A byte column's in a
// column the catalog declares JSON are a JSON string of their base64 text,
// as encoding/json writes them and a read of the column decodes them, and in
// one of text are that text.
func (m insertMember) value(stored any) (json.RawMessage, error) {
	if m.literal && stored != nil {
		value, err := pgLiteralMember(stored)
		return value, err
	}
	raw, isBytes := stored.([]byte)
	if m.binary && isBytes {
		value, err := pgBytesMember(raw)
		return value, err
	}
	if isBytes && m.kind.Type == core.FieldTypeBytes && m.holdsJSON {
		value, err := json.Marshal(raw)
		return value, err
	}
	if isBytes && m.kind.Type == core.FieldTypeBytes && m.text {
		value, err := pgTextMember(string(raw))
		return value, err
	}
	if m.text {
		value, err := pgTextValue(stored, m.kind)
		return value, err
	}
	value, err := pgRecordValue(stored, m.kind)
	return value, err
}

// writeInsertObject writes members' values of row as one JSON object.
// extracted marks the object read with ->, where a member is SQL NULL only
// when absent, so a NULL is left out.
func writeInsertObject(doc *strings.Builder, row []any, members []insertMember, extracted bool) error {
	doc.WriteByte('{')
	comma := false
	for _, member := range members {
		stored := row[member.index]
		if extracted && stored == nil {
			continue
		}
		value, err := member.value(stored)
		if err != nil {
			err = fmt.Errorf("column %s: %w", member.column, err)
			return err
		}
		if extracted && member.nullIsNULL && string(value) == "null" {
			continue
		}
		if comma {
			doc.WriteByte(',')
		}
		doc.Write(member.name)
		doc.WriteByte(':')
		doc.Write(value)
		comma = true
	}
	doc.WriteByte('}')
	return nil
}

// pgRecordValue is stored, a value of a column of type t in its storage
// form (corevalue.StorageValue), as the member of a row's object
// json_populate_recordset reads: NULL as null; a document, a geo shape or
// a column declared JSON as its JSON text (pgJSONMember); a native array
// as a JSON array of its elements' texts, which the element type's input
// reads; bytes as bytea's hex text (\x…), which bytea's input reads; and
// a scalar as its text (pgValueText) in a JSON string, which the column's
// input reads, as a bound parameter's text is read.
func pgRecordValue(stored any, t core.TypeInfo) (json.RawMessage, error) {
	if stored == nil {
		null := json.RawMessage("null")
		return null, nil
	}
	if t.Type == core.FieldTypeInt {
		err := corevalue.StoredInteger(stored)
		if err != nil {
			return nil, err
		}
	}
	raw, isBytes := stored.([]byte)
	switch {
	case storedAsJSON(t):
		member, err := pgJSONMember(stored)
		return member, err
	case isBytes && !core.IsKeyType(t.Type):
		member, err := pgBytesMember(raw)
		return member, err
	case t.Type == core.FieldTypeArray:
		member, err := pgArrayMember(stored)
		return member, err
	case core.IsKeyType(t.Type):
		text, present, err := pgValueText(t, stored)
		if err != nil || !present {
			null := json.RawMessage("null")
			return null, err
		}
		member, err := json.Marshal(text)
		return member, err
	}
	member, err := coretext.Marshal(stored)
	return member, err
}

// pgBytesMember is raw as bytea's hex text (\x…).
func pgBytesMember(raw []byte) (json.RawMessage, error) {
	text := `\x` + hex.EncodeToString(raw)
	member, err := json.Marshal(text)
	return member, err
}

// storedAsJSON reports whether the storage form of a value of type t
// (corevalue.StorageValue) is JSON text, or the text a Valuer writes in its
// place: a document's, and a list's that writes itself.
func storedAsJSON(t core.TypeInfo) bool {
	stored := core.IsDocument(t.Type) || t.Type == core.FieldTypeGeo || t.SQLType.IsJSON() || t.WritesItself()
	return stored
}

// pgJSONMember is stored, a document's storage form, as the member that
// writes it: its JSON text itself, whether a string or bytes, as a
// Valuer of a column declared JSON may write it; text that is no JSON, as
// a Valuer of a column not declared JSON may write, as a JSON string of
// it. Bytes that are no JSON text have no text the document can carry.
func pgJSONMember(stored any) (json.RawMessage, error) {
	var text []byte
	switch v := stored.(type) {
	case string:
		text = []byte(v)
	case []byte:
		text = v
	default:
		member, err := coretext.Marshal(stored)
		return member, err
	}
	if json.Valid(text) {
		member := json.RawMessage(text)
		return member, nil
	}
	_, isBytes := stored.([]byte)
	if isBytes {
		err := errors.New("a document's stored bytes are no JSON text, which a create's document cannot carry")
		return nil, err
	}
	member, err := json.Marshal(string(text))
	return member, err
}

// pgArrayMember is stored, a native array's storage form, its JSON text,
// as a JSON array of its elements' texts: a string as itself, a number or
// a boolean as its literal, an object or an array as its JSON text. A NULL
// element is an error, as an array parameter refuses one.
func pgArrayMember(stored any) (json.RawMessage, error) {
	texts, err := storedElements(stored)
	if err != nil {
		return nil, err
	}
	member, err := json.Marshal(texts)
	return member, err
}

// pgLiteralMember is stored, a native array's storage form, as a JSON string
// of its array literal.
func pgLiteralMember(stored any) (json.RawMessage, error) {
	texts, err := storedElements(stored)
	if err != nil {
		return nil, err
	}
	literal := pgArray(texts)
	member, err := json.Marshal(literal)
	return member, err
}

// storedElements are the elements' texts pgArrayMember writes.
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

// pgTextValue is stored, a value of type t in its storage form, as the member
// that writes it to a column of text. A document is a JSON string of exactly
// its text, which the column then holds as it does an update's parameter; one
// that is the JSON null is SQL NULL, unless its column is declared JSON or its
// type writes the text itself. Any other value is pgRecordValue's member as
// text (textMember).
func pgTextValue(stored any, t core.TypeInfo) (json.RawMessage, error) {
	if !storedAsJSON(t) {
		value, err := pgRecordValue(stored, t)
		if err != nil {
			return nil, err
		}
		member, err := textMember(value)
		return member, err
	}
	var text string
	switch v := stored.(type) {
	case nil:
		null := json.RawMessage("null")
		return null, nil
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		value, err := coretext.Marshal(stored)
		if err != nil {
			return nil, err
		}
		member, err := textMember(value)
		return member, err
	}
	if text == "null" && !t.Valuer && !t.SQLType.IsJSON() {
		null := json.RawMessage("null")
		return null, nil
	}
	member, err := pgTextMember(text)
	return member, err
}

// pgTextMember is text as the member that writes exactly it to a column of
// text.
func pgTextMember(text string) (json.RawMessage, error) {
	if !utf8.ValidString(text) {
		err := errors.New("the stored text is not valid UTF-8, which no column of text holds")
		return nil, err
	}
	member, err := json.Marshal(text)
	return member, err
}

// textMember is member, a row's member, as a column that keeps text reads
// it: a string or null as it is, anything else its JSON text as a string.
func textMember(member json.RawMessage) (json.RawMessage, error) {
	if member[0] == '"' || string(member) == "null" {
		return member, nil
	}
	text, err := json.Marshal(string(member))
	return text, err
}

// insertedColumn is what the catalog the dialect holds declares of column of
// table, nothing without one: the insert's document is then read as json,
// whose members keep their text but for a string, which is unquoted, and
// null, which is SQL NULL.
func (d postgresDialect) insertedColumn(table, column string) (core.CatalogColumn, error) {
	if d.catalog == nil {
		return core.CatalogColumn{}, nil
	}
	declared, _ := d.catalog.Column(table, column)
	return declared, nil
}

// insertedColumn is what the catalog declares of column of table, which an
// insert must know: CockroachDB reads the insert's document as JSONB, which
// re-renders a document's text.
func (d cockroachDialect) insertedColumn(table, column string) (core.CatalogColumn, error) {
	declared, err := d.columnType(table, column)
	return declared, err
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

// InsertRows is a VALUES list, a parameter per value, then exprs. Each value
// is in its storage form already, so it is bound as MarshalValue binds that
// form: as it is, but a document or an array in the one text of its value
// (canonical.Stored).
func (d sqliteDialect) InsertRows(_ string, _ []string, types []core.TypeInfo, exprs []string) (dialect.InsertRows, error) {
	insertRows := &sqliteInsertRows{dialect: d, types: types, exprs: exprs}
	return insertRows, nil
}

// sqliteInsertRows is the VALUES list of rows of a value per type.
type sqliteInsertRows struct {
	dialect sqliteDialect
	types   []core.TypeInfo
	exprs   []string
}

func (v *sqliteInsertRows) SQL(rows int) string {
	var b strings.Builder
	b.WriteString("VALUES ")
	param := 0
	for i := range rows {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteByte('(')
		for j := range v.types {
			if j > 0 {
				b.WriteString(", ")
			}
			param++
			b.WriteString(v.dialect.Placeholder(param))
		}
		for _, expr := range v.exprs {
			b.WriteString(", " + expr)
		}
		b.WriteByte(')')
	}
	values := b.String()
	return values
}

func (v *sqliteInsertRows) Args(rows [][]any) ([]any, error) {
	args := make([]any, 0, len(rows)*len(v.types))
	for i, row := range rows {
		if len(row) != len(v.types) {
			err := fmt.Errorf("insert row %d holds %d values for %d columns", i, len(row), len(v.types))
			return nil, err
		}
		for j, stored := range row {
			value := canonical.Stored(v.types[j], stored)
			args = append(args, value)
		}
	}
	return args, nil
}

// InsertParams is a parameter per value.
func (sqliteDialect) InsertParams(columns, rows int) int {
	params := columns * rows
	return params
}

// ReturnsInsertOrder reports false: SQLite documents no order of the rows
// RETURNING reports.
func (sqliteDialect) ReturnsInsertOrder() bool { return false }

// StoresOverflow reports false: SQLite's REAL is a double, which holds every
// number a float member does.
func (sqliteDialect) StoresOverflow() bool { return false }
