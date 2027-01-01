package corevalue

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/rowtype"
)

// ErrInvalidText is the error request text is refused with when it holds
// U+0000 or is not valid UTF-8.
var ErrInvalidText = coretext.ErrInvalidText

// CheckText refuses s when it holds U+0000 or is not valid UTF-8, wrapping
// ErrInvalidText. PostgreSQL refuses both in text and jsonb parameters, and
// SQLite stores them as sent and ends a LIKE or GLOB pattern at U+0000, so
// a request value holding either would fail at execution on one backend and
// match differently on another. Request values are checked where they are
// read; values the server stored are not.
func CheckText(s string) error {
	err := coretext.CheckText(s)
	return err
}

// CheckValueText is CheckText for every string of a normalized request
// value: the value itself, a list's or a key's elements, and a document's
// member names and members, at any depth. The error names where the string
// stands. Values of other types hold no request text a backend binds as
// written.
func CheckValueText(v any) error {
	place, err := invalidText(v)
	if err == nil {
		return nil
	}
	if len(place) == 0 {
		return err
	}
	// Named once, whole: an error wrapped at each level would copy the text
	// of every level below it.
	slices.Reverse(place)
	err = fmt.Errorf("%s: %w", strings.Join(place, ": "), err)
	return err
}

// invalidText is why v holds text CheckText refuses, and where: the
// containers' steps to it, innermost first.
func invalidText(v any) ([]string, error) {
	switch x := v.(type) {
	case string:
		err := CheckText(x)
		return nil, err
	case []any:
		place, err := invalidElementText(x)
		return place, err
	case core.Key:
		place, err := invalidElementText(x)
		return place, err
	case map[string]any:
		for name, member := range x {
			err := CheckText(name)
			if err != nil {
				err = fmt.Errorf("member name %q: %w", name, err)
				return nil, err
			}
			place, err := invalidText(member)
			if err != nil {
				place = append(place, name)
				return place, err
			}
		}
	}
	return nil, nil
}

func invalidElementText(elements []any) ([]string, error) {
	for i, element := range elements {
		place, err := invalidText(element)
		if err != nil {
			place = append(place, fmt.Sprintf("[%d]", i))
			return place, err
		}
	}
	return nil, nil
}

