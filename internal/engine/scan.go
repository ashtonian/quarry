package engine

import (
	"fmt"
	"reflect"
	"slices"
	"time"

	"database/sql"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/exactjson"
	"github.com/ashtonian/quarry/internal/jsonkeys"
)

// RowRules are a scan's rules, one per column. They do not depend on T, so
// the resource builds them (Core.RowRules) and keeps its own.
type RowRules struct {
	Table   string
	columns []rowColumn
	// documents counts the columns decoded as stored documents, texts the
	// timestamps parsed from their text, and arrays the native arrays read
	// as their elements: a scan holds each its own holder (RowScan).
	documents, texts, arrays int
	// timestamps counts the columns holding timestamps, which a scan puts in
	// UTC once it has filled them.
	timestamps int
}

// rowColumn is one column's destination rule.
type rowColumn struct {
	name   string
	field  *core.Field
	decode rowDecode
	// holder is the column's index among a scan's holders of its rule's
	// kind: documents for decodeJSON, timestamp texts for decodeTimestamp,
	// arrays for decodeElements.
	holder int
	// decoder decodes a decodeJSON column's documents, compiled for the
	// field's type.
	decoder exactjson.Decoder
	// keys validates the member spelling of a decodeJSON column's
	// documents, compiled for the field's type.
	keys jsonkeys.Validator
	// utc puts the timestamps the column's field holds in UTC, compiled for
	// the field's type, nil where it holds none; timestamp is the column's
	// index among those that hold some.
	utc       utcRule
	timestamp int
}

type rowDecode uint8

const (
	// decodeDriver hands the driver the field itself.
	decodeDriver rowDecode = iota
	// decodeJSON decodes a stored document into the field.
	decodeJSON
	// decodeBytes hands the driver a field of a named slice of bytes as a
	// []byte, the only slice database/sql scans NULL into.
	decodeBytes
	// decodeTimestamp parses the text a provider stores timestamps as into
	// the field.
	decodeTimestamp
	// decodeElements hands the driver a plain list for a native array's
	// elements, which the field then takes: the list type's own sql.Scanner
	// reads what the type writes itself, which the array does not hold
	// (core.TypeInfo.WritesItself).
	decodeElements
)

// ScanOption adjusts a RowScanner to what the driver learns of a result.
type ScanOption func(*scanConfig)

type scanConfig struct {
	json []string
}

// ScanJSON decodes the named columns as stored JSON documents.
func ScanJSON(columns ...string) ScanOption {
	scanJSON := func(c *scanConfig) { c.json = append(c.json, columns...) }
	return scanJSON
}

var scannerType = reflect.TypeFor[sql.Scanner]()

// RowRules are the rules of a scan of rows over Columns (RowScanner), its
// errors without the table, which the failure of the statement whose rows
// it scans names (quarryerr.StatementError).
func (r *Core) RowRules(opts ...ScanOption) (RowRules, error) {
	rules, err := r.RowRulesOver(r.read, opts...)
	return rules, err
}

// RowRulesOver are the rules of a scan of rows over columns, a subsequence
// of the columns the resource reads (backend.ListRequest.Columns).
func (r *Core) RowRulesOver(columns []string, opts ...ScanOption) (RowRules, error) {
	d := r.provider.dialect
	var cfg scanConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	for _, name := range cfg.json {
		if !slices.Contains(r.read, name) {
			err := fmt.Errorf("ScanJSON names %q, which the resource does not read", name)
			return RowRules{}, err
		}
		err := r.undecodable[name]
		if err != nil {
			err = fmt.Errorf("ScanJSON names %q: %w", name, err)
			return RowRules{}, err
		}
	}
	rules := RowRules{Table: r.Table, columns: make([]rowColumn, len(columns))}
	for i, name := range columns {
		f := r.columnFields[name]
		json := r.sqlTypes[name].IsJSON() || slices.Contains(cfg.json, name)
		decode, err := rowDecodeOf(f.Type(), json, r.nativeArray(name), d)
		if err != nil {
			err = fmt.Errorf("column %s: %w", name, err)
			return RowRules{}, err
		}
		c := rowColumn{name: name, field: f, decode: decode}
		switch c.decode {
		case decodeJSON:
			c.holder = rules.documents
			rules.documents++
			c.decoder = exactjson.For(f.Type())
			c.keys, err = jsonkeys.ValidatorFor(f.Type())
			if err != nil {
				err = fmt.Errorf("column %s: %w", name, err)
				return RowRules{}, err
			}
		case decodeTimestamp:
			c.holder = rules.texts
			rules.texts++
		case decodeElements:
			c.holder = rules.arrays
			rules.arrays++
		}
		c.utc = utcRuleOf(f.Type())
		if c.utc != nil {
			c.timestamp = rules.timestamps
			rules.timestamps++
		}
		rules.columns[i] = c
	}
	return rules, nil
}

