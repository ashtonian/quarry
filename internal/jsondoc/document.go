package jsondoc

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
)

// Document is a JSON document read once, for a backend that reads its
// paths many times. It is public as quarry/filter's Document, an alias of
// this type, so its fields and methods are unexported.
//
// A Document is its JSON text and an index of the text's values: one
// fixed-size entry per value, free of pointers, so the garbage collector
// never scans a held document's values. An object's members are kept sorted
// by key, a duplicated key holding its last value as jsonb keeps it, so a
// path is read by binary search; an array's elements are a run of entries. A
// number is read when the document is: its canonical decimal text
// (core.DecimalText), which a path compares, facets and sorts by exactly,
// and the int64, uint64 or nearest float64 corevalue.CompareNumbers reads it
// as, which documents compare by (corevalue.JSONEqual). No read of a
// Document parses its text again.
//
// The zero Document is the JSON null document; a column that is SQL NULL is
// nil, not a Document.
type Document struct {
	// data is the JSON text, then the arena: what the entries read that the
	// text does not hold as it is — a string written with escapes or with
	// bytes that are not UTF-8, unescaped as encoding/json unescapes it; a
	// number's canonical decimal text where the number is written otherwise;
	// the span of a key longer than an entry holds.
	data  string
	nodes []Node
	// text is the length of the JSON text that starts data.
	text uint32
}

// NodeKind is a JSON value's kind.
type NodeKind uint8

const (
	nodeNull NodeKind = iota
	nodeFalse
	nodeTrue
	nodeNumber
	nodeString
	NodeArray
	nodeObject
)

// nodeFlags qualify an entry.
type nodeFlags uint8

const (
	// numberInt, numberUint and numberFloat say what a number's value holds:
	// an int64, a uint64 above math.MaxInt64, or the float64 nearest the
	// number, as corevalue.CompareNumbers reads it. A number with none of them
	// lies beyond float64's range, and equals no number.
	numberInt nodeFlags = 1 << iota
	numberUint
	numberFloat
	// numberDecimal marks a number whose span is its canonical decimal text,
	// a path's number member. Without it the number has more digits than a
	// decimal holds (core.MaxDecimalDigits), and its span is its own text.
	numberDecimal
	// keyLong marks a member whose key is longer than keyLen holds: keyAt is
	// then the arena offset of the key's span, its offset and length as two
	// little-endian uint32s.
	keyLong
)

// Node is one JSON value of a Document. Kind, At and N are exported for the
// evaluator, which reads an array's entries from them (Entry); no exported
// field or method of Document returns a Node.
type Node struct {
	Kind  NodeKind
	flags nodeFlags
	// keyLen and keyAt are an object member's key, data[keyAt:keyAt+keyLen].
	keyLen uint16
	keyAt  uint32
	// At and N are a string's unescaped text, data[At:At+N], a number's
	// canonical decimal text (or its own text), or a container's entries,
	// nodes[At:At+N].
	At, N uint32
	// value is a number's value, as its flags say, or a container's JSON
	// text: a span, its offset in the high 32 bits and its length in the
	// low.
	value uint64
}

// number is a number entry's value as corevalue.CompareNumbers reads it, nil
// for a number beyond float64's range.
func (n *Node) number() any {
	switch {
	case n.flags&numberInt != 0:
		number := int64(n.value)
		return number
	case n.flags&numberUint != 0:
		return n.value
	case n.flags&numberFloat != 0:
		number := math.Float64frombits(n.value)
		return number
	}
	return nil
}

// jsonText is the JSON text the Document was read from.
func (d *Document) jsonText() string {
	text := d.data[:d.text]
	return text
}

// Entry is the document's entry i; ok is false for a nil or JSON null
// Document, which has none.
func Entry(d *Document, i uint32) (*Node, bool) {
	if d == nil || len(d.nodes) == 0 {
		return nil, false
	}
	p := &d.nodes[i]
	return p, true
}

// Top is the entry of the document's value, the first. A Document of no
// entries is the JSON null document, and a nil Document, SQL NULL, has
// none, so every read of its top finds none.
func Top(d *Document) uint32 { return 0 }