// NormalizeScalar validates a decoded request value against a field's data
// type and returns the canonical Go value filter ASTs and patch operations
// carry:
//
//   - core.FieldTypeInt → int64 (signed kinds) or uint64 (unsigned),
//     range-checked against kind
//   - core.FieldTypeFloat → finite float64, range-checked against kind
//   - core.FieldTypeDecimal → canonical decimal text (core.DecimalText)
//   - core.FieldTypeString → string (encoding.TextMarshaler accepted, on
//     the value or its pointer)
//   - core.FieldTypeUUID → canonical lowercase UUID string
//   - core.FieldTypeBool → bool
//   - core.FieldTypeTimestamp → RFC 3339 UTC string with nanosecond
//     precision, of fixed width (TimestampLayout); a UTC year outside 0001
//     to 9999 is an error (time.Time accepted)
//   - core.FieldTypeDate → YYYY-MM-DD (rowtype.Date accepted, and a
//     time.Time at midnight, as a driver scans a SQL DATE)
//   - core.FieldTypeTime, core.FieldTypeInterval, core.FieldTypeInet,
//     core.FieldTypeCIDR, core.FieldTypeMACAddr → the canonical text of
//     rowtype's LocalTime, Interval, Inet, CIDR and MACAddr (each type
//     accepted, a time.Time's wall clock for a time of day, and
//     netip.Addr, netip.Prefix and net.HardwareAddr where they hold the
//     value)
//   - core.FieldTypeBytes → the []byte its base64 text encodes, as
//     encoding/json writes one (a slice of bytes accepted, and its memory
//     shared)
//
// Other data types pass through unchanged. Non-nil pointers are
// dereferenced first, so typed Go input (*int64, *time.Time) normalizes like
// its value, and a value of a named string, integer, float or bool type
// normalizes as its kind's value does: a named string as the string it
// holds, for every type a string spells. A nil value is an error; callers
// decide separately whether a field admits null.
func NormalizeScalar(dt core.FieldType, kind reflect.Kind, v any) (any, error) {
	v, err := core.Deref(v)
	if err != nil {
		return nil, err
	}
	if !core.IsKeyType(dt) && dt != core.FieldTypeBytes {
		return v, nil
	}
	if v == nil {
		err = fmt.Errorf("expected %s, got null", dt)
		return nil, err
	}
	switch dt {
	case core.FieldTypeBytes:
		raw, err := bytesOf(v)
		if err != nil {
			return nil, err
		}
		return raw, nil
	case core.FieldTypeInt:
		if isUnsignedKind(kind) {
			n, err := NormalizeUint(v, kind)
			scalar, err := heldInteger(v, n, err)
			return scalar, err
		}
		n, err := NormalizeInt(v, kind)
		scalar, err := heldInteger(v, n, err)
		return scalar, err
	case core.FieldTypeFloat:
		f, err := NormalizeFloat(v, kind)
		if err != nil {
			return nil, err
		}
		held, ok := v.(float64)
		matched := ok && math.Float64bits(held) == math.Float64bits(f)
		if matched {
			return v, nil // boxing f again would allocate
		}
		return f, nil
	case core.FieldTypeDecimal:
		s, err := core.DecimalText(plainString(v))
		if err != nil {
			return nil, err
		}
		held, ok := v.(string)
		if ok && held == s {
			return v, nil // boxing s again would allocate
		}
		return s, nil
	case core.FieldTypeBool:
		b, ok := boolean(v)
		if !ok {
			err = fmt.Errorf("expected a boolean, got %s", corebase.JSONKind(v))
			return nil, err
		}
		return b, nil
	}
	v = plainString(v)
	s, err := canonicalText(dt, v)
	if err != nil {
		return nil, err
	}
	held, ok := v.(string)
	if ok && held == s {
		return v, nil // boxing s again would allocate
	}
	return s, nil
}

// bytesOf is the bytes v, dereferenced and not nil, holds: a slice of
// bytes' own, or those its base64 text encodes, read as encoding/json
// reads it.
func bytesOf(v any) ([]byte, error) {
	rv := reflect.ValueOf(v)
	bytes := corebase.IsByteSlice(rv.Type())
	if bytes {
		raw := rv.Bytes()
		return raw, nil
	}
	text, isText := plainString(v).(string)
	if !isText {
		err := fmt.Errorf("expected base64 text, got %s", corebase.JSONKind(v))
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		err = fmt.Errorf("expected base64 text: %w", err)
		return nil, err
	}
	return raw, nil
}

// heldInteger is n, v's normalized integer, as v when v already holds it:
// boxing n again would allocate on every row a list, filter or facet
// reads.
func heldInteger[T int64 | uint64](v any, n T, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	held, ok := v.(T)
	if ok && held == n {
		return v, nil
	}
	return n, nil
}

