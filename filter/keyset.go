package filter

import (
	"encoding"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/cursor"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/internal/jsondoc"
	"github.com/ashtonian/quarry/quarryerr"
)

// Keyset pagination.
//
// Ordering model: NULL sorts greatest — after every value ascending, before
// every value descending. Nullable keys emit explicit NULLS LAST / NULLS
// FIRST so PostgreSQL and SQLite (whose defaults disagree) order alike, and
// the seek predicate is NULL-aware. A backward seek (previous page) inverts
// the whole ORDER BY and the predicate; NewPage restores presentation order.

// CursorKey is one component of the effective keyset: the API-facing name
// carried in tokens, the SQL expression emitted into ORDER BY and seek
// predicates, the row column a token value is read from, and how the key
// orders.
//
// A key reads Column of Table, quoted by the dialect, unless Expr is set, as
// a FieldSchema does; Column is also the result column a cursor reads the
// key's value from, so a computed key (Expr) names its result column there.
type CursorKey struct {
	Name     string
	Table    string
	Column   string
	Expr     string
	DataType core.FieldType
	// NumberKind retains the schema numeric range (Invalid uses int64/float64).
	NumberKind reflect.Kind
	// Enum is the database enum the key's column holds, whose labels order
	// its values by position (filtersql.Dialect.enumOrder); nil for any
	// other key.
	Enum      *core.Enum
	Direction SortDirection
	Nullable  bool
	// Path is the document member the key orders by (SortFieldSchema.Path).
	Path *JSONPath
}

// Keyset derives the effective keys for a sort: its fields followed by each
// tie-breaker the sort does not already order by, in the order given — a
// composite key's columns, in key order. A sort field orders by a
// tie-breaker when both read the same column (CursorKey.orders), whatever
// they are named: a sort field may be named as a key column it does not
// read. A tie-breaker without a name is none. The tie-breakers inherit the
// primary direction so a
// uniform-direction list keeps native row-value comparison available. SQL
// backends get this from filtersql.ListQuery.Build; a backend that walks
// rows in Go calls it directly so every backend walks one key list.
func Keyset(sort *SortResult, tieBreakers ...CursorKey) []CursorKey {
	var keys []CursorKey
	if sort != nil {
		keys = make([]CursorKey, 0, len(sort.Fields)+len(tieBreakers))
		for _, f := range sort.Fields {
			keys = append(keys, CursorKey{
				Name:       f.Name,
				Table:      f.Schema.Table,
				Column:     f.Schema.RowColumn(),
				Expr:       f.Schema.Expr,
				DataType:   f.Schema.DataType,
				NumberKind: f.Schema.NumberKind,
				Enum:       f.Schema.Enum,
				Direction:  f.Direction,
				Nullable:   f.Schema.Nullable || f.Schema.Path != nil,
				Path:       f.Schema.Path,
			})
		}
	}
	direction := SortAsc
	if len(keys) > 0 {
		direction = keys[0].Direction
	}
	for _, tieBreaker := range tieBreakers {
		ordered := slices.ContainsFunc(keys, tieBreaker.orders)
		if tieBreaker.Name == "" || ordered {
			continue
		}
		tieBreaker.Direction = direction
		keys = append(keys, tieBreaker)
	}
	return keys
}

// orders reports whether k and other order rows by the same value: one
// column, or one expression, and no path into a document.
func (k CursorKey) orders(other CursorKey) bool {
	same := k.Path == nil && other.Path == nil && columnOf(k.Table, k.Column, k.Expr) == columnOf(other.Table, other.Column, other.Expr)
	return same
}

// CursorPlan is what a repository needs to turn a fetched row set into a
// page: the effective keyset in presentation order, whether the query
// walked backwards, and whether the request carried a cursor.
type CursorPlan struct {
	Keys      []CursorKey
	Reverse   bool
	HasCursor bool
	// Offset is the rows the page's query skips; above 0 the page has rows
	// before it, as one after a cursor does.
	Offset int
	// ReadBack are the row columns of the rows' key, for a list that reads a
	// row back by it to place a cursor (filtersql.ListReadBack): a cursor too
	// long for its row's sort values then carries the key whole and each long
	// value short (ShortValue). Empty where nothing reads the row back, and a
	// cursor too long is E2065.
	ReadBack []string
}

