package coretext

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"math"
	"slices"
	"strconv"
	"sync"
	"unicode/utf8"
)

// An encoder kept between documents holds at most these many bytes of text
// and names; a larger document's is left to the collector.
const (
	maxPooledText  = 1 << 20
	maxPooledNames = 1 << 12
)

//nolint:gochecknoglobals // scratch encoders reused across documents, as encoding/json pools its own; no document sees another's state
var documentEncoders = sync.Pool{New: func() any {
	e := new(documentEncoder)
	return e
}}

// documentEncoder writes a decoded JSON document, maps and lists of text,
// booleans and numbers, as the bytes encoding/json writes, without copying
// each value to the heap for reflection to address. SQLite compares stored
// text, so the two have to agree byte for byte.
//
// Its methods report false for what they leave to encoding/json: a value
// encoding/json refuses, whose error is then its own, and a document nested
// deeper than limit, as one that holds itself is. What was written by then is
// no document.
type documentEncoder struct {
	text []byte
	// names are the sorted member names of the objects being written, the
	// innermost object's last.
	names []string
	// limit is the most arrays and objects one value of the document stands in.
	limit int
	// strict leaves text that is not valid UTF-8 to encoding/json, where
	// the encoder otherwise writes U+FFFD in its place.
	strict bool
}

// newDocumentEncoder is an encoder of one document nested at most limit deep,
// for its caller to release.
func newDocumentEncoder(limit int, strict bool) *documentEncoder {
	e, _ := documentEncoders.Get().(*documentEncoder)
	e.limit = limit
	e.strict = strict
	return e
}

func (e *documentEncoder) release() {
	if cap(e.text) > maxPooledText || cap(e.names) > maxPooledNames {
		return
	}
	clear(e.names)
	e.names = e.names[:0]
	e.text = e.text[:0]
	documentEncoders.Put(e)
}

// document writes v. A v of a Go type no decoded document holds is left to
// encoding/json.
func (e *documentEncoder) document(v any) bool {
	ok := e.value(v, 0)
	return ok
}

// value writes v, which depth arrays and objects enclose.
func (e *documentEncoder) value(v any, depth int) bool {
	switch v := v.(type) {
	case nil:
		e.text = append(e.text, "null"...)
	case bool:
		e.text = strconv.AppendBool(e.text, v)
	case string:
		ok := e.str(v)
		return ok
	case json.Number:
		ok := e.number(v)
		return ok
	case int64:
		e.text = strconv.AppendInt(e.text, v, 10)
	case uint64:
		e.text = strconv.AppendUint(e.text, v, 10)
	case float64:
		ok := e.float(v)
		return ok
	case map[string]any:
		ok := e.object(v, depth)
		return ok
	case []any:
		ok := e.array(v, depth)
		return ok
	default:
		ok := e.goValue(v, depth)
		return ok
	}
	return true
}

func (e *documentEncoder) object(members map[string]any, depth int) bool {
	if members == nil {
		e.text = append(e.text, "null"...)
		return true
	}
	if depth == e.limit {
		return false
	}
	first := len(e.names)
	for name := range members {
		e.names = append(e.names, name)
	}
	end := len(e.names)
	slices.Sort(e.names[first:end])
	e.text = append(e.text, '{')
	for i := first; i < end; i++ {
		if i > first {
			e.text = append(e.text, ',')
		}
		name := e.names[i]
		if !e.str(name) {
			return false
		}
		e.text = append(e.text, ':')
		if !e.value(members[name], depth+1) {
			return false
		}
	}
	e.text = append(e.text, '}')
	clear(e.names[first:end])
	e.names = e.names[:first]
	return true
}

func (e *documentEncoder) array(elements []any, depth int) bool {
	if elements == nil {
		e.text = append(e.text, "null"...)
		return true
	}
	if depth == e.limit {
		return false
	}
	e.text = append(e.text, '[')
	for i, element := range elements {
		if i > 0 {
			e.text = append(e.text, ',')
		}
		if !e.value(element, depth+1) {
			return false
		}
	}
	e.text = append(e.text, ']')
	return true
}

// goValue writes v, of a Go type no decoded document holds, as encoding/json
// writes it. A v that is the whole value is left to encoding/json, whose text
// then needs no copy.
func (e *documentEncoder) goValue(v any, depth int) bool {
	if depth == 0 {
		return false
	}
	start := len(e.text)
	err := jsonv2.MarshalWrite(e, Addressed(v), json.DefaultOptionsV1(), jsontext.AllowInvalidUTF8(!e.strict))
	if err != nil {
		return false
	}
	ok := nestedWithin(e.text[start:], e.limit-depth)
	return ok
}