// canonicalText is the canonical text of v, a value of dt, a type whose
// canonical value is text other than decimal (NormalizeScalar), read as
// NormalizeScalar reads it: dereferenced, not nil, and its named string
// type's string (plainString).
func canonicalText(dt core.FieldType, v any) (string, error) {
	switch dt {
	case core.FieldTypeString:
		s, ok := text(v)
		if !ok {
			err := fmt.Errorf("expected a string, got %s", corebase.JSONKind(v))
			return "", err
		}
		return s, nil
	case core.FieldTypeUUID:
		s, isText := v.(string)
		if isText && canonicalUUID(s) {
			return s, nil // a stored UUID is read on every row a filter or set reads; formatting it again allocates
		}
		id, err := uuidOf(v)
		if err != nil {
			return "", err
		}
		idString := id.String() // canonical: lowercase, hyphenated
		return idString, nil
	case core.FieldTypeDate:
		vText, ok := v.(string)
		if ok {
			date, err := rowtype.ParseDate(vText)
			s := string(date)
			return s, err
		}
		t, ok := v.(time.Time)
		if ok {
			date, err := rowtype.DateOf(t)
			s := string(date)
			return s, err
		}
		err := fmt.Errorf("expected a civil date string, got %s", corebase.JSONKind(v))
		return "", err
	case core.FieldTypeTimestamp:
		text, isText := v.(string)
		if isText && canonicalTimestamp(text) {
			return text, nil // a stored timestamp is read on every row a list, filter or facet reads; parsing it to format it again was most of a list ordered by it
		}
		t, err := timestampOf(v)
		if err != nil {
			return "", err
		}
		timestamp := FormatTimestamp(t)
		return timestamp, nil
	case core.FieldTypeTime:
		localTime, err := normalizeLocalTime(v)
		return localTime, err
	case core.FieldTypeInterval:
		interval, err := normalizeInterval(v)
		return interval, err
	case core.FieldTypeInet:
		inet, err := normalizeInet(v)
		return inet, err
	case core.FieldTypeCIDR:
		cidr, err := normalizeCIDR(v)
		return cidr, err
	case core.FieldTypeMACAddr:
		macAddr, err := normalizeMACAddr(v)
		return macAddr, err
	}
	err := fmt.Errorf("a %s value has no canonical text", dt)
	return "", err
}

// canonicalUUID reports s is a UUID's canonical text: lower-case
// hexadecimal, hyphenated 8-4-4-4-12, the text uuid.UUID.String writes.
func canonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return true
}

// uuidOf is the UUID v spells, as canonicalText reads a UUID: a UUID
// type's value, or text in any form uuid.Parse reads.
func uuidOf(v any) (uuid.UUID, error) {
	id, ok := v.(uuid.UUID)
	if ok {
		return id, nil
	}
	s, ok := text(v)
	if !ok {
		err := fmt.Errorf("expected a UUID string, got %s", corebase.JSONKind(v))
		return uuid.UUID{}, err
	}
	id, err := uuid.Parse(s)
	if err != nil {
		err = fmt.Errorf("invalid UUID %q", s)
		return uuid.UUID{}, err
	}
	return id, nil
}

// timestampOf is the instant v spells, in UTC, as canonicalText reads a
// timestamp: a time.Time or RFC 3339 text, in the years 0001 to 9999 in
// UTC. UTC also drops a monotonic clock reading, so instants compare by
// their wall clock, as their canonical texts do.
func timestampOf(v any) (time.Time, error) {
	t, err := toTime(v)
	if err != nil {
		return time.Time{}, err
	}
	utc := t.UTC()
	year := utc.Year()
	if year < minTimestampYear || year > maxTimestampYear {
		err = fmt.Errorf("timestamp %s is outside the years 0001 to 9999 in UTC", t.Format(time.RFC3339Nano))
		return time.Time{}, err
	}
	return utc, nil
}

// plainString is v as a string when it is of a named string type (Date,
// LocalTime, an application's `type Stamp string`), so the reader of every
// type a string spells takes it as it takes the string it holds, which is
// what a driver binds for it. A json.Number is a number, and any other
// value is itself.
func plainString(v any) any {
	switch v.(type) {
	case string, json.Number:
		return v // already plain; returning rv.String() would box it again
	}
	rv := reflect.ValueOf(v)
	kind := rv.Kind()
	if kind != reflect.String {
		return v
	}
	rvString := rv.String()
	return rvString
}