// Token mints the PageToken positioned at a row. get resolves a key's value
// from the row by row column, which the key's order reads
// (KeyValueOrder.Read) into the value the token carries
// (KeyValueOrder.Value). reverse marks a token that seeks backwards (a
// page's start cursor).
func (p CursorPlan) Token(reverse bool, get func(column string) (any, error)) (*PageToken, error) {
	if len(p.Keys) == 0 {
		err := errors.New("cursor: no sort fields and no tie-breaker")
		return nil, err
	}
	fields := make([]CursorField, len(p.Keys))
	for i, k := range p.Keys {
		if k.Column == "" {
			err := fmt.Errorf("cursor key %q has no row column", k.Name)
			return nil, err
		}
		order, err := NewKeyValueOrder(k)
		if err != nil {
			return nil, err
		}
		raw, err := get(k.Column)
		if err != nil {
			err = fmt.Errorf("cursor key %q: %w", k.Name, err)
			return nil, err
		}
		v, err := order.Read(raw)
		if err != nil {
			err = fmt.Errorf("cursor key %q: %w", k.Name, err)
			return nil, err
		}
		fields[i] = CursorField{Name: k.Name, Value: order.Value(v), Direction: k.Direction}
	}
	token := &PageToken{Fields: fields, Reverse: reverse}
	return token, nil
}

// canonicalCursorValue reduces a value of a key of no scalar type (a codec's) to the
// canonical form a token carries and SQL binds: nil, string, bool, int64,
// uint64 or float64, NaN and the infinities included, which a float column
// may hold. The value is read
// as the database holds it first (corevalue.StoredValue: pointers followed, a
// driver.Valuer read, NULL as nil); then decimals (core.IsDecimalType)
// become their canonical text, times RFC 3339 UTC strings (the form SQLite
// stores), and text-marshalling types such as uuid.UUID their text.
// Anything else cannot resume a page and is an error, never an omitted
// cursor.
func canonicalCursorValue(v any) (any, error) {
	v, null, err := corevalue.StoredValue(v)
	if err != nil {
		err = fmt.Errorf("cursor: %w", err)
		return nil, err
	}
	if null {
		return nil, nil
	}
	switch t := v.(type) {
	case string, bool, int64:
		return t, nil
	case time.Time:
		cursorValue := corevalue.FormatTimestamp(t)
		return cursorValue, nil
	case []byte:
		err = errors.New("cursor: byte-slice keys are not supported")
		return nil, err
	case core.Decimal:
		var cursorValue any
		cursorValue, err = cursorDecimalValue(t)
		return cursorValue, err
	case encoding.TextMarshaler:
		var cursorValue any
		cursorValue, err = cursorTextValue(t)
		return cursorValue, err
	}
	rv := reflect.ValueOf(v)
	kind := rv.Kind()
	switch kind {
	case reflect.String:
		cursorValue := rv.String()
		return cursorValue, nil
	case reflect.Bool:
		cursorValue := rv.Bool()
		return cursorValue, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		cursorValue := rv.Int()
		return cursorValue, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return u, nil
		}
		cursorValue := int64(u)
		return cursorValue, nil
	case reflect.Float32, reflect.Float64:
		cursorValue := rv.Float()
		return cursorValue, nil
	case reflect.Struct:
		rvType := rv.Type()
		if core.IsDecimalType(rvType) {
			var cursorValue any
			cursorValue, err = cursorDecimalValue(v) // its pointer has the method set
			return cursorValue, err
		}
		// Sort schema generation also accepts pointer-receiver scalar
		// codecs. A value extracted from a row need not be addressable;
		// give the codec a copy instead of losing its pointer methods.
		pointerTo := reflect.PointerTo(rv.Type())
		if pointerTo.Implements(textMarshalerType) {
			pv := reflect.New(rv.Type())
			pv.Elem().Set(rv)
			p, ok := reflect.TypeAssert[encoding.TextMarshaler](pv)
			if ok {
				var cursorValue any
				cursorValue, err = cursorTextValue(p)
				return cursorValue, err
			}
		}
	}
	err = fmt.Errorf("cursor: unsupported key type %s", gowalker.TypeText(reflect.TypeOf(v)))
	return nil, err
}

