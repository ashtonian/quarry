package core

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/internal/corebase"
)

// Bounds are a field's inclusive value bounds, from its minlen, maxlen, min,
// max, numeric, minitems and maxitems tags. A length bound counts a string's
// characters: Unicode code points, as a CHAR(n) or VARCHAR(n) column and
// PostgreSQL's char_length count them. Of bytes it counts the bytes, as
// octet_length does, not the characters of their base64 text. A numeric bound
// is an exact decimal.
// Numeric is the digits a decimal's column holds, as its numeric(p,s) type.
// On an array field each length and numeric bound applies to every element,
// as enum does; minitems and maxitems count the elements, as PostgreSQL's
// cardinality does.
type Bounds struct {
	// MinLen and MaxLen are the fewest and most characters, or bytes of a
	// byte field; nil is unbounded.
	MinLen, MaxLen *int
	// Min and Max are the least and greatest number as canonical decimal
	// text (DecimalText); empty is unbounded.
	Min, Max string
	// Numeric is the column's precision and scale; nil is unbounded.
	Numeric *Numeric
	// MinItems and MaxItems are the fewest and most elements of an array;
	// nil is unbounded.
	MinItems, MaxItems *int
}

// Numeric is a numeric(Precision,Scale) column: it holds a whole number of
// 10^-Scale of at most Precision digits. A server rounds a value with more
// digits after the point to fit, without a word, so the bound refuses it. A
// negative scale rounds before the point, and one above the precision asks
// for zeros after it, as PostgreSQL's do.
type Numeric struct {
	Precision, Scale int
}

// String is n as its tag writes it: "12,2".
func (n Numeric) String() string {
	text := strconv.Itoa(n.Precision) + "," + strconv.Itoa(n.Scale)
	return text
}

// Clone returns a copy of b that shares no pointer with it.
func (b Bounds) Clone() Bounds {
	if b.Numeric != nil {
		b.Numeric = new(*b.Numeric)
	}
	b.MinLen, b.MaxLen = cloneInt(b.MinLen), cloneInt(b.MaxLen)
	b.MinItems, b.MaxItems = cloneInt(b.MinItems), cloneInt(b.MaxItems)
	return b
}

func cloneInt(p *int) *int {
	if p == nil {
		return nil
	}
	ptr := new(*p)
	return ptr
}

// IsZero reports bounds that bound nothing.
func (b Bounds) IsZero() bool {
	isZero := b.MinLen == nil && b.MaxLen == nil && b.Min == "" && b.Max == "" && b.Numeric == nil && !b.CountsItems()
	return isZero
}

// BoundsValues reports bounds on a value, or on each element of an array:
// a length, a number or its digits.
func (b Bounds) BoundsValues() bool {
	boundsValues := b.MinLen != nil || b.MaxLen != nil || b.Min != "" || b.Max != "" || b.Numeric != nil
	return boundsValues
}

// CountsItems reports bounds on an array's number of elements.
func (b Bounds) CountsItems() bool {
	countsItems := b.MinItems != nil || b.MaxItems != nil
	return countsItems
}

// Check refuses bounds a value of Go type t, held as info, cannot hold:
// length bounds belong to a string, bytes or an array of strings, min and max to
// an int, float or decimal or an array of them, a precision and scale to a
// decimal, and element counts to a
// list: an array, or a list of any other element encoding/json writes as a
// JSON array (writesArray), which a document column or member holds. A
// column's t is the type its value is, its pointers stripped and a
// nullable wrapper's value taken; a document member's is its own.
func (b Bounds) Check(info TypeInfo, t reflect.Type) error {
	elem := info.Type
	if elem == FieldTypeArray {
		elem = info.Elem
	}
	if (b.MinLen != nil || b.MaxLen != nil) && elem != FieldTypeString && elem != FieldTypeBytes {
		err := fmt.Errorf("minlen and maxlen bound strings, arrays of strings and bytes, not %s", describeType(info))
		return err
	}
	if (b.Min != "" || b.Max != "") && elem != FieldTypeInt && elem != FieldTypeFloat && elem != FieldTypeDecimal {
		err := fmt.Errorf("min and max bound numbers and arrays of numbers, not %s", describeType(info))
		return err
	}
	if b.Numeric != nil && info.Type != FieldTypeDecimal {
		err := fmt.Errorf("numeric bounds decimals, not %s", describeType(info))
		return err
	}
	list := info.Type == FieldTypeArray || writesArray(t)
	if b.CountsItems() && !list {
		err := fmt.Errorf("minitems and maxitems bound arrays, not %s", describeType(info))
		return err
	}
	return nil
}