// NormalizeStored is NormalizeScalar for v, a value a column of type dt
// holds rather than a request value: a float column's NaN or infinity is
// kept, as a float64, and a decimal column's, as the text PostgreSQL's
// numeric writes it ("NaN", "Infinity", "-Infinity"), where
// NormalizeScalar refuses one (NonFinite), and a bool column's integer 0
// or 1 is false or true, as SQLite stores a boolean. A request value is
// finite; a stored one need not be, since a table written outside quarry
// may hold NaN and both infinities (PostgreSQL's float8 and numeric; SQLite
// stores a float's infinities, holds a float's NaN as NULL, and has no
// decimal one). Rows Evaluate reads and the values a cursor carries
// normalize through it.
func NormalizeStored(dt core.FieldType, kind reflect.Kind, v any) (any, error) {
	held, err := core.Deref(v)
	if err != nil {
		return nil, err
	}
	rv := reflect.ValueOf(held)
	switch {
	case dt == core.FieldTypeFloat && NonFinite(dt, held):
		stored := rv.Float()
		return stored, nil
	case dt == core.FieldTypeDecimal && NonFinite(dt, held):
		stored := rv.String()
		return stored, nil
	case dt == core.FieldTypeBool:
		b, ok := storedBool(rv)
		if ok {
			return b, nil
		}
	}
	stored, err := NormalizeScalar(dt, kind, v)
	return stored, err
}

// storedBool is the boolean an integer 0 or 1 stores; ok is false for any
// other value.
func storedBool(rv reflect.Value) (bool, bool) {
	kind := rv.Kind()
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n := rv.Int()
		ok := n == 1
		matched := n == 0 || n == 1
		return ok, matched
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n := rv.Uint()
		ok := n == 1
		matched := n == 0 || n == 1
		return ok, matched
	}
	return false, false
}

// StoredScalar is v, the value a row holds for a column of type dt — what a
// driver scans it into, or an application's row field — in its canonical
// form (NormalizeStored), and false for SQL NULL. v is read as the database
// holds it first (StoredValue), so a time.Time a driver scans a DATE into is
// its day and a Valuer's value is what it writes, and a number a driver or
// Valuer gives as text (a numeric's) is read as that number. Evaluate's rows
// and a keyset's cursors are read through it, so both hold a row's value as
// the statement that reads it compares it.
func StoredScalar(dt core.FieldType, kind reflect.Kind, v any) (any, bool, error) {
	held, null, err := StoredValue(v)
	if err != nil || null {
		return nil, false, err
	}
	rv := reflect.ValueOf(held)
	rvKind := rv.Kind()
	if rvKind == reflect.String && (dt == core.FieldTypeInt || dt == core.FieldTypeFloat) {
		held = json.Number(rv.String())
	}
	scalar, err := NormalizeStored(dt, kind, held)
	if err != nil {
		return nil, false, err
	}
	return scalar, true, nil
}

// TimestampLayout is the canonical timestamp text: RFC 3339 in UTC with
// exactly nine fractional digits. The width is fixed, so where timestamps
// are stored and compared as text (SQLite), text order is time order:
// time.RFC3339Nano trims trailing zeros, which sorts `…05.5Z` before
// `…05Z`. A timestamp's UTC year is 0001 to 9999, so its year has four
// digits too.
const TimestampLayout = "2006-01-02T15:04:05.000000000Z07:00"

// The years a timestamp's UTC instant may fall in.
const (
	minTimestampYear = 1
	maxTimestampYear = 9999
)

// FormatTimestamp renders t in the canonical timestamp form
// (TimestampLayout). Its width is fixed for a UTC year of 0001 to 9999,
// the instants NormalizeScalar accepts.
func FormatTimestamp(t time.Time) string {
	timestamp := t.UTC().Format(TimestampLayout)
	return timestamp
}