func cursorDecimalValue(v any) (any, error) {
	text, err := core.DecimalText(v)
	if err != nil {
		err = fmt.Errorf("cursor: %s: %w", gowalker.TypeText(reflect.TypeOf(v)), err)
		return nil, err
	}
	return text, nil
}

func cursorTextValue(v encoding.TextMarshaler) (any, error) {
	b, err := v.MarshalText()
	if err != nil {
		err = fmt.Errorf("cursor: marshalling %s: %w", gowalker.TypeText(reflect.TypeOf(v)), err)
		return nil, err
	}
	s := string(b)
	return s, nil
}

// KeyValueOrder is one key's values compiled once: where a row holds the
// key's value, its column or a path's member, in which type, and whether
// it is a scalar's or a codec's are resolved as it is made, so a row's
// value is read straight into the corevalue.Scalar it compares as (Read) and
// ordered by corevalue.CompareScalars in the keyset's order, its type's one
// order (corevalue.CompareCanonical): NULL greatest, numbers and decimals
// exactly, a float's NaN after every number, text types by their canonical
// text's code points, false before true. Cursors, a memory store's walk
// and its key seeks read keys through it alike. A KeyValueOrder is safe
// for concurrent use.
type KeyValueOrder struct {
	key CursorKey
	// t is the type of the key's values (CursorKey.valueType).
	t core.TypeInfo
	// codec reports a key of no scalar type, read through canonicalCursorValue.
	codec bool
}

// NewKeyValueOrder compiles the order of k's values. A key of a type whose
// values have no order — a document, an array, a geo shape, any value —
// is refused, as is an interval key, which no list keys by
// (core.ErrIntervalKey).
func NewKeyValueOrder(k CursorKey) (KeyValueOrder, error) {
	t := k.valueType()
	o := KeyValueOrder{key: k, t: t, codec: !core.IsKeyType(k.DataType)}
	// A codec's value reduces to the scalar it is, which an object's or an
	// untyped key's order compares (corevalue.CompareCanonical).
	if o.codec && (k.Path != nil || k.DataType != core.FieldTypeObject && k.DataType != "") {
		err := fmt.Errorf("cursor key %q: a %s value has no order", k.Name, k.DataType)
		return KeyValueOrder{}, err
	}
	// An interval's Scalar is its IntervalKey, which no cursor value spells,
	// and no list keys by an interval.
	if k.DataType == core.FieldTypeInterval {
		err := fmt.Errorf("cursor key %q is interval: %w", k.Name, core.ErrIntervalKey)
		return KeyValueOrder{}, err
	}
	return o, nil
}

// SortValue is one value of a key as its KeyValueOrder reads it: the
// corevalue.Scalar it compares as, the zero Scalar for NULL.
type SortValue struct {
	s corevalue.Scalar
}

// Null reports NULL: a NULL column, or a path member that is absent.
func (v SortValue) Null() bool {
	null := v.s == (corevalue.Scalar{})
	return null
}

// Value is v as a cursor carries it, the value Token mints and
// ValidateCursor accepts: v's Scalar boxed in the key's value type
// (corevalue.Scalar.Value), nil for NULL. An int or float path's value is its
// member's canonical decimal text, as PostgreSQL orders the member as
// numeric. Boxing allocates, so a walk reads it only at a page's
// boundary.
func (o *KeyValueOrder) Value(v SortValue) any {
	s := v.s.Value(o.t)
	return s
}