// kindAt is entry i's kind; a Document of no entries is JSON null.
func (d *Document) kindAt(i uint32) NodeKind {
	n, ok := Entry(d, i)
	if !ok {
		return nodeNull
	}
	return n.Kind
}

// str is a string entry's unescaped text, or a number entry's decimal text.
func (d *Document) str(n *Node) string {
	str := d.data[n.At : n.At+n.N]
	return str
}

// key is a member entry's key.
func (d *Document) key(n *Node) string {
	if n.flags&keyLong == 0 {
		key := d.data[n.keyAt : n.keyAt+uint32(n.keyLen)]
		return key
	}
	at, length := uint32At(d.data, n.keyAt), uint32At(d.data, n.keyAt+4)
	key := d.data[at : at+length]
	return key
}

// uint32At reads the little-endian uint32 at s[at:at+4].
func uint32At(s string, at uint32) uint32 {
	n := uint32(s[at]) | uint32(s[at+1])<<8 | uint32(s[at+2])<<16 | uint32(s[at+3])<<24
	return n
}

// raw is a container entry's JSON text, or an interval element's key.
func (d *Document) raw(n *Node) string {
	at, length := uint32(n.value>>32), uint32(n.value)
	raw := d.data[at : at+length]
	return raw
}

// member is the entry of obj's member key, a binary search of its sorted
// members; ok is false when obj is no object or has no such member.
func (d *Document) member(obj uint32, key string) (uint32, bool) {
	n, ok := Entry(d, obj)
	if !ok || n.Kind != nodeObject {
		return 0, false
	}
	members := d.nodes[n.At : n.At+n.N]
	i, found := slices.BinarySearchFunc(members, key, func(m Node, key string) int {
		cmp := strings.Compare(d.key(&m), key)
		return cmp
	})
	count := n.At + uint32(i)
	return count, found
}

// Path is the entry at segs below the document's root; ok is false when a
// segment is missing or crosses a value that is no object.
func Path(d *Document, segs []string) (uint32, bool) {
	pathFrom, dPathFrom := PathFrom(d, Top(d), segs)
	return pathFrom, dPathFrom
}

// PathFrom is the entry at segs below entry at, as path finds one below
// the root: a JSON array document's element reads its members from its own
// entry.
func PathFrom(d *Document, at uint32, segs []string) (uint32, bool) {
	for _, seg := range segs {
		next, ok := d.member(at, seg)
		if !ok {
			return 0, false
		}
		at = next
	}
	ok := len(d.nodes) > 0
	return at, ok
}

// decoded is entry i decoded to generic JSON as decodeJSON decodes text —
// a map[string]any, []any, string, bool, nil or json.Number — read from
// the entry's own text where it is a container, so it decodes as the text
// does. A number below the root reads as its canonical decimal text. It
// builds the tree each call, for a reader that needs one off a hot path.
func (d *Document) decoded(i uint32) (any, error) {
	n, ok := Entry(d, i)
	if !ok {
		return nil, nil
	}
	if i == 0 {
		decoded, err := decodeJSON(d.jsonText())
		return decoded, err
	}
	switch n.Kind {
	case nodeFalse:
		return false, nil
	case nodeTrue:
		return true, nil
	case nodeNumber:
		decoded := json.Number(d.str(n))
		return decoded, nil
	case nodeString:
		decoded := d.str(n)
		return decoded, nil
	case NodeArray, nodeObject:
		decoded, err := decodeJSON(d.raw(n))
		return decoded, err
	}
	return nil, nil
}

// HoldsDocument reports v is a Document or a *Document.
func HoldsDocument(v any) bool {
	switch v.(type) {
	case Document, *Document:
		return true
	}
	return false
}

// AsDocument is v as a *Document, ok false when v holds none. A nil
// *Document is ok, the SQL NULL document.
func AsDocument(v any) (*Document, bool) {
	switch d := v.(type) {
	case *Document:
		return d, true
	case Document:
		document := &d
		return document, true
	}
	return nil, false
}