// nativeArray reports whether column name is a native array, as the resource
// declares it or the catalog read so far does.
func (r *Core) nativeArray(name string) bool {
	declared := r.sqlTypes[name]
	if declared != "" {
		native := declared.IsArray()
		return native
	}
	base := core.SQLType(r.catalogColumns()[name].Base)
	native := base.IsArray()
	return native
}

// scansList reports whether t is a list of scalars (core.FieldTypeArray)
// that scans itself.
func scansList(t reflect.Type) bool {
	list := scans(t) && core.TypeOf(t).Type == core.FieldTypeArray
	return list
}

// rowDecodeOf is the rule for a field of type t: json when the column holds
// JSON by declaration or by the result's own type; the elements of a native
// array for a list type that scans itself, which d, the provider's dialect,
// holds as JSON text where it stores one as text; otherwise the driver's,
// unless d stores t's values as text (filtersql.Dialect.StoresAsText) and the
// driver cannot scan into t. A scan decodes such text for a timestamp, a
// document and an array alone, and refuses a storage that holds another type
// so, rather than hand its text to a driver that cannot read it into t.
func rowDecodeOf(t reflect.Type, json, array bool, d filtersql.Dialect) (rowDecode, error) {
	switch {
	case json:
		return decodeJSON, nil
	case array && scansList(t) && d.StoresAsText(core.FieldTypeArray):
		return decodeJSON, nil
	case array && scansList(t):
		return decodeElements, nil
	case scans(t):
		return decodeDriver, nil
	}
	info := core.TypeOf(t)
	text := d.StoresAsText(info.Type)
	switch {
	case info.Type == core.FieldTypeTimestamp && text:
		return decodeTimestamp, nil
	case info.Type == core.FieldTypeBytes && !text && reflect.PointerTo(t).ConvertibleTo(reflect.TypeFor[*[]byte]()):
		return decodeBytes, nil
	case !text:
		return decodeDriver, nil
	case core.IsDocument(info.Type) || info.Type == core.FieldTypeArray:
		return decodeJSON, nil
	}
	err := fmt.Errorf("provider %s stores %s values as text, which a row scan decodes only for timestamps, documents and arrays", d.Name(), info.Type)
	return 0, err
}

// checkScannable refuses a read column no row scan can fill, so that no
// scanner is built to fail on every row. Its field is promoted through an
// unexported embedded pointer, which a fresh row holds nil and reflection
// cannot allocate (core.Field.CheckWritable); or the column is decoded as a
// stored document, declared JSON or of a type that is no sql.Scanner, and
// encoding/json cannot decode a member of its type
// (jsonkeys.CheckDecodable). An sql.Scanner's column is decoded as a
// document only under ScanJSON, which RowScanner refuses on it.
func (r *Declaration) checkScannable() error {
	for _, name := range r.read {
		f := r.columnFields[name]
		err := f.CheckWritable()
		if err != nil {
			err = fmt.Errorf("column %s: %w", name, err)
			return err
		}
		err = jsonkeys.CheckDecodable(f.Type())
		if err == nil {
			continue
		}
		storage, declared := r.sqlTypes[name]
		matched := declared && storage.IsJSON() || !scans(f.Type())
		if matched {
			err = fmt.Errorf("column %s: %w", name, err)
			return err
		}
		if r.undecodable == nil {
			r.undecodable = make(map[string]error)
		}
		r.undecodable[name] = err
	}
	return nil
}