// Read is raw, a row's value of the key's column, as the key's value: a
// column's read in its type (corevalue.StoredScalarOf: a value held in its
// canonical form as it is, neither normalized nor boxed, any other
// normalized once, a date key's
// time.Time as its day, a decimal key's INTEGER or REAL as its canonical
// text); a path's member read from the column's document in its member
// type, unboxed; a codec's as the scalar its Valuer or text form reduces
// to. NULL and a path's absent
// member are NULL: a JSON number beyond core.MaxDecimalDigits digits is no
// number member, as the SQL reads it.
func (o *KeyValueOrder) Read(raw any) (SortValue, error) {
	switch {
	case o.key.Path != nil:
		member, err := o.member(raw)
		return member, err
	case o.codec:
		codecValue, err := o.codecValue(raw)
		return codecValue, err
	}
	s, _, err := corevalue.StoredScalarOf(o.t, raw)
	if err != nil {
		err = fmt.Errorf("cursor: %s key: %w", o.key.DataType, err)
		return SortValue{}, err
	}
	v := SortValue{s: s}
	return v, nil
}

// member is the key's path's member of raw, the document its column holds
// (jsondoc.ReadDocument), read as a path of the key's type reads it
// (jsondoc.ReadPathScalar).
func (o *KeyValueOrder) member(raw any) (SortValue, error) {
	doc, err := jsondoc.ReadDocument(raw)
	if err != nil || doc == nil {
		return SortValue{}, err
	}
	i, found := jsondoc.Path(doc, o.key.Path.Segments)
	if !found {
		return SortValue{}, nil
	}
	m, present, err := jsondoc.ReadPathScalar(jsondoc.ScalarAt(doc, i), o.key.DataType)
	if err != nil || !present {
		return SortValue{}, err
	}
	if o.key.DataType == core.FieldTypeTimestamp {
		// A member of a timestamp's shape may name no instant
		// ("2026-02-30T00:00:00Z"), which PostgreSQL's cast refuses.
		_, err = corevalue.ScalarOf(o.t, m.Text())
		if err != nil {
			err = fmt.Errorf("cursor: %s key: %w", o.key.DataType, err)
			return SortValue{}, err
		}
	}
	v := SortValue{s: m}
	return v, nil
}

// codecValue is raw, a codec key's value, as the scalar it reduces to
// (canonicalCursorValue).
func (o *KeyValueOrder) codecValue(raw any) (SortValue, error) {
	held, err := canonicalCursorValue(raw)
	if err != nil || held == nil {
		return SortValue{}, err
	}
	s, err := corevalue.ScalarOf(o.t, held)
	if err != nil {
		err = fmt.Errorf("cursor: %w", err)
		return SortValue{}, err
	}
	v := SortValue{s: s}
	return v, nil
}

// ReadCursor is v, the value a validated cursor (ValidateCursor) holds for
// the key, read as Read reads a row's.
func (o *KeyValueOrder) ReadCursor(v any) (SortValue, error) {
	held, err := cursorKeyValue(o.key, v)
	if err != nil || held == nil {
		err = cursorValueError(o.key, err)
		return SortValue{}, err
	}
	s, err := corevalue.ScalarOf(o.t, held)
	if err != nil {
		err = cursorValueError(o.key, err)
		return SortValue{}, err
	}
	sv := SortValue{s: s}
	return sv, nil
}

// cursorValueError is err, an error reading a cursor's value for key k;
// nil for none.
func cursorValueError(k CursorKey, err error) error {
	if err == nil {
		return nil
	}
	err = fmt.Errorf("cursor value for key %q: %w", k.Name, err)
	return err
}