// CheckMember is Check of a typed document's member of Go type t, held as
// its document holds it (DocumentTypeOf).
func (b Bounds) CheckMember(t reflect.Type) error {
	info := DocumentTypeOf(t)
	err := b.Check(info, t)
	return err
}

// writesArray reports whether encoding/json writes a value of t, behind any
// pointers, as a JSON array: a slice or an array, but []byte, which it
// writes as base64 text, and a type that writes its own JSON.
func writesArray(t reflect.Type) bool {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil {
		return false
	}
	kind := t.Kind()
	sequence := kind == reflect.Slice || kind == reflect.Array
	if !sequence {
		return false
	}
	elem := t.Elem().Kind()
	if elem == reflect.Uint8 {
		return false
	}
	writes := !MarshalsJSON(t)
	return writes
}

func describeType(info TypeInfo) string {
	if info.Type == FieldTypeArray && info.Elem != "" {
		s := fmt.Sprintf("an array of %s", info.Elem)
		return s
	}
	s := string(info.Type)
	return s
}

func readBounds(tag settings) (Bounds, error) {
	var b Bounds
	var err error
	b.MinLen, err = lengthTag(tag, ConstraintMinLen)
	if err != nil {
		return Bounds{}, err
	}
	b.MaxLen, err = lengthTag(tag, ConstraintMaxLen)
	if err != nil {
		return Bounds{}, err
	}
	if b.MinLen != nil && b.MaxLen != nil && *b.MinLen > *b.MaxLen {
		err = fmt.Errorf("minlen %d exceeds maxlen %d", *b.MinLen, *b.MaxLen)
		return Bounds{}, err
	}
	b.Min, err = numberTag(tag, ConstraintMin)
	if err != nil {
		return Bounds{}, err
	}
	b.Max, err = numberTag(tag, ConstraintMax)
	if err != nil {
		return Bounds{}, err
	}
	matched := b.Min != "" && b.Max != "" && CompareDecimalText(b.Min, b.Max) > 0
	if matched {
		err = fmt.Errorf("min %s exceeds max %s", b.Min, b.Max)
		return Bounds{}, err
	}
	b.Numeric, err = numericTag(tag)
	if err != nil {
		return Bounds{}, err
	}
	b.MinItems, err = lengthTag(tag, ConstraintMinItems)
	if err != nil {
		return Bounds{}, err
	}
	b.MaxItems, err = lengthTag(tag, ConstraintMaxItems)
	if err != nil {
		return Bounds{}, err
	}
	if b.MinItems != nil && b.MaxItems != nil && *b.MinItems > *b.MaxItems {
		err = fmt.Errorf("minitems %d exceeds maxitems %d", *b.MinItems, *b.MaxItems)
		return Bounds{}, err
	}
	return b, nil
}

func lengthTag(tag settings, name string) (*int, error) {
	text, ok := tag.Lookup(name)
	if !ok {
		return nil, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 0 {
		err = fmt.Errorf("%s %q is not a non-negative integer", name, text)
		return nil, err
	}
	p := &n
	return p, nil
}

// numericTag reads the numeric tag: "12,2", or "12" for no digits after the
// point, as numeric(12) declares.
func numericTag(tag settings) (*Numeric, error) {
	text, ok := tag.Lookup(ConstraintNumeric)
	if !ok {
		return nil, nil
	}
	precisionText, scaleText, scaled := strings.Cut(text, ",")
	if !scaled {
		scaleText = "0"
	}
	precision, precisionErr := strconv.Atoi(precisionText)
	scale, scaleErr := strconv.Atoi(scaleText)
	valid := precisionErr == nil && scaleErr == nil && precision >= 1 && precision <= MaxDecimalDigits &&
		scale >= -MaxDecimalDigits && scale <= MaxDecimalDigits
	if !valid {
		err := fmt.Errorf("%s %q is not a precision from 1 to %d and a scale from -%d to %d, such as \"12,2\"", ConstraintNumeric, text, MaxDecimalDigits, MaxDecimalDigits, MaxDecimalDigits)
		return nil, err
	}
	numeric := &Numeric{Precision: precision, Scale: scale}
	return numeric, nil
}

func numberTag(tag settings, name string) (string, error) {
	text, ok := tag.Lookup(name)
	if !ok {
		return "", nil
	}
	canonical, err := corebase.ParseDecimal(text)
	if err != nil {
		err = fmt.Errorf("%s: %w", name, err)
		return "", err
	}
	return canonical, nil
}