// StampAfter is the stamp a write at at leaves on a row whose timestamp
// column holds stored: the later of at and stored plus step, in canonical
// text (FormatTimestamp), so a row's stamps strictly increase however the
// writers' clocks read; at's when stored is nil, NULL. at and stored are
// each a time.Time or RFC 3339 text, stored as a row stores it, a BLOB's
// bytes included; step is positive. patch.ComposedPatch.Apply and SQLite's
// quarry_stamp compute it for quarry.UpdatedAt.
func StampAfter(at, stored any, step time.Duration) (string, error) {
	bound, err := stampTime(at)
	if err != nil {
		err = fmt.Errorf("stamp time: %w", err)
		return "", err
	}
	if stored == nil {
		stamp := FormatTimestamp(bound)
		return stamp, nil
	}
	previous, err := stampTime(stored)
	if err != nil {
		err = fmt.Errorf("stored stamp: %w", err)
		return "", err
	}
	next := previous.Add(step)
	later := bound
	if next.After(bound) {
		later = next
	}
	stamp := FormatTimestamp(later)
	return stamp, nil
}

// stampTime is v, a time.Time or RFC 3339 text, a BLOB's bytes included,
// as a time.
func stampTime(v any) (time.Time, error) {
	text, isBytes := v.([]byte)
	if isBytes {
		at, err := toTime(string(text))
		return at, err
	}
	at, err := toTime(v)
	return at, err
}

// MicrosecondTimestamp is text, a timestamp's canonical text
// (FormatTimestamp), as a PostgreSQL TIMESTAMPTZ column holds it
// (MicrosecondTime). Two timestamps PostgreSQL holds equal have one text.
func MicrosecondTimestamp(text string) (string, error) {
	at, err := time.Parse(time.RFC3339Nano, text)
	failed := err != nil || FormatTimestamp(at) != text
	if failed {
		err = fmt.Errorf("timestamp %q is not canonical text", text)
		return "", err
	}
	microsecondTimestamp := FormatTimestamp(MicrosecondTime(at))
	return microsecondTimestamp, nil
}

// MicrosecondTime is at as a PostgreSQL TIMESTAMPTZ column holds it: rounded
// to the microsecond as PostgreSQL rounds the text it reads, the fraction of
// its second a double scaled with rint, ties to even, carrying into the next
// second, and so past the year 9999, whose last half microsecond no
// timestamp in JSON follows.
func MicrosecondTime(at time.Time) time.Time {
	fraction := float64(at.Nanosecond()) / float64(time.Second)
	micros := time.Duration(math.RoundToEven(fraction*1e6)) * time.Microsecond
	held := at.Truncate(time.Second).Add(micros)
	return held
}