// Compare orders a and b, two values o read, in the keyset's order: NULL
// after every value. Two values no order compares, a codec's number and
// text, are an error, never ordered by their text.
func (o *KeyValueOrder) Compare(a, b SortValue) (int, error) {
	an, bn := a.Null(), b.Null()
	switch {
	case an && bn:
		return 0, nil
	case an:
		return 1, nil
	case bn:
		return -1, nil
	}
	c, ok := corevalue.CompareScalars(a.s, b.s)
	if !ok {
		err := fmt.Errorf("comparing values of key %q: %s and %s are incomparable", o.key.Name,
			gowalker.TypeText(reflect.TypeOf(o.Value(a))), gowalker.TypeText(reflect.TypeOf(o.Value(b))))
		return 0, err
	}
	return c, nil
}

// NumberPath reports an int or float path key, whose values are its
// members' canonical decimal text (KeyValueOrder.Value).
func (k CursorKey) NumberPath() bool {
	numberPath := k.Path != nil && (k.DataType == core.FieldTypeInt || k.DataType == core.FieldTypeFloat)
	return numberPath
}

// valueType is the type k's values are of: a path's member's
// (filterbase.MemberType), a decimal for a number path, otherwise k's own,
// an enum's labels included.
func (k CursorKey) valueType() core.TypeInfo {
	if k.Path != nil {
		valueType := filterbase.MemberType(k.DataType)
		return valueType
	}
	info := core.TypeInfo{Type: k.DataType, NumberKind: k.NumberKind, Enum: k.Enum}
	return info
}

// ValidateCursor rejects a token whose field list disagrees with the active
// keyset: a cursor minted under one sort must not be replayed under
// another. Values must match each key's type, numeric range and
// nullability. On success values are normalized in place; on failure the
// token is unchanged. Keys without scalar schema metadata (including custom
// scalar marshalers) are checked only for a canonical scalar and nullability.
func ValidateCursor(token *PageToken, keys []CursorKey) error {
	plan := CursorPlan{Keys: keys}
	err := plan.Validate(token)
	return err
}

// Validate is ValidateCursor of token on p's keys, which also takes the
// values a cursor of p carries short (ShortValue): Resume makes them whole.
func (p CursorPlan) Validate(token *PageToken) error {
	keys := p.Keys
	mismatch := token == nil || len(token.Fields) != len(keys) || len(keys) == 0
	if !mismatch {
		for i, f := range token.Fields {
			if f.Name != keys[i].Name || f.Direction != keys[i].Direction {
				mismatch = true
				break
			}
		}
	}
	if mismatch {
		err := quarryerr.NewError(quarryerr.CodeInvalidCursor, "cursor does not match the active sort")
		return err
	}
	values := make([]any, len(keys))
	for i, k := range keys {
		v, err := p.cursorValue(k, token.Fields[i].Value)
		if err != nil {
			err = quarryerr.NewError(quarryerr.CodeInvalidCursor, fmt.Sprintf("invalid cursor value for field %q", k.Name),
				quarryerr.WithCause(err))
			return err
		}
		values[i] = v
	}
	for i, v := range values {
		token.Fields[i].Value = v
	}
	return nil
}

// cursorValue is raw, a token's value for k, one of p's keys: a value cut
// short as it is, where p's cursors carry k's so, and any other normalized
// (cursorKeyValue).
func (p CursorPlan) cursorValue(k CursorKey, raw any) (any, error) {
	short, isShort := raw.(ShortValue)
	if isShort && p.shortens(k) {
		err := corevalue.CheckText(short.start)
		return short, err
	}
	v, err := cursorKeyValue(k, raw)
	return v, err
}