// heldAsText reports whether read column name, where its database type is
// one of text, holds a document only a scan decodes: the column declares no
// JSON type, which is decoded whatever holds it, and no driver reads text
// into its field's type, a map, a slice or a struct (readsText).
func (r *Declaration) heldAsText(name string) bool {
	if r.sqlTypes[name].IsJSON() {
		return false
	}
	t := r.columnFields[name].Type()
	held := core.IsDocument(core.TypeOf(t).Type) && !readsText(t)
	return held
}

// readsText reports whether a driver scans a column's text into t, a
// document's type, pointers stripped: an sql.Scanner, an interface, raw JSON
// or another slice of bytes, and a type with a method pgx hands a text to.
func readsText(t reflect.Type) bool {
	if scans(t) {
		return true
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	kind := t.Kind()
	if kind == reflect.Interface {
		return true
	}
	if kind == reflect.Slice {
		elem := t.Elem().Kind()
		bytes := elem == reflect.Uint8
		return bytes
	}
	pointer := reflect.PointerTo(t)
	_, takesText := pointer.MethodByName("ScanText")
	_, takesBytes := pointer.MethodByName("ScanBytes")
	reads := takesText || takesBytes
	return reads
}

// RowScan scans the rows of one result by rules. Its destinations, what the
// driver's scan of a row fills, are built once and pointed at each row's
// fields in turn, so a row allocates only what its own values hold. It is
// for one goroutine at a time.
type RowScan struct {
	rules *RowRules
	// dest are the destinations a row's scan hands the driver: the
	// field's address for a column the driver scans, the column's holder
	// otherwise.
	dest      []any
	documents []heldDocument
	texts     []timestampColumn
	arrays    []heldElements
	// timestamps are the row's fields that hold timestamps.
	timestamps []reflect.Value
}

func NewRowScan(rules *RowRules) *RowScan {
	s := &RowScan{
		rules:      rules,
		dest:       make([]any, len(rules.columns)),
		documents:  make([]heldDocument, rules.documents),
		texts:      make([]timestampColumn, rules.texts),
		arrays:     make([]heldElements, rules.arrays),
		timestamps: make([]reflect.Value, rules.timestamps),
	}
	for i := range rules.columns {
		c := &rules.columns[i]
		switch c.decode {
		case decodeJSON:
			s.documents[c.holder].column = c
			s.dest[i] = &s.documents[c.holder]
		case decodeTimestamp:
			s.dest[i] = &s.texts[c.holder]
		case decodeElements:
			elements := newHeldElements(c.field.Type())
			s.arrays[c.holder] = elements
			s.dest[i] = elements.read.Interface()
		}
	}
	return s
}

// Row scans one row into v, a settable T holding T's zero value,
// allocating a pointer T's value first. Its errors name the column but not
// the table, which the failure of the statement whose rows it scans names
// (quarryerr.StatementError).
func (s *RowScan) Row(v reflect.Value, scan func(dest ...any) error) error {
	for v.Kind() == reflect.Pointer {
		v.Set(reflect.New(v.Type().Elem()))
		v = v.Elem()
	}
	for i, c := range s.rules.columns {
		fv, err := c.field.Settable(v)
		if err != nil {
			err = fmt.Errorf("column %s: %w", c.name, err)
			return err
		}
		switch c.decode {
		case decodeJSON:
			s.documents[c.holder].point(fv)
		case decodeTimestamp:
			s.texts[c.holder].target = fv
		case decodeElements:
			s.arrays[c.holder].target = fv
		case decodeBytes:
			s.dest[i] = fv.Addr().Convert(reflect.TypeFor[*[]byte]()).Interface()
		default:
			s.dest[i] = fv.Addr().Interface()
		}
		if c.utc != nil {
			s.timestamps[c.timestamp] = fv
		}
	}
	err := scan(s.dest...)
	if err != nil {
		return err
	}
	for _, elements := range s.arrays {
		elements.set()
	}
	for k := range s.documents {
		doc := &s.documents[k]
		err := doc.decode()
		if err != nil {
			err = fmt.Errorf("column %s: %w", doc.column.name, err)
			return err
		}
	}
	for _, c := range s.rules.columns {
		if c.utc != nil {
			c.utc(s.timestamps[c.timestamp])
		}
	}
	return nil
}

// maxPooledDocument bounds the document text a pooled scan keeps for the
// next row (RowScanner.Scan).
const maxPooledDocument = 64 << 10

// Release readies a pooled scan for its next row: it drops the fields of
// the row it scanned, which the pool would otherwise keep reachable, and
// the text of a document larger than maxPooledDocument.
func (s *RowScan) Release() {
	for i, c := range s.rules.columns {
		switch c.decode {
		case decodeDriver, decodeBytes:
			s.dest[i] = nil
		}
	}
	for k := range s.documents {
		doc := &s.documents[k]
		doc.target = reflect.Value{}
		if cap(doc.Text) > maxPooledDocument {
			doc.Text = nil
		}
	}
	for k := range s.texts {
		s.texts[k].target = reflect.Value{}
	}
	for k := range s.arrays {
		s.arrays[k].target = reflect.Value{}
		s.arrays[k].read.Elem().SetZero()
	}
	clear(s.timestamps)
}

// heldElements holds a native array's elements as the driver's scan reads
// them, for the row scan to set target to.
type heldElements struct {
	// target is the row's field, holding its zero value until set.
	target reflect.Value
	// read points to a pointer to a list of the field's elements, which the
	// driver allocates for each row and leaves nil for NULL.
	read reflect.Value
}

// newHeldElements holds the elements of a field of type t, a list type or
// one that holds it: a pointer to it or a nullable wrapper of it.
func newHeldElements(t reflect.Type) heldElements {
	for {
		wrapper, wrapped := core.NullWrapperOf(t)
		if wrapped {
			t = wrapper.ValueType()
			continue
		}
		kind := t.Kind()
		if kind != reflect.Pointer {
			break
		}
		t = t.Elem()
	}
	list := reflect.SliceOf(t.Elem())
	fixed := t.Kind() == reflect.Array
	if fixed {
		list = reflect.ArrayOf(t.Len(), t.Elem())
	}
	held := heldElements{read: reflect.New(reflect.PointerTo(list))}
	return held
}

// set sets the field to the elements the driver read, leaving it zero for
// NULL.
func (h heldElements) set() {
	read := h.read.Elem()
	if read.IsNil() {
		return
	}
	field := h.target
	for {
		wrapper, wrapped := core.NullWrapperOf(field.Type())
		if wrapped {
			field = wrapper.Set(field)
			continue
		}
		kind := field.Kind()
		if kind != reflect.Pointer {
			break
		}
		field.Set(reflect.New(field.Type().Elem()))
		field = field.Elem()
	}
	list := read.Elem().Convert(field.Type())
	field.Set(list)
}

// heldDocument holds a stored document as the driver's scan hands it over,
// for the row scan to decode into target once the driver's scan has
// returned (RowScan.Row).
type heldDocument struct {
	column *rowColumn
	// target is the row's field, holding its zero value until decode.
	target reflect.Value
	// Text is the document's text, copied into a buffer the result's rows
	// share: a decoder copies what it keeps (json.Unmarshaler's contract).
	// null is a NULL's.
	Text []byte
	Null bool
}

// point readies h for a row whose field is target: it holds NULL until the
// driver's scan hands it the column.
func (h *heldDocument) point(target reflect.Value) {
	h.target = target
	h.Null = true
}

// Scan is database/sql's (sql.Scanner): src is the driver's value, text
// as a string or bytes the driver may reuse for its next row.
func (h *heldDocument) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		h.Null = true
	case string:
		hold(h, v)
	case []byte:
		hold(h, v)
	default:
		err := fmt.Errorf("JSON scan source must be string or []byte, got %s", gowalker.TypeText(reflect.TypeOf(src)))
		return err
	}
	return nil
}