// AnySlice returns v as []any when it is the decoder's []any or any typed
// slice or array ([]string, []int64, []uuid.UUID). Byte slices are not
// treated as lists.
func AnySlice(v any) ([]any, bool) {
	arr, ok := v.([]any)
	if ok {
		return arr, true
	}
	rv := reflect.ValueOf(v)
	matched := !rv.IsValid() || (rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array) || rv.Type().Elem().Kind() == reflect.Uint8
	if matched {
		return nil, false
	}
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

func toTime(v any) (time.Time, error) {
	switch t := v.(type) {
	case time.Time:
		return t, nil
	case string:
		if !rfc3339Text(t) {
			return time.Time{}, errInvalidTimestamp
		}
		parsed, err := time.Parse(time.RFC3339Nano, t)
		if err != nil {
			return time.Time{}, errInvalidTimestamp
		}
		return parsed, nil
	}
	err := fmt.Errorf("expected a timestamp string, got %s", corebase.JSONKind(v))
	return time.Time{}, err
}

var errInvalidTimestamp = errors.New("invalid timestamp, expected RFC 3339")

// canonicalTimestamp reports s already in the canonical form
// (TimestampLayout): UTC with nine fractional digits, a year from 0001 and
// every field in its range, exactly the text timestampOf reads and
// FormatTimestamp writes back unchanged.
func canonicalTimestamp(s string) bool {
	const shape = "dddd-dd-ddTdd:dd:dd.dddddddddZ"
	if len(s) != len(shape) {
		return false
	}
	for i := range len(shape) {
		if shape[i] == 'd' && !corebase.IsDigit(s[i]) || shape[i] != 'd' && s[i] != shape[i] {
			return false
		}
	}
	year, month, day := digitsValue(s[0:4]), digitsValue(s[5:7]), digitsValue(s[8:10])
	if year < minTimestampYear || month < 1 || month > 12 || day < 1 {
		return false
	}
	n := daysIn(year, month)
	if day > n {
		return false
	}
	hour, minute, second := digitsValue(s[11:13]), digitsValue(s[14:16]), digitsValue(s[17:19])
	ok := hour <= 23 && minute <= 59 && second <= 59
	return ok
}

// daysIn is the number of days in month (1 to 12) of year in the
// proleptic Gregorian calendar time.Parse reads; time.Date would cost as
// much as the rest of canonicalTimestamp.
func daysIn(year, month int) int {
	switch month {
	case 4, 6, 9, 11:
		return 30
	case 2:
		if year%4 == 0 && (year%100 != 0 || year%400 == 0) {
			return 29
		}
		return 28
	}
	return 31
}

// digitsValue is the number s, ASCII decimal digits, spells.
func digitsValue(s string) int {
	n := 0
	for i := range len(s) {
		n = n*10 + int(s[i]-'0')
	}
	return n
}

// rfc3339Text reports s in RFC 3339's date-time form: YYYY-MM-DDTHH:MM:SS,
// a fraction of one to nine digits after a dot, then Z or an offset ±HH:MM
// within ±23:59. time.Parse, which checks each field's range after this,
// also takes a comma fraction, a one-digit hour, a tenth fractional digit it
// drops and an offset of +24:00 or with a minute of 60.
func rfc3339Text(s string) bool {
	const shape = "dddd-dd-ddTdd:dd:dd"
	if len(s) <= len(shape) {
		return false
	}
	for i := range len(shape) {
		if shape[i] == 'd' && !corebase.IsDigit(s[i]) || shape[i] != 'd' && s[i] != shape[i] {
			return false
		}
	}
	rest := s[len(shape):]
	if rest[0] == '.' {
		n := 1
		for n < len(rest) && corebase.IsDigit(rest[n]) {
			n++
		}
		if n == 1 || n > 10 {
			return false
		}
		rest = rest[n:]
	}
	if rest == "Z" {
		return true
	}
	ok := len(rest) == 6 && (rest[0] == '+' || rest[0] == '-') && rest[3] == ':' &&
		corebase.IsDigit(rest[1]) && corebase.IsDigit(rest[2]) && corebase.IsDigit(rest[4]) && corebase.IsDigit(rest[5]) &&
		rest[1:3] <= "23" && rest[4:6] <= "59"
	return ok
}

// text returns v as a string when it is one (including named string types),
// or when it marshals to text (uuid.UUID, netip.Addr, …), its pointer's
// MarshalText included (corebase.TextMarshalerOf): a value read from a row is a
// copy, which keeps no pointer method.
func text(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case json.Number: // a JSON number is not a string, whatever its Go kind
		return "", false
	}
	tm, ok := corebase.TextMarshalerOf(v)
	if ok {
		b, err := tm.MarshalText()
		if err != nil {
			return "", false
		}
		s := string(b)
		return s, true
	}
	rv := reflect.ValueOf(v)
	matched := rv.IsValid() && rv.Kind() == reflect.String
	if matched {
		rvString := rv.String()
		return rvString, true
	}
	return "", false
}

// boolean returns v as a bool when it is one, named bool types included, as
// text and nativeInt read named strings and integers.
func boolean(v any) (bool, bool) {
	b, ok := v.(bool)
	if ok {
		return b, true
	}
	rv := reflect.ValueOf(v)
	matched := rv.IsValid() && rv.Kind() == reflect.Bool
	if matched {
		b = rv.Bool()
		return b, true
	}
	return false, false
}

