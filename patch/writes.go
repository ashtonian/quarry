package patch

import (
	"slices"
	"strconv"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/corebase"
)

// writeKind is how an operation writes a path.
type writeKind uint8

const (
	// writeSet replaces the path whole with a value known at parse.
	writeSet writeKind = iota
	// writeCopy replaces the path whole with a value read from the document
	// when the patch applies (move and copy destinations).
	writeCopy
	// writeClear removes the path, or sets it to null, whole.
	writeClear
	// writeElements writes each value of a list as an element of the array at
	// the path (array_append, a relation's add and remove), leaving the
	// array's other elements as they are.
	writeElements
	// writeMerge merges an object into the path (RFC 7396): the members it
	// names are written, the others are untouched.
	writeMerge
)

// write is one path an operation writes.
type write struct {
	path string
	// below is where a member a merge writes stands below path; nil for the
	// write at an operation's own path or source.
	below *valuePath
	value any
	kind  writeKind
	// schema is the path's schema when the write is at an operation's own
	// path or source; nil below them, inside a document.
	schema *PathSchema
	// replaced are the objects of a merge's value written whole, each by its
	// members' names below the path (PatchOperation.replaced).
	replaced [][]string
}

// writes enumerates what op writes, as policy and the audit list read it: an
// operation writes more than its path (a whole value writes every member
// below it, a merge the members it names, a move its source) and nothing but
// what it carries (a remove writes null whatever value a client attached).
// A test writes nothing. A merge's members are expanded by members.
func (op *PatchOperation) writes() []write {
	writes := op.appendWrites(nil)
	return writes
}

// appendWrites is writes with op's appended.
func (op *PatchOperation) appendWrites(writes []write) []write {
	at := write{path: op.Path, schema: op.Schema}
	switch {
	case op.Op == PatchOpTest:
		return writes
	case op.Merge:
		at.kind, at.value, at.replaced = writeMerge, op.Value, op.replaced
	case op.Op == PatchOpMove:
		writes = append(writes, write{path: op.From, kind: writeClear, schema: op.fromSchema})
		at.kind = writeCopy
	case op.Op == PatchOpCopy:
		at.kind = writeCopy
	case op.Op == PatchOpArrayAppend:
		at.kind, at.value = writeElements, []any{op.Value}
	case op.Schema != nil && op.Schema.Relation != nil && op.Op != PatchOpReplace && op.Value != nil:
		// A membership add or remove names elements of the set.
		values, _ := corevalue.AnySlice(op.Value)
		at.kind, at.value = writeElements, values
	case op.Op == PatchOpRemove || op.Value == nil:
		at.kind = writeClear
	default:
		at.kind, at.value = writeSet, op.Value
	}
	writes = append(writes, at)
	return writes
}

// reads are the paths op reads from the document: a move's or copy's
// source, and the path a test compares.
func (op *PatchOperation) reads() []string {
	switch op.Op {
	case PatchOpMove, PatchOpCopy:
		reads := []string{op.From}
		return reads
	case PatchOpTest:
		reads := []string{op.Path}
		return reads
	}
	return nil
}

// pointer is the path w writes.
func (w write) pointer() string {
	pointer := w.path + w.below.pointer()
	return pointer
}

// token is the escaped token of the member w, one of a merge's members,
// writes.
func (w write) token() string {
	token := core.EscapePointerToken(w.below.token)
	return token
}

// members expands a merge write into the writes of the members its object
// names: an object member merges in turn, but for one written whole
// (write.replaced), null clears, any other value replaces whole. Members
// are in name order.
func (w write) members() []write {
	obj, _ := w.value.(map[string]any)
	out := make([]write, 0, len(obj))
	for _, name := range corebase.SortedKeys(obj) {
		member := write{path: w.path, below: w.below.member(name), value: obj[name]}
		switch obj[name].(type) {
		case nil:
			member.kind = writeClear
		case map[string]any:
			member.kind = writeMerge
			for _, below := range w.replaced {
				switch {
				case below[0] != name:
				case len(below) == 1:
					member.kind = writeSet
				default:
					member.replaced = append(member.replaced, below[1:])
				}
			}
		default:
			member.kind = writeSet
		}
		out = append(out, member)
	}
	return out
}

// affectedPaths are the paths parsed's operations write, sorted and once
// each: a move's source included, a test's path not.
func affectedPaths(ops []*PatchOperation) []string {
	paths := make([]string, 0, len(ops))
	var writes []write
	for _, op := range ops {
		writes = op.appendWrites(writes[:0])
		for _, w := range writes {
			paths = append(paths, w.path)
		}
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	return paths
}

// absentMembers hands each the paths below base that rest, a pattern's tokens
// still to match, names by literal tokens alone and that value, written whole
// at base, does not hold: a whole write leaves them null. A member under a
// wildcard names no path while it is absent, and neither does an array index.
func absentMembers(rest []string, base judgedPath, value any, each func(judgedPath) error) error {
	if len(rest) == 0 {
		return nil
	}
	children := documentMembers(value)
	switch rest[0] {
	case wildcardAny:
		err := absentMembers(rest[1:], base, value, each)
		if err != nil {
			return err
		}
		for _, c := range children {
			err = absentMembers(rest, base.member(c.token), c.value, each)
			if err != nil {
				return err
			}
		}
		return nil
	case wildcardOne:
		for _, c := range children {
			err := absentMembers(rest[1:], base.member(c.token), c.value, each)
			if err != nil {
				return err
			}
		}
		return nil
	}
	for _, c := range children {
		if c.token == rest[0] {
			err := absentMembers(rest[1:], base.member(c.token), c.value, each)
			return err
		}
	}
	_, array := asDocument(value).([]any)
	if array || slices.ContainsFunc(rest, isWildcardToken) {
		return nil
	}
	absent := base
	for _, token := range rest {
		absent = absent.member(token)
	}
	err := each(absent)
	return err
}

// docMember is one member or element of a document value, by its escaped
// reference token.
type docMember struct {
	token string
	value any
}

// documentMembers are a document value's members, in name order, or its
// elements; none for a scalar.
func documentMembers(value any) []docMember {
	switch v := asDocument(value).(type) {
	case map[string]any:
		out := make([]docMember, 0, len(v))
		for _, name := range corebase.SortedKeys(v) {
			out = append(out, docMember{core.EscapePointerToken(name), v[name]})
		}
		return out
	case []any:
		out := make([]docMember, len(v))
		for i, e := range v {
			out[i] = docMember{strconv.Itoa(i), e}
		}
		return out
	}
	return nil
}

// judgedPath is a path a policy judges, in a walk of what a write holds: where
// it stands, which is text only for a path refused, and how far the policy's
// patterns and the schema's keys have matched it.
type judgedPath struct {
	path string
	// below are the escaped tokens below path.
	below    *valuePath
	patterns patternWalk
	keys     patternWalk
}

// text is p as a JSON Pointer.
func (p judgedPath) text() string {
	text := p.path + joinPointer(p.below.tokens())
	return text
}

// member is the path of p's member an escaped token names.
func (p judgedPath) member(token string) judgedPath {
	member := judgedPath{path: p.path, below: p.below.member(token), patterns: p.patterns.step(token), keys: p.keys.step(token)}
	return member
}