// ScanBytes is pgx's (pgtype.BytesScanner), which pgx plans ahead of Scan
// for a json, jsonb or text column: v is the driver's memory, valid until
// its next call, where through Scan pgx would copy it first. Nil is NULL.
func (h *heldDocument) ScanBytes(v []byte) error {
	if v == nil {
		h.Null = true
		return nil
	}
	hold(h, v)
	return nil
}

// hold copies text, a document's, into h's buffer.
func hold[S string | []byte](h *heldDocument, text S) {
	h.Text = append(h.Text[:0], text...)
	h.Null = false
}

// decode decodes the held document into the row's field: NULL leaves it
// zero; a document decodes in place, keeping the digits of a number in an
// any (exactjson), to be present and spelled as encoding/json writes the
// field's type, or the row fails.
func (h *heldDocument) decode() error {
	if h.Null {
		return nil
	}
	err := h.column.decoder.UnmarshalPresent(h.Text, h.target.Addr().Interface())
	if err != nil {
		return err
	}
	err = h.column.keys.Validate(h.Text)
	return err
}

// utcRule puts every timestamp field, a row's settable field, holds in UTC.
type utcRule func(field reflect.Value)

// utcRuleOf is the rule for a field of type t, nil for a column that holds
// no timestamps (core.TypeOf). A driver reads a timestamp in a location of
// its own, pgx the process's local zone, and the text SQLite stores names
// one, so a row puts each in UTC once it is scanned: every provider answers
// the same text. The driver still scans the field itself, which costs no
// allocation an sql.Scanner destination would.
func utcRuleOf(t reflect.Type) utcRule {
	info := core.TypeOf(t)
	list := info.Type == core.FieldTypeArray && info.Elem == core.FieldTypeTimestamp
	if info.Type != core.FieldTypeTimestamp && !list {
		return nil
	}
	rule := utcRuleWithin(t)
	return rule
}

