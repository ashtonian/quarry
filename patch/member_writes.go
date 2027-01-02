package patch

import (
	"slices"
)

// WriteKind is what a patch does at a path (MemberWrite).
type WriteKind string

const (
	// WriteValue writes Value whole, in place of what the path held.
	WriteValue WriteKind = "value"
	// WriteMerge merges Value, an object, into what the path holds
	// (RFC 7396): the members it names are written and the others kept.
	WriteMerge WriteKind = "merge"
	// WriteRemove leaves nothing at the path: a removal, a move from it, a
	// null written there, or a whole value written above it that lacks it.
	WriteRemove WriteKind = "remove"
	// WriteFrom writes the value the document holds at From when the patch
	// applies: a move or a copy, whose value the patch does not hold.
	WriteFrom WriteKind = "from"
	// WriteAddElements adds the elements of Value, a []any, to the array or
	// the relation at the path, which keeps those it has.
	WriteAddElements WriteKind = "add_elements"
	// WriteRemoveElements takes the elements of Value, a []any, out of the
	// relation at the path, which keeps its others.
	WriteRemoveElements WriteKind = "remove_elements"
)

// MemberWrite is one thing a patch writes to a member
// (ParsedPatch.WritesTo).
type MemberWrite struct {
	// Path is where the patch writes: the member asked about, or a path
	// below it, a write that changes part of the member.
	Path string
	Kind WriteKind
	// Value is what is written, as the operation holds it: nil for
	// WriteRemove and WriteFrom. It is a copy.
	Value any
	// From is the path a WriteFrom reads its value from; empty for any
	// other kind.
	From string
}

// WritesTo is what the patch writes to the member at path, a JSON Pointer,
// in the order the operations apply; nothing for a member it leaves as it
// is. It answers whichever operation writes the member: one at its path, one
// above it, whose value or merge holds the member or leaves it out, one
// below it, which changes part of it, and a move that takes its value away.
// A test writes nothing. Operations apply in order, so where several write
// the member at its own path, the last is what it is left with.
//
// It says what the patch writes, not what the row then holds: a write of the
// value the row has already is reported too.
func (p *ParsedPatch) WritesTo(path string) []MemberWrite {
	if p.row != nil {
		written := p.rowWritesTo(path)
		return written
	}
	var written []MemberWrite
	for _, op := range p.operations {
		written = append(written, op.WritesTo(path)...)
	}
	return written
}

// WritesTo is what the operation alone writes to the member at path
// (ParsedPatch.WritesTo), for a PatchValidator, which is given an operation
// at a time.
func (op *PatchOperation) WritesTo(path string) []MemberWrite {
	if op.From == "" && path != "" {
		written, asked := fieldToken(op.Path), fieldToken(path)
		if written != asked {
			return nil
		}
	}
	member := pointerTokens(path)
	var written []MemberWrite
	for _, w := range op.writes() {
		found, ok := op.memberWrite(w, member)
		if ok {
			written = append(written, found)
		}
	}
	return written
}

// memberWrite is what w, one of op's writes, writes to member, a pointer's
// tokens; false when it leaves the member as it is.
func (op *PatchOperation) memberWrite(w write, member []string) (MemberWrite, bool) {
	path := w.pointer()
	at := pointerTokens(path)
	if len(at) < len(member) {
		if !slices.Equal(at, member[:len(at)]) {
			return MemberWrite{}, false
		}
		found, ok := op.writeAbove(w, member, member[len(at):])
		return found, ok
	}
	if !slices.Equal(at[:len(member)], member) {
		return MemberWrite{}, false
	}
	if op.array != nil && len(at) > len(member) {
		// An add at an array's end is the append an array_append writes.
		appended := MemberWrite{Path: op.arrayPath(), Kind: WriteAddElements, Value: []any{copiedValue(op.element)}}
		return appended, true
	}
	found := MemberWrite{Path: path}
	switch w.kind {
	case writeClear:
		found.Kind = WriteRemove
	case writeCopy:
		found.Kind = WriteFrom
		found.From = op.From
	case writeMerge:
		found.Kind = WriteMerge
		found.Value = copiedValue(w.value)
	case writeElements:
		found.Kind = WriteAddElements
		if op.Op == PatchOpRemove {
			found.Kind = WriteRemoveElements
		}
		found.Value = copiedValue(w.value)
	default:
		found.Kind = WriteValue
		found.Value = copiedValue(w.value)
	}
	return found, true
}

// writeAbove is what w, written above member, writes to it, below being the
// member's tokens under w's path.
func (op *PatchOperation) writeAbove(w write, member, below []string) (MemberWrite, bool) {
	path := joinPointer(member)
	switch w.kind {
	case writeCopy:
		found := MemberWrite{Path: path, Kind: WriteFrom, From: op.From + joinPointer(below)}
		return found, true
	case writeElements:
		// An element is added or taken out whole, and those the array keeps
		// stay as they are.
		return MemberWrite{}, false
	case writeMerge:
		for _, named := range w.members() {
			token := named.token()
			if token == below[0] {
				found, ok := op.memberWrite(named, member)
				return found, ok
			}
		}
		return MemberWrite{}, false
	}
	value := w.value
	for _, token := range below {
		value = memberOf(value, token)
	}
	if value == nil {
		found := MemberWrite{Path: path, Kind: WriteRemove}
		return found, true
	}
	found := MemberWrite{Path: path, Kind: WriteValue, Value: copiedValue(value)}
	return found, true
}

// memberOf is the member or element of value, a document, that token names;
// nil for one it lacks.
func memberOf(value any, token string) any {
	for _, member := range documentMembers(value) {
		if member.token == token {
			return member.value
		}
	}
	return nil
}