// cursorKeyValue is a token's value for key k, normalized as a value k's
// column holds (corevalue.NormalizeStored): a float column's NaN or infinity,
// on which a page may end, is kept, and an integer above int64, which no
// column holds (corevalue.ErrIntegerBeyondStorage), is an error.
func cursorKeyValue(k CursorKey, raw any) (any, error) {
	v, err := canonicalCursorValue(raw)
	switch {
	case err != nil:
		return nil, err
	case v == nil:
		if !k.Nullable {
			err = errors.New("null is not allowed")
			return nil, err
		}
		return nil, nil
	case k.NumberPath():
		// An earlier release's token carries an int64 or float64: it resumes.
		var scalar any
		scalar, err = corevalue.NormalizeScalar(core.FieldTypeDecimal, reflect.Invalid, v)
		return scalar, err
	}
	v, err = corevalue.NormalizeStored(k.DataType, k.NumberKind, v)
	if err != nil {
		return nil, err
	}
	if k.DataType == core.FieldTypeInt {
		// No row holds the bound, so quarry minted no cursor with it.
		err = corevalue.StoredInteger(v)
		if err != nil {
			return nil, err
		}
	}
	text, isText := v.(string)
	if !isText {
		return v, nil
	}
	err = corevalue.CheckText(text)
	if err != nil {
		return nil, err
	}
	return text, nil
}

// --- Tokens ---

// CursorField is one keyset component of a PageToken: the API sort-field
// name, the boundary row's canonical value (as CursorPlan.Token mints it),
// and the presentation direction.
type CursorField struct {
	Name      string        `msgpack:"n" json:"name"`
	Value     any           `msgpack:"v" json:"value"`
	Direction SortDirection `msgpack:"d" json:"direction"`
}

// PageToken encodes a composite keyset cursor position. The field list
// mirrors the effective keyset; Reverse marks a backward seek (a page's
// start cursor). A field's value may be a float's NaN or infinity, since
// a page may end on one.
type PageToken struct {
	Fields  []CursorField `msgpack:"f" json:"fields"`
	Reverse bool          `msgpack:"r,omitempty" json:"reverse,omitempty"`
}

// cursorGeneration versions the quarry cursor wire format. Generation 3:
// canonical scalar values and the NULL / reverse seek model.
//
// A release reads its own generation only. DecodeCursor answers a token of
// any other generation with E2082 "unsupported cursor version", whatever the
// token holds, and the client starts again from the first page. A token of
// this generation is held to PageToken's and CursorField's members exactly: a
// member neither declares is E2082 "invalid cursor data", and a member it
// lacks decodes as the zero value. Adding, removing or retyping a member of
// either is therefore a format change and takes a new generation. Without
// one, during a rolling deploy a replica on the older release refuses the
// newer release's cursors as malformed, or misreads them. A member's value
// an older release refuses changes no member: that release answers the
// token with E2082 and the client starts again, as it would from a
// generation the release does not read, while every other token still
// resumes. A float key's NaN or infinity, which a release that predates
// carrying them refuses to decode, is "invalid cursor data"; a number
// path's decimal text, which a release that predates it refuses for the
// key, is "invalid cursor value for field"; a value cut short (ShortValue),
// a list to a release that predates it, is "invalid cursor data".
const cursorGeneration uint32 = 3

// maxCursorLen bounds a cursor both ways: DecodeCursor rejects a longer
// token before decoding, and EncodeCursor refuses to mint one, so the server
// never hands out a cursor its next request would reject. Tokens carry a
// handful of scalars and ride in a query string.
const maxCursorLen = 4096

// EncodeCursor encodes a PageToken to an opaque base64url token. Values
// must already be canonical. A token over the decode limit is E2065.
func EncodeCursor(token *PageToken) (string, error) {
	if token == nil {
		return "", nil
	}
	cur, err := encodeToken(token)
	if err != nil {
		return "", err
	}
	if len(cur) > maxCursorLen {
		names := make([]string, len(token.Fields))
		for i, f := range token.Fields {
			names[i] = f.Name
		}
		err = quarryerr.NewError(quarryerr.CodeCursorTooLarge, fmt.Sprintf("the sort values at this page boundary (%s) encode to a %d-byte cursor, over the %d-byte limit; sort by a shorter field", strings.Join(names, ", "), len(cur), maxCursorLen))
		return "", err
	}
	return cur, nil
}