// utcRuleWithin is utcRuleOf within a type that holds timestamps: a
// time.Time, or a pointer to, a nullable wrapper of or a list of a type that
// holds them.
func utcRuleWithin(t reflect.Type) utcRule {
	wrapper, wrapped := core.NullWrapperOf(t)
	if wrapped {
		value := utcRuleWithin(wrapper.ValueType())
		rule := func(field reflect.Value) {
			held, ok := wrapper.Held(field)
			if ok {
				value(held)
			}
		}
		return rule
	}
	kind := t.Kind()
	switch kind {
	case reflect.Pointer:
		pointee := utcRuleWithin(t.Elem())
		rule := func(field reflect.Value) {
			if !field.IsNil() {
				pointee(field.Elem())
			}
		}
		return rule
	case reflect.Slice, reflect.Array:
		elem := utcRuleWithin(t.Elem())
		rule := func(field reflect.Value) {
			for i := range field.Len() {
				elem(field.Index(i))
			}
		}
		return rule
	}
	return timeInUTC
}

// timeInUTC is utcRuleOf a time.Time.
func timeInUTC(field reflect.Value) {
	at := field.Addr().Interface().(*time.Time)
	*at = at.UTC()
}

// timestampColumn parses the text a provider stores timestamps as (SQLite's
// quarrysql) into target, a time.Time or *time.Time field. A driver
// that reads the column's declared type as a timestamp hands over a
// time.Time instead.
type timestampColumn struct{ target reflect.Value }

func (c *timestampColumn) Scan(src any) error {
	if src == nil {
		kind := c.target.Kind()
		if kind != reflect.Pointer {
			err := fmt.Errorf("NULL into %s", gowalker.TypeText(c.target.Type()))
			return err
		}
		c.target.SetZero()
		return nil
	}
	var text string
	switch v := src.(type) {
	case time.Time:
		c.set(v)
		return nil
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		err := fmt.Errorf("timestamp scan source must be text or time.Time, got %s", gowalker.TypeText(reflect.TypeOf(src)))
		return err
	}
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		err = fmt.Errorf("timestamp text: %w", err)
		return err
	}
	c.set(at)
	return nil
}

func (c *timestampColumn) set(at time.Time) {
	target := c.target
	for target.Kind() == reflect.Pointer {
		target.Set(reflect.New(target.Type().Elem()))
		target = target.Elem()
	}
	// Through the field's address: a time.Time boxed by reflect.ValueOf
	// would allocate on every row.
	*target.Addr().Interface().(*time.Time) = at
}

// scans reports whether t, pointers stripped, is an sql.Scanner, which
// decodes the driver's value itself; the driver allocates the pointers.
func scans(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	implements := reflect.PointerTo(t).Implements(scannerType)
	return implements
}