// normalizeInet is NormalizeScalar's core.FieldTypeInet: the canonical text
// of a rowtype.Inet, a netip.Addr or netip.Prefix, or a string.
func normalizeInet(v any) (string, error) {
	var inet rowtype.Inet
	var err error
	switch x := v.(type) {
	case rowtype.Inet:
		inet = x
	case netip.Addr:
		inet, err = rowtype.InetFromAddr(x)
	case netip.Prefix:
		inet, err = rowtype.InetFromPrefix(x)
	case string:
		inet, err = rowtype.ParseInet(x)
	default:
		err = fmt.Errorf("expected an inet string, got %s", corebase.JSONKind(v))
		return "", err
	}
	if err != nil {
		return "", err
	}
	text, err := inet.MarshalText()
	s := string(text)
	return s, err
}

// normalizeCIDR is NormalizeScalar's core.FieldTypeCIDR: the canonical text
// of a rowtype.CIDR, a netip.Prefix or a string.
func normalizeCIDR(v any) (string, error) {
	var cidr rowtype.CIDR
	var err error
	switch x := v.(type) {
	case rowtype.CIDR:
		cidr = x
	case netip.Prefix:
		cidr, err = rowtype.CIDRFromPrefix(x)
	case string:
		cidr, err = rowtype.ParseCIDR(x)
	default:
		err = fmt.Errorf("expected a cidr string, got %s", corebase.JSONKind(v))
		return "", err
	}
	if err != nil {
		return "", err
	}
	text, err := cidr.MarshalText()
	s := string(text)
	return s, err
}

// normalizeInterval is NormalizeScalar's core.FieldTypeInterval: the
// canonical text of a rowtype.Interval or of an ISO 8601 string.
func normalizeInterval(v any) (string, error) {
	switch iv := v.(type) {
	case rowtype.Interval:
		text, err := iv.MarshalText()
		interval := string(text)
		return interval, err
	case string:
		parsed, err := rowtype.ParseInterval(iv)
		if err != nil {
			return "", err
		}
		interval := parsed.String()
		return interval, nil
	}
	err := fmt.Errorf("expected an ISO 8601 duration string, got %s", corebase.JSONKind(v))
	return "", err
}

// normalizeLocalTime is NormalizeScalar's core.FieldTypeTime: the canonical
// text of a rowtype.LocalTime, a string, or a time.Time's wall clock
// (rowtype.LocalTimeOf), as pgx binds a time.Time to a TIME column and Scan
// reads one.
func normalizeLocalTime(v any) (string, error) {
	switch t := v.(type) {
	case rowtype.LocalTime:
		parsed, err := rowtype.ParseLocalTime(string(t))
		localTime := string(parsed)
		return localTime, err
	case string:
		parsed, err := rowtype.ParseLocalTime(t)
		localTime := string(parsed)
		return localTime, err
	case time.Time:
		parsed, err := rowtype.LocalTimeOf(t)
		localTime := string(parsed)
		return localTime, err
	}
	err := fmt.Errorf("expected a time of day string, got %s", corebase.JSONKind(v))
	return "", err
}

// normalizeMACAddr is NormalizeScalar's core.FieldTypeMACAddr: the
// canonical text of a rowtype.MACAddr, a six-octet net.HardwareAddr or a
// string.
func normalizeMACAddr(v any) (string, error) {
	switch m := v.(type) {
	case rowtype.MACAddr:
		parsed, err := rowtype.ParseMACAddr(string(m))
		macAddr := string(parsed)
		return macAddr, err
	case net.HardwareAddr:
		parsed, err := rowtype.ParseMACAddr(m.String())
		macAddr := string(parsed)
		return macAddr, err
	case string:
		parsed, err := rowtype.ParseMACAddr(m)
		macAddr := string(parsed)
		return macAddr, err
	}
	err := fmt.Errorf("expected a MAC address string, got %s", corebase.JSONKind(v))
	return "", err
}