// encodeToken is token encoded, whatever its length.
func encodeToken(token *PageToken) (string, error) {
	wire := *token
	if token.Short() {
		wire.Fields = slices.Clone(token.Fields)
	}
	for i, f := range wire.Fields {
		short, isShort := f.Value.(ShortValue)
		if isShort {
			wire.Fields[i].Value = short.wire()
		}
	}
	cur, err := cursor.Encode(wire, cursor.WithGeneration(cursorGeneration))
	if err != nil {
		err = fmt.Errorf("encoding cursor: %w", err)
		return "", err
	}
	return cur, nil
}

// DecodeCursor decodes an opaque cursor to a PageToken whose values are
// canonical (as CursorPlan.Token mints them) or cut short (ShortValue); a
// token carrying any other value type is rejected as malformed.
func DecodeCursor(encoded string) (*PageToken, error) {
	invalid := func(msg string, cause error) error {
		err := quarryerr.NewError(quarryerr.CodeInvalidCursor, msg, quarryerr.WithCause(cause))
		return err
	}
	if encoded == "" {
		err := invalid("cursor is empty", nil)
		return nil, err
	}
	if len(encoded) > maxCursorLen {
		err := invalid("cursor is too long", nil)
		return nil, err
	}
	token, err := cursor.Decode[PageToken](
		encoded,
		cursor.ExpectGeneration(cursorGeneration),
	)
	if err != nil {
		msg := "invalid cursor data"
		if errors.Is(err, cursor.ErrCursorGeneration) {
			msg = "unsupported cursor version"
		}
		err = invalid(msg, err)
		return nil, err
	}
	for i, f := range token.Fields {
		list, isList := f.Value.([]any)
		if isList {
			short, isShort := readShortValue(list)
			if isShort {
				token.Fields[i].Value = short
				continue
			}
		}
		switch f.Value.(type) {
		case nil, string, bool, float64, float32,
			int, int8, int16, int32, int64,
			uint, uint8, uint16, uint32, uint64:
		default:
			err = invalid("invalid cursor data", fmt.Errorf("field %q holds %s", f.Name, corebase.JSONKind(f.Value)))
			return nil, err
		}
		v, err := canonicalCursorValue(f.Value)
		if err != nil {
			err = invalid("invalid cursor data", err)
			return nil, err
		}
		token.Fields[i].Value = v
	}
	pageToken := &token
	return pageToken, nil
}

// --- Pages ---

// Page is the list-response envelope, with cursor metadata and optional
// relation and facet projections. Its JSON members are flat.
type Page[T any] struct {
	// Items are the page's rows in presentation order. NewPage never leaves
	// it nil, so a page with no rows encodes "items":[], as a client reading
	// an array expects.
	Items    []T      `json:"items"`
	PageInfo PageInfo `json:"page_info"`

	// Relations holds projected M2M relation IDs grouped by owner PK,
	// keyed by include-field name, when the request asked for `include`
	// projections.
	Relations map[string]map[string][]string `json:"_relations,omitempty"`
	// Truncated names, per include field, the owners whose related IDs
	// were cut at the per-owner cap (IncludeRows.Truncated).
	Truncated map[string][]string `json:"_truncated,omitempty"`
	// Expanded holds, per expanded relation field, the related rows the
	// relation's Relations name, each by its key's text as Relations names
	// it, when the request asked to `expand` the relation. Each row is the
	// related resource's, as it encodes under the relation's field mask.
	Expanded map[string]map[string]any `json:"_expanded,omitempty"`
	// Facets counts the matched population by each requested facet field
	// (FacetMap), when the request asked for `facets`.
	Facets map[string][]FacetBucket `json:"facets,omitempty"`
	// Groups are the matched population's groups and aggregates, when the
	// request asked to `group_by` or `aggregate`.
	Groups *Groups `json:"groups,omitempty"`
}