// Write takes what encoding/json writes of a Go value.
func (e *documentEncoder) Write(text []byte) (int, error) {
	e.text = append(e.text, text...)
	written := len(text)
	return written, nil
}

func (e *documentEncoder) number(n json.Number) bool {
	if n == "" {
		e.text = append(e.text, '0')
		return true
	}
	_, ok := ScanNumber(string(n))
	if !ok {
		return false
	}
	e.text = append(e.text, n...)
	return true
}

// float writes f, a number JSON has (AppendFloat).
func (e *documentEncoder) float(f float64) bool {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return false
	}
	e.text = AppendFloat(e.text, f, 64)
	return true
}

// AppendFloat appends f, a finite float of bits bits, to text as encoding/json
// and ECMAScript write one: the shortest digits that read back as f, with an
// exponent only below 1e-6 and from 1e21.
func AppendFloat(text []byte, f float64, bits int) []byte {
	magnitude := math.Abs(f)
	fixed := magnitude == 0 || magnitude >= 1e-6 && magnitude < 1e21
	if bits == 32 {
		fixed = magnitude == 0 || float32(magnitude) >= 1e-6 && float32(magnitude) < 1e21
	}
	if fixed {
		text = strconv.AppendFloat(text, f, 'f', -1, bits)
		return text
	}
	text = strconv.AppendFloat(text, f, 'e', -1, bits)
	// strconv pads an exponent to two digits, which only a negative one
	// here can need: e-07 is e-7.
	n := len(text)
	if text[n-3] == '-' && text[n-2] == '0' {
		text[n-2] = text[n-1]
		text = text[:n-1]
	}
	return text
}

// str writes s with the characters escaped that JSON escapes, and those
// encoding/json escapes besides: <, > and &, for HTML, and U+2028 and U+2029,
// for JavaScript.
func (e *documentEncoder) str(s string) bool {
	text := e.text
	text = append(text, '"')
	written := 0
	for at := 0; at < len(s); {
		c := s[at]
		if c < utf8.RuneSelf {
			if escapedASCII[c] {
				text = append(text, s[written:at]...)
				text = appendEscaped(text, c)
				written = at + 1
			}
			at++
			continue
		}
		char, size := utf8.DecodeRuneInString(s[at:])
		switch {
		case char == utf8.RuneError && size == 1:
			if e.strict {
				return false
			}
			text = append(text, s[written:at]...)
			text = append(text, "\uFFFD"...)
			written = at + size
		case char == '\u2028', char == '\u2029':
			text = append(text, s[written:at]...)
			text = append(text, `\u202`...)
			text = append(text, hexDigits[char&0xf])
			written = at + size
		}
		at += size
	}
	text = append(text, s[written:]...)
	text = append(text, '"')
	e.text = text
	return true
}

const hexDigits = "0123456789abcdef"

// escapedASCII are the characters below U+0080 str escapes.
//
//nolint:gochecknoglobals // a constant table, which Go has no constant form of
var escapedASCII = func() (escaped [utf8.RuneSelf]bool) {
	for c := range escaped {
		escaped[c] = c < ' ' || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&'
	}
	return escaped
}()

// appendEscaped appends the escape of c, one of escapedASCII.
func appendEscaped(text []byte, c byte) []byte {
	switch c {
	case '"', '\\':
		text = append(text, '\\', c)
	case '\b':
		text = append(text, `\b`...)
	case '\f':
		text = append(text, `\f`...)
	case '\n':
		text = append(text, `\n`...)
	case '\r':
		text = append(text, `\r`...)
	case '\t':
		text = append(text, `\t`...)
	default:
		text = append(text, `\u00`...)
		text = append(text, hexDigits[c>>4], hexDigits[c&0xf])
	}
	return text
}

// nestedWithin reports whether text, valid JSON, nests at most limit arrays
// and objects deep.
func nestedWithin(text []byte, limit int) bool {
	// Each level is at least its two brackets.
	if len(text)/2 <= limit {
		return true
	}
	depth := 0
	inString := false
	escaped := false
	for _, c := range text {
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '[', '{':
			depth++
			if depth > limit {
				return false
			}
		case ']', '}':
			depth--
		}
	}
	return true
}