// NewPage builds a Page from rows fetched with a Build result's query:
// up to limit+1 rows in query order. It truncates to limit, restores
// presentation order after a backward seek, derives has_next_page /
// has_prev_page, and mints start and end cursors. value resolves a key's
// value from a row by row column (e.g. CursorValueByTag with the "db" tag).
// A cursor that cannot be minted is an error — a page that reports more
// rows but carries no cursor strands the client. An empty page, from nil
// rows or none, has empty non-nil Items and reports neither direction: it
// has no row to mint a cursor from, so a client whose cursor outlived its
// rows starts again from the first page. A limit below 1 is an error: a
// page holds at least one row, and the query fetched limit+1.
func NewPage[T any](items []T, limit int, plan CursorPlan, value func(item T, column string) (any, error)) (*Page[T], error) {
	if limit < 1 {
		err := fmt.Errorf("building page: limit %d is below 1", limit)
		return nil, err
	}
	if len(items) == 0 {
		// A query that matches nothing leaves its rows nil.
		empty := &Page[T]{Items: []T{}}
		return empty, nil
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	if plan.Reverse {
		items = slices.Clone(items)
		slices.Reverse(items)
	}

	page := &Page[T]{}
	page.Items = items
	if plan.Reverse {
		page.PageInfo.HasPrevPage = hasMore
		page.PageInfo.HasNextPage = true // the backward seek started from a later page
	} else {
		page.PageInfo.HasNextPage = hasMore
		page.PageInfo.HasPrevPage = plan.HasCursor || plan.Offset > 0
	}
	if page.PageInfo.HasNextPage {
		last := items[len(items)-1]
		cur, err := mintCursor(plan, false, func(col string) (any, error) {
			v, err := value(last, col)
			return v, err
		})
		if err != nil {
			err = fmt.Errorf("building end cursor: %w", err)
			return nil, err
		}
		page.PageInfo.EndCursor = cur
	}
	if page.PageInfo.HasPrevPage {
		first := items[0]
		cur, err := mintCursor(plan, true, func(col string) (any, error) {
			v, err := value(first, col)
			return v, err
		})
		if err != nil {
			err = fmt.Errorf("building start cursor: %w", err)
			return nil, err
		}
		page.PageInfo.StartCursor = cur
	}
	return page, nil
}

func mintCursor(plan CursorPlan, reverse bool, get func(string) (any, error)) (Cursor, error) {
	token, err := plan.Token(reverse, get)
	if err != nil {
		return "", err
	}
	s, err := EncodeCursor(token)
	if errors.Is(err, quarryerr.CodeCursorTooLarge) && len(plan.ReadBack) > 0 {
		s, err = encodeToken(plan.shortened(token))
		if err == nil && len(s) > maxCursorLen {
			err = plan.keyTooLarge(len(s))
		}
	}
	if err != nil {
		return "", err
	}
	text := Cursor(s)
	return text, nil
}

// CursorValueByTag extracts a struct field value by matching a struct tag,
// for use as NewPage's value function (tagKey "db", tagValue the row
// column). Fields promoted from embedded structs match too. Returns an
// error if no field matches.
func CursorValueByTag(entity any, tagKey, tagValue string) (any, error) {
	rv := reflect.ValueOf(entity)
	kind := rv.Kind()
	if kind == reflect.Pointer {
		if rv.IsNil() {
			err := fmt.Errorf("cursor: entity is nil")
			return nil, err
		}
		rv = rv.Elem()
	}
	walk, err := core.StructFieldsOf(rv.Type(), core.JSONTagKey, tagKey)
	if err != nil {
		err = fmt.Errorf("cursor: %w", err)
		return nil, err
	}
	f, ok := walk.ColumnTagged(tagValue)
	if !ok {
		err = fmt.Errorf("cursor: no field with tag %s=%q", tagKey, tagValue)
		return nil, err
	}
	fv, err := f.Value(rv)
	if err != nil {
		err = fmt.Errorf("cursor: %w", err)
		return nil, err
	}
	cursorValueByTag := fv.Interface()
	return cursorValueByTag, nil
}
