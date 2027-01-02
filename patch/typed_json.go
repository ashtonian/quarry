package patch

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/exactjson"
	"github.com/ashtonian/quarry/internal/jsonkeys"
	"github.com/ashtonian/quarry/quarryerr"
)

// checkJSONMembers rejects what a decode of data, a value encoded as JSON,
// into t would silently lose: a member t declares none for, inside typed
// maps, arrays and embedded structs too, and the elements of an array of
// another length than its type's, which the decode cuts or fills. A type
// with its own UnmarshalJSON owns what it reads. The refusal is an
// unfitError, of each value t does not take.
func checkJSONMembers(t reflect.Type, data []byte) error {
	err := decodeStrict(data, reflect.New(t).Interface())
	if err != nil {
		unfit := newUnfitError(t, data, err)
		return unfit
	}
	if !holdsFixedArray(t) {
		return nil
	}
	document, err := exactjson.Document(data)
	if err != nil {
		return err
	}
	err = checkArrayLengths(t, document)
	return err
}

// memberError is the failure of an operation that would leave a member of a
// typed document as the document's type never writes it: missing, where the
// type always writes it, or empty, where the type leaves it out. The
// operation itself can be carried out, and what it leaves decodes into the
// type, so the row can be judged; SQL would store that document as it is.
type memberError struct {
	// below is where the member stands below the operation's path, nil for
	// the member the operation names.
	below *valuePath
	// container marks the fixed-size array holding the member the
	// operation names instead, whose length the operation would change.
	container bool
	// named is where the member stands below its field's document, by which
	// the error's text names it (memberPhrase), after lead and before reason;
	// nil where reason says all of it.
	named  *valuePath
	lead   string
	reason string
}

func (e *memberError) Error() string {
	if e.named == nil {
		return e.reason
	}
	text := e.lead + memberPhrase(e.named.tokens()) + e.reason
	return text
}

// pointer is the member's JSON Pointer, for an operation on path.
func (e *memberError) pointer(path string) string {
	if !e.container {
		member := path + e.below.pointer()
		return member
	}
	tokens, err := core.ParsePointer(path)
	if err != nil || len(tokens) == 0 {
		return path
	}
	holder := core.FormatPointer(tokens[:len(tokens)-1]...)
	return holder
}

// newMemberError is the failure, for reason, of member name of the object
// being merged.
func newMemberError(name, format string, args ...any) *memberError {
	failure := &memberError{below: pathOf(name), reason: fmt.Sprintf(format, args...)}
	return failure
}

// membersOf are members, those of the value the document holds as key, as
// members of the object around it. Each one's text names it already, where
// it stands below its field's document.
func membersOf(key string, members []*memberError) []*memberError {
	holder := pathOf(key)
	around := make([]*memberError, len(members))
	for i, member := range members {
		moved := *member
		moved.below = holder.join(member.below)
		around[i] = &moved
	}
	return around
}

// memberPhrase names the member at at, its pointer's tokens below its
// field's document, in a message: by its name, and by that pointer where
// it is nested below another member. A whole write, a merge and a JSON
// Patch operation name a member alike, however deep each reached.
func memberPhrase(at []string) string {
	name := fmt.Sprintf("member %q", at[len(at)-1])
	if len(at) == 1 {
		return name
	}
	phrase := name + " at " + core.FormatPointer(at...)
	return phrase
}

// normalizeMergeValue is the merge of v normalized (typedMerge.object)
// where ps declares a document's type and v merges into it, with the
// objects below the field it writes whole; else normalizeOpValue's value. An
// object for a column that holds the text its type writes is refused
// (mergeIntoWrittenText).
func normalizeMergeValue(ps *PathSchema, op PatchOp, v any) (any, mergeWholes, []*memberError, error) {
	obj, object := v.(map[string]any)
	if !object || ps.GoType == nil || ps.Relation != nil {
		mergeValue, members, err := normalizeOpValue(ps, op, v, 1, operationPatch)
		return mergeValue, mergeWholes{}, members, err
	}
	err := mergeIntoWrittenText(ps)
	if err != nil {
		return nil, mergeWholes{}, nil, err
	}
	t := ps.GoType
	if mergeWritesWhole(ps) {
		// A column that holds no object takes the merged object whole
		// (mergedWhole), so the merge reaches only a stored document, even
		// of a nullable type.
		t = derefType(t)
	}
	merge := &typedMerge{declared: ps.SQLType.IsJSON()}
	mergeValue, members, err := merge.object(t, obj, true, nil)
	// Token order puts an object before the objects below it.
	slices.SortFunc(merge.wholes.absent, func(a, b absentObject) int {
		order := slices.Compare(a.member, b.member)
		return order
	})
	return mergeValue, merge.wholes, members, err
}

// writesItself reports whether ps is a document column that holds the text
// its type's driver.Valuer writes (core.TypeInfo.WritesItself): a struct,
// a map or a list of documents in a column not declared JSON. That text
// need not be JSON, so the database can neither merge into it nor reach a
// member or an element of it. A list of scalars, whose elements a SQL
// update reaches only by appending, is left to the update's composition,
// where the catalog says whether its column is a native array holding them
// (appendToWrittenText); a path with no column is applied in Go, where the
// type is what encoding/json writes.
func writesItself(ps *PathSchema) bool {
	document := ps.DataType == core.FieldTypeObject || ps.DataType == core.FieldTypeJSON
	if !document || ps.SQLColumn == "" || ps.GoType == nil || ps.Relation != nil {
		return false
	}
	writes := ps.column.WritesItself()
	return writes
}

// errWrittenText is why the database cannot reach inside a field whose
// column holds the text its type writes, as a request's refusal says it:
// with no column, which is the server author's to read.
var errWrittenText = errors.New("the field is stored as the text its value writes for itself, which need not be JSON, so the database cannot reach inside it; write the field whole")

// mergeIntoWrittenText refuses a merge patch's object for the column ps
// where it holds the text its struct or map type writes (writesItself). An
// object merges into no list, declared JSON or not, which the merge itself
// reports.
func mergeIntoWrittenText(ps *PathSchema) error {
	if !writesItself(ps) {
		return nil
	}
	kind := derefType(ps.GoType).Kind()
	if kind != reflect.Struct && kind != reflect.Map {
		return nil
	}
	return errWrittenText
}

// wholeWrites are the columns, by member name, that the operations of a patch so
// far write whole. An operation below one of them folds into the value
// written, in Go, rather than reaching what the column stores
// (folder.document).
type wholeWrites map[string]bool

// note records op, an operation the parse took, where it writes its column
// whole: a replace, an add, a remove, a move or a copy of the column
// itself.
func (w wholeWrites) note(op *PatchOperation) {
	if len(op.tokens) != 1 {
		return
	}
	switch op.Op {
	case PatchOpReplace, PatchOpAdd, PatchOpRemove, PatchOpMove, PatchOpCopy:
		w[op.tokens[0]] = true
	}
}

// belowText refuses an operation on the path of tokens that reaches below
// the column the first one names, a member or an element of it, where that column holds
// the text its type writes (writesItself) and no earlier operation of the
// patch writes it whole.
func (w wholeWrites) belowText(schema *PatchSchema, tokens []string) error {
	if len(tokens) < 2 || w[tokens[0]] {
		return nil
	}
	column, ok := schema.pathSet().resolve(core.FormatPointer(tokens[0]))
	if !ok || !writesItself(column) {
		return nil
	}
	return errWrittenText
}

// mergeWritesWhole reports whether a merge patch's object into the field ps
// writes the merged object whole where the column holds no object to merge
// into, such as NULL (mergedWhole): a struct document, which its type writes
// with every member, that encoding/json decodes (no core.CustomJSON) and
// that writes no text of its own (no driver.Valuer). A map's merge into {}
// is the object its type writes, each new entry supplied whole, and an
// untyped document takes the merge into {}, as RFC 7396 merges into a
// target that is no object.
func mergeWritesWhole(ps *PathSchema) bool {
	if ps.GoType == nil || ps.Relation != nil {
		return false
	}
	t := derefType(ps.GoType)
	kind := t.Kind()
	if kind != reflect.Struct || core.CustomJSON(t) {
		return false
	}
	info := core.TypeOf(t)
	writes := !info.Valuer
	return writes
}

// mergedWhole is merge, a merge patch's object into the field ps as sent,
// merged into no document and written whole as its type writes it, with a
// patch's defaults: what the merge stores where the column holds no
// object. The failures are why that whole write is refused: a member it
// leaves without a value a patch needs (resolveDocument), and a member
// constraint it breaks (memberViolations).
func mergedWhole(ps *PathSchema, merge any) (any, []stepFailure, error) {
	document, err := mergedIntoNothing(ps.GoType, merge)
	if err != nil {
		return nil, nil, err
	}
	whole, members, err := normalizeOpValue(ps, PatchOpReplace, document, 1, operationPatch)
	if err != nil {
		return nil, nil, err
	}
	var failures []stepFailure
	for _, member := range members {
		failures = append(failures, invalidValue(member)...)
	}
	failures = append(failures, memberViolations(ps, whole)...)
	return whole, failures, nil
}

// typedMerge normalizes a merge patch's object into a typed document
// (object), declared JSON or not, and gathers the objects below the field
// that it writes whole.
type typedMerge struct {
	declared bool
	wholes   mergeWholes
}

// mergeWholes are the objects below its field that a merge patch's object
// writes whole.
type mergeWholes struct {
	// absent are those written where the stored document holds none,
	// outermost first.
	absent []absentObject
	// replaced are those written whatever the document holds
	// (PatchOperation.replaced).
	replaced [][]string
}

// replaces gathers the member at at, which the merge writes whole as
// written, its normalized value: an object would merge into the one the
// document holds, and any other value replaces it as it is.
func (m *typedMerge) replaces(at []string, written any) {
	_, object := written.(map[string]any)
	if object {
		m.wholes.replaced = append(m.wholes.replaced, slices.Clone(at))
	}
}

// codesItself reports a type that codes itself as JSON (core.CustomJSON)
// and declares what its document is, as json.RawMessage does not. What its
// members mean is its own business, so an object a merge patch sends for
// one replaces the value whole, and its own decoder judges it, null members
// included.
func codesItself(t reflect.Type) bool {
	t = derefType(t)
	codes := t != nil && !untypedDocument(t) && core.CustomJSON(t)
	return codes
}

// mergedIntoNothing is merge, a merge patch's value for a document of type
// t, merged into no document, as a decoded document: without the members it
// deletes, but for those within a value it writes whole.
func mergedIntoNothing(t reflect.Type, merge any) (any, error) {
	obj, object := merge.(map[string]any)
	if !object || codesItself(t) {
		whole, err := documentValue(merge)
		return whole, err
	}
	out := make(map[string]any, len(obj))
	for name, value := range obj {
		deleted := jsonNil(reflect.ValueOf(value))
		if deleted {
			continue
		}
		member, err := mergedIntoNothing(memberType(t, name), value)
		if err != nil {
			return nil, err
		}
		out[name] = member
	}
	return out, nil
}

// absentObject is a struct a merge patch's object merges into below its
// field that the stored document may not hold: a pointer's target, a map's
// entry, or a member its type leaves out when empty. Where the document
// holds no object there, the merge writes the object whole, as a whole
// write with a patch's rules writes it, as it writes the field itself where
// the column holds no document (mergedWhole). A merge into one the document
// holds merges into it.
type absentObject struct {
	// member is the object's pointer's tokens below the field, a map's
	// keys as the document holds them.
	member []string
	// whole is the merge's object there merged into nothing and written
	// whole as its type writes it, with a patch's defaults, as a decoded
	// JSON document.
	whole any
	// failures are why that whole write is refused, each below the field:
	// a member it leaves without a value a patch needs, then a member
	// constraint it breaks.
	failures []stepFailure
	// forbidden is the policy's refusal of that whole write
	// (policyJudge.refuseWholes), where no failure refuses it.
	forbidden *quarryerr.Error
}

// refusal is the error of the merge op of path where the document holds no
// object at a.member, whose whole write a.failures or the policy refuse:
// the parse cannot tell whether the row will, so the update that meets one
// fails (Precondition.Err). nil where nothing refuses it.
func (a absentObject) refusal(op PatchOp, path string) *quarryerr.Error {
	if len(a.failures) == 0 {
		return a.forbidden
	}
	failure := a.failures[0]
	failure.cause = fmt.Errorf("%s: %w", noObject(a.member), failure.cause)
	refusal := operationFailure(failure, op, path, position{})
	return refusal
}

// object is obj, a merge patch's object into a document of type t at at,
// its pointer's tokens below the field, normalized: it preserves the set
// of supplied members, where a whole write's normalization would fill the
// members it leaves out and overwrite the stored ones. present means the
// stored document necessarily holds the object. One that may be absent
// below the field is gathered (mayBeAbsent); the field itself, which a
// merge reaches only where it writes its own column (mergeWritesWhole),
// must supply every member its type writes (unsuppliedMembers).
//
// A member the merge writes whole, a value neither an object that merges nor
// null, is resolved for a patch first (resolveMergeMembers), and one that
// is an object is gathered (replaces). A merge that could leave members of
// the document as t never writes them, or without a value a patch needs, is
// returned whole, with a failure for each in a fixed
// order: those of the members it writes whole, then an object's supplied
// members by name, then the ones it lacks. An error is of a merge that
// cannot be carried out, and comes with the members found before it.
func (m *typedMerge) object(t reflect.Type, obj map[string]any, present bool, at []string) (any, []*memberError, error) {
	for t.Kind() == reflect.Pointer {
		present = false
		t = t.Elem()
	}
	if untypedDocument(t) {
		document, err := documentValue(obj)
		return document, nil, err
	}

	rules, err := rulesOf(t)
	if err != nil {
		return nil, nil, err
	}
	// A whole write of the object resolves what the client sent, not the
	// members resolveMergeMembers writes whole already.
	sent := obj
	obj, members, err := resolveMergeMembers(rules, obj, at)
	if err != nil {
		return nil, members, err
	}
	out := make(map[string]any, len(obj))
	kind := t.Kind()
	switch kind {
	case reflect.Map:
		// A member names its key as encoding/json decodes one (an integer
		// kind in base 10, a type with text methods through them) and is
		// written under the name encoding/json writes for that key, so the
		// stored document holds one spelling per key and "01" merges into
		// "1". A string key without text methods is its own name.
		canonicalize := m.declared || t.Key().Kind() != reflect.String
		sources := make(map[string]string, len(obj))
		for _, name := range corebase.SortedKeys(obj) {
			value := obj[name]
			canonical := name
			if canonicalize {
				_, key, err := jsonkeys.CanonicalMapKey(t.Key(), name)
				if err != nil {
					unfit := unknownKey(t.Key(), name)
					return nil, members, unfit
				}
				canonical = key
				err = claimJSONMapKey(sources, name, canonical)
				if err != nil {
					return nil, members, err
				}
			}
			if value == nil {
				out[canonical] = nil // map members can actually disappear
				continue
			}
			n, nested, err := m.member(t.Elem(), value, false, append(slices.Clip(at), canonical))
			members = append(members, membersOf(canonical, nested)...)
			if err != nil {
				err = withinMember(name, canonical, err)
				return nil, members, err
			}
			out[canonical] = n
		}
		return out, members, nil
	case reflect.Struct:
		// The entire input is checked first, including unknown nested
		// fields. Only the members the merge names are written: one it leaves
		// out keeps what the document stores, and its zero value may encode
		// to nothing (rowtype.Date's).
		supplied, err := suppliedMembers(t, rules, obj)
		if err != nil {
			return nil, members, err
		}
		textMarshaler := reflect.TypeFor[encoding.TextMarshaler]()
		if t.Implements(textMarshaler) {
			err = errors.New("merging an object into a value that is written as a string is not supported; set it whole with JSON Patch add")
			return nil, members, err
		}
		// Sorted, as the map branch is: the first failure reported must not
		// depend on map order.
		for _, name := range corebase.SortedKeys(obj) {
			value := obj[name]
			member, ok := rules.members[name]
			if !ok {
				unfit := misnamedMember(rules, name)
				return nil, members, unfit
			}
			field := member.field
			if value == nil {
				switch {
				case member.rules.Required.Has(core.WritePatch):
					members = append(members, &memberError{below: pathOf(name), named: pathOf(at...).member(name), reason: " is required on patch, so a merge cannot delete it"})
				case !member.zeroOmitted:
					members = append(members, rewrittenMember(name, pathOf(at...).member(name), field))
				}
				out[name] = nil
				continue
			}
			whole := supplied[name]
			if whole.omitted {
				members = append(members, &memberError{below: pathOf(name), named: pathOf(at...).member(name), reason: " is left out when it is empty; use null to delete it"})
				// The type's encoding holds no form of it: the client's stands.
				out[name], err = documentValue(value)
				if err != nil {
					err = fmt.Errorf("member %q: %w", name, err)
					return nil, members, err
				}
				continue
			}
			// An object merges into the member, checked as a merge, but for
			// one whose type codes itself; any other value is the member
			// written whole, as a whole write writes it, and a list's elements
			// are held as a list column's are (normalizeTyped).
			var n any
			_, object := value.(map[string]any)
			merges := object && !codesItself(field.Type())
			if merges {
				var below []*memberError
				n, below, err = m.member(field.Type(), value, present && !fieldOmits(field), append(slices.Clip(at), name))
				members = append(members, membersOf(name, below)...)
			} else {
				n, err = whole.document, whole.err
				if m.declared { // what a type that codes itself was sent stays as sent
					n, _, err = writtenMember(field.Type(), field.Tags().FieldNameOptions, value, true, m.declared)
				}
				_, array := corevalue.AnySlice(value)
				if err == nil && array && !m.declared {
					_, err = normalizeTyped(field.Type(), value)
				}
				m.replaces(append(slices.Clip(at), name), n)
			}
			if err != nil {
				err = withinMember(name, name, err)
				return nil, members, err
			}
			out[name] = n
		}
		if present {
			return out, members, nil
		}
		if len(at) == 0 {
			members = append(members, unsuppliedMembers(rules, obj)...)
			return out, members, nil
		}
		err = m.mayBeAbsent(t, sent, out, at)
		if err != nil {
			return nil, members, err
		}
		return out, members, nil
	default:
		err := errors.New("merging an object into a value that holds no members")
		return nil, nil, err
	}
}

// mayBeAbsent gathers the absentObject at at, of struct type t, that sent,
// a merge patch's object there as the client sent it, merges into: one
// whose whole write is refused, or differs from out, the merge's object
// normalized, merged into nothing. Where they are the same document, the
// merge writes the object whole wherever the document holds none.
func (m *typedMerge) mayBeAbsent(t reflect.Type, sent, out map[string]any, at []string) error {
	absent, err := wholeObject(t, sent, m.declared, at)
	if err != nil {
		return err
	}
	if len(absent.failures) == 0 {
		merged, err := mergedIntoNothing(t, out)
		if err != nil {
			return err
		}
		if reflect.DeepEqual(merged, absent.whole) {
			return nil
		}
	}
	m.wholes.absent = append(m.wholes.absent, absent)
	return nil
}

// wholeObject is the absentObject at at, of struct type t, that merge, a
// merge patch's object there as sent, merges into: merge merged into
// nothing and written whole as t writes it, declared JSON or not, with a
// patch's defaults, and why that whole write is refused, as mergedWhole is
// of the field itself.
func wholeObject(t reflect.Type, merge map[string]any, declared bool, at []string) (absentObject, error) {
	document, err := mergedIntoNothing(t, merge)
	if err != nil {
		return absentObject{}, err
	}
	resolved, members, err := resolveDocumentAt(t, operationPatch, document, at)
	if err != nil {
		return absentObject{}, err
	}
	member := slices.Clone(at)
	var failures []stepFailure
	for _, refused := range members {
		failures = append(failures, invalidValue(refused)...)
	}
	written, err := normalizeMergeReplacement(t, resolved, declared)
	if err != nil && len(failures) > 0 {
		// A member left without a value may leave a document its type
		// cannot encode: the refusal is the member's.
		absent := absentObject{member: member, whole: resolved, failures: failures}
		return absent, nil
	}
	if err != nil {
		return absentObject{}, err
	}
	whole, err := documentValue(written)
	if err != nil {
		return absentObject{}, err
	}
	rules, err := rulesOf(t)
	if err != nil {
		return absentObject{}, err
	}
	rules.violations(whole, pathOf(at...), &failures)
	absent := absentObject{member: member, whole: whole, failures: failures}
	return absent, nil
}

// suppliedMember is a member a merge supplies, as its struct writes it whole:
// its document, left out where omitted, or why encoding it fails.
type suppliedMember struct {
	document any
	omitted  bool
	err      error
}

// suppliedMembers are the members of obj, an object a merge patch merges into
// struct t, of rules, by name, each written whole. An error is of an object t
// does not decode.
func suppliedMembers(t reflect.Type, rules *documentRules, obj map[string]any) (map[string]suppliedMember, error) {
	supplied := make(map[string]suppliedMember, len(obj))
	fits := true
	for name, v := range obj {
		member, named := rules.members[name]
		if !named {
			fits = false
			break
		}
		value, omitted, ok := member.write(v, 1)
		if !ok {
			fits = false
			break
		}
		supplied[name] = suppliedMember{document: value.document, omitted: omitted}
	}
	if fits {
		return supplied, nil
	}
	_, err := decodeTyped(t, obj)
	if err != nil {
		return nil, err
	}
	// t takes the object: it names a member in another case, which the
	// merge refuses, or holds one that decodes and does not encode.
	clear(supplied)
	for name, v := range obj {
		member, named := rules.members[name]
		if !named {
			continue
		}
		document, kept, err := member.written(v, true)
		supplied[name] = suppliedMember{document: document, omitted: err == nil && !kept, err: err}
	}
	return supplied, nil
}

// unsuppliedMembers are the failures of obj, an object a merge patch merges
// into the rules' struct, the field itself of a type that writes its own
// column, which may be absent, of each member the struct writes that obj does
// not supply: merged into no object, it would leave them out. A member the
// type leaves out, as it is empty or behind an embedded struct's nil pointer,
// needs none.
func unsuppliedMembers(rules *documentRules, obj map[string]any) []*memberError {
	allocated := rules.allocated(obj)
	var members []*memberError
	for _, member := range rules.ordered {
		_, supplied := obj[member.name]
		if supplied || member.zeroOmitted || member.behindNil(allocated) {
			continue
		}
		members = append(members, newMemberError(member.name, "an object merge into a field that may hold no document must supply member %q", member.name))
	}
	return members
}

// resolveMergeMembers is obj, a merge patch's object into a document of the
// rules' type, with each member it writes whole, a value neither an object
// nor null, which deletes, resolved as a patch resolves the
// value of a member it writes (typedMember.resolve), and the members that
// leaves without a value a patch needs, by their pointers below obj, which
// sits at at, its pointer's tokens below its field's document. obj is not
// changed.
func resolveMergeMembers(rules *documentRules, obj map[string]any, at []string) (map[string]any, []*memberError, error) {
	if rules == nil || (rules.kind != reflect.Struct && rules.kind != reflect.Map) {
		return obj, nil, nil
	}
	r := newDocumentResolver(operationPatch)
	r.base = pathOf(at...)
	out := obj
	changed := false
	for _, name := range corebase.SortedKeys(obj) {
		value := obj[name]
		_, object := value.(map[string]any)
		null := jsonNil(reflect.ValueOf(value))
		if object || null {
			// An object merges, and is resolved as its own members are, or
			// replaces a value whose type codes itself, which has no member
			// rules to resolve.
			continue
		}
		var resolved any
		var valueChanged bool
		var err error
		below := pathOf(name)
		if rules.kind == reflect.Map {
			resolved, valueChanged, err = r.entry(rules, value, 1, below)
		} else {
			member, named := rules.members[name]
			if !named {
				// The merge refuses a member no field takes.
				continue
			}
			resolved, _, valueChanged, err = r.member(member, value, 1, below)
		}
		if err != nil {
			err = fmt.Errorf("member %q: %w", name, err)
			return nil, r.failures, err
		}
		if !valueChanged {
			continue
		}
		if !changed {
			out = maps.Clone(obj)
			changed = true
		}
		out[name] = resolved
	}
	return out, r.failures, nil
}

// resolveDocument is v, the value a write serving operation sets a field of
// type t to whole, resolved to t's members: the one place a whole write
// decides what its document leaves out. A struct member the document
// leaves out, or sends as a null its type holds none of, has no value: it
// takes its default for operation, else is refused where operation
// requires it, else takes its zero value, which the decode gives it, but
// for a struct held by value whose members' rules fill it, written as an
// object that names no member, and a fixed-size array of them, written as
// its elements (documentResolver.missing). A map entry, or a list element
// within the document, sent as such a null takes its element's zero value,
// written so too. The
// members refused come back as memberErrors, by their pointers below the
// field. v is not changed: a document this resolves is a copy.
func resolveDocument(t reflect.Type, operation writeOperation, v any) (any, []*memberError, error) {
	resolved, members, err := resolveDocumentAt(t, operation, v, nil)
	return resolved, members, err
}

// resolveElement is v, the element an array_append adds to a list of type
// t, resolved for operation as resolveDocument resolves an element of a
// whole list, but for a null, which normalizeValue refuses where the
// element type holds none. The members refused come back as memberErrors,
// by their pointers below the element.
func resolveElement(t reflect.Type, operation writeOperation, v any) (any, []*memberError, error) {
	rules, err := rulesOf(t)
	if err != nil {
		return nil, nil, err
	}
	if rules == nil {
		return v, nil, nil
	}
	r := newDocumentResolver(operation)
	r.base = pathOf("-")
	resolved, _, err := r.value(rules.elem, v, 1, nil)
	if err != nil {
		return nil, nil, err
	}
	return resolved, r.failures, nil
}

// resolveDocumentAt is resolveDocument of v where it sits at at, its
// pointer's tokens below its field: the members it refuses are named, and
// pointed to, below the field.
func resolveDocumentAt(t reflect.Type, operation writeOperation, v any, at []string) (any, []*memberError, error) {
	rules, err := rulesOf(t)
	if err != nil {
		return nil, nil, err
	}
	if rules == nil {
		return v, nil, nil
	}
	r := newDocumentResolver(operation)
	resolved, _, err := r.value(rules, v, len(at), pathOf(at...))
	if err != nil {
		return nil, nil, err
	}
	return resolved, r.failures, nil
}

// documentResolver resolves a decoded document written whole as a value of
// a Go type, for the write it serves (resolveDocument), by the type's rules
// (rulesOf). A type that decodes itself (core.CustomJSON) owns what it
// reads, an interface or json.RawMessage holds any document, and a Go
// value that is no decoded document is its type's already. onPath holds
// the objects and lists being resolved: a Go value that holds itself is
// left at the cycle, which encoding it then refuses. failures are the
// members left without a value they need, in the order found. root names
// the value resolved where it is itself a member (typedMember.resolve).
type documentResolver struct {
	operation writeOperation
	onPath    map[uintptr]bool
	failures  []*memberError
	// base is where the value resolved sits below its field's document, and
	// root the value's name where it sits at none.
	base *valuePath
	root string
}

func newDocumentResolver(operation writeOperation) *documentResolver {
	r := &documentResolver{operation: operation}
	return r
}

// fail records the member at at, below the value resolved, as left without
// a value it needs, for reason. Its text names the member as every refusal
// of one does: by where it stands below the field's document, which base
// places the value in, or by root for the value itself where base places it
// nowhere.
func (r *documentResolver) fail(at *valuePath, format string, args ...any) {
	named := r.base.join(at)
	if named == nil {
		named = pathOf(r.root)
	}
	failure := &memberError{below: at, named: named, reason: " " + fmt.Sprintf(format, args...)}
	r.failures = append(r.failures, failure)
}

// value is v, a value of the rules' type depth levels below its field, at
// at, resolved, and whether resolving changed it.
func (r *documentResolver) value(rules *documentRules, v any, depth int, at *valuePath) (any, bool, error) {
	if depth > maxDocumentDepth || rules == nil {
		// Nothing decodes deeper; the decode refuses what nests further.
		return v, false, nil
	}
	switch value := v.(type) {
	case map[string]any:
		switch rules.kind {
		case reflect.Struct:
			resolved, changed, err := r.object(rules, value, depth, at)
			return resolved, changed, err
		case reflect.Map:
			resolved, changed, err := r.entries(rules, value, depth, at)
			return resolved, changed, err
		}
	case []any:
		if rules.kind == reflect.Slice || rules.kind == reflect.Array {
			resolved, changed, err := r.list(rules, value, depth, at)
			return resolved, changed, err
		}
	}
	return v, false, nil
}

// enter marks container, a map or a slice that holds something, as being
// resolved, and reports false where it already is: a cycle.
func (r *documentResolver) enter(container reflect.Value) (uintptr, bool) {
	at := container.Pointer()
	if r.onPath[at] {
		return at, false
	}
	if r.onPath == nil {
		r.onPath = map[uintptr]bool{}
	}
	r.onPath[at] = true
	return at, true
}

// object is obj, an object decoding into a struct of the rules, resolved:
// each member it sends, which encoding/json matches by name, exactly or
// else in any case, in the order their type declares them
// (documentRules.sent), then each it leaves without a value (missing). A
// member sent twice is left as it is, for the decode to refuse.
func (r *documentResolver) object(rules *documentRules, obj map[string]any, depth int, at *valuePath) (map[string]any, bool, error) {
	if len(obj) > 0 {
		key, entered := r.enter(reflect.ValueOf(obj))
		if !entered {
			return obj, false, nil
		}
		defer delete(r.onPath, key)
	}
	out := obj
	changed := false
	set := func(name string, value any) {
		if !changed {
			out = maps.Clone(obj)
			changed = true
		}
		out[name] = value
	}
	var given map[string]bool
	if rules.fills {
		given = make(map[string]bool, len(obj))
	}
	sent := rules.sent(obj)
	for i, s := range sent {
		name, member := s.name, s.member
		if member == nil {
			// The decode refuses a member no field takes.
			continue
		}
		if given != nil {
			given[member.name] = true
		}
		if sentTwice(sent, i) {
			continue
		}
		resolved, present, memberChanged, err := r.member(member, obj[name], depth+1, at.member(member.name))
		if err != nil {
			err = fmt.Errorf("member %q: %w", name, err)
			return nil, false, err
		}
		switch {
		case !present:
			if !changed {
				out = maps.Clone(obj)
				changed = true
			}
			delete(out, name)
		case memberChanged:
			set(name, resolved)
		}
	}
	if given == nil {
		return out, changed, nil
	}
	for _, member := range rules.ordered {
		if given[member.name] {
			continue
		}
		resolved, present, err := r.missing(member, depth+1, at.member(member.name))
		if err != nil {
			err = fmt.Errorf("member %q: %w", member.name, err)
			return nil, false, err
		}
		if present {
			set(member.name, resolved)
		}
	}
	return out, changed, nil
}

// member is v, the value an object sends for struct member m at at,
// resolved, whether m has a value, and whether resolving changed v. A null
// m holds none of is no value (missing); one it holds is its value, but
// where a patch requires m, which a patch can neither remove nor set to
// null.
func (r *documentResolver) member(m *memberRule, v any, depth int, at *valuePath) (any, bool, bool, error) {
	null := jsonNil(reflect.ValueOf(v))
	switch {
	case null && holdsJSONNull(m.t):
		if r.operation == operationPatch && m.rules.Required.Has(core.WritePatch) {
			r.fail(at, "is required on patch, so it cannot be null")
		}
		return v, true, false, nil
	case null:
		resolved, present, err := r.missing(m, depth, at)
		return resolved, present, true, err
	}
	resolved, changed, err := r.value(m.doc, v, depth, at)
	return resolved, true, changed, err
}

// missing is the value of struct member m at at where a whole write gives
// it none, and whether it has one: its default for the write, which is
// resolved as any value; else none, refused where the write requires m or
// its type writes no zero value (memberRule.unwritten); else, for a struct
// or a fixed-size array held by value whose members' rules fill it, its
// zero value resolved (zero); else none, so that the decode gives it its
// zero value.
func (r *documentResolver) missing(m *memberRule, depth int, at *valuePath) (any, bool, error) {
	switch {
	case m.rules.DefaultOn.Has(r.operation):
		value, _ := copyDocument(m.defaultValue, 0)
		resolved, _, err := r.value(m.doc, value, depth, at)
		return resolved, true, err
	case m.rules.Required.Has(r.operation):
		r.fail(at, "is required on %s", r.operation)
		return nil, false, nil
	case m.unwritten:
		r.fail(at, "needs a value: its type has no zero value a document holds")
		return nil, false, nil
	case m.opens && m.doc != nil && m.doc.fills:
		resolved, err := r.zero(m.t, m.doc, depth, at)
		return resolved, true, err
	}
	return nil, false, nil
}

// entries is obj, an object decoding into a map of the rules, resolved: a
// null entry its value type holds none of takes the value type's zero
// value (zero).
func (r *documentResolver) entries(rules *documentRules, obj map[string]any, depth int, at *valuePath) (map[string]any, bool, error) {
	if len(obj) == 0 {
		return obj, false, nil
	}
	key, entered := r.enter(reflect.ValueOf(obj))
	if !entered {
		return obj, false, nil
	}
	defer delete(r.onPath, key)
	out := obj
	changed := false
	for _, name := range corebase.SortedKeys(obj) {
		resolved, entryChanged, err := r.entry(rules, obj[name], depth+1, at.member(name))
		if err != nil {
			err = fmt.Errorf("member %q: %w", name, err)
			return nil, false, err
		}
		if !entryChanged {
			continue
		}
		if !changed {
			out = maps.Clone(obj)
			changed = true
		}
		out[name] = resolved
	}
	return out, changed, nil
}

// entry is v, an entry of a map, or an element of a list within a
// document, of the rules, resolved, and whether resolving changed it: a
// null the rules' element type holds none of is its zero value.
func (r *documentResolver) entry(rules *documentRules, v any, depth int, at *valuePath) (any, bool, error) {
	null := jsonNil(reflect.ValueOf(v))
	switch {
	case null && holdsJSONNull(rules.elemType):
		return v, false, nil
	case null:
		resolved, err := r.zero(rules.elemType, rules.elem, depth, at)
		return resolved, true, err
	}
	resolved, changed, err := r.value(rules.elem, v, depth, at)
	return resolved, changed, err
}

// list is items, a list decoding into a slice or an array of the rules,
// resolved. A list written at its field (depth 0) keeps its elements to
// normalizeValue, which refuses a null its element type holds none of;
// within a document such a null is the element's zero value.
func (r *documentResolver) list(rules *documentRules, items []any, depth int, at *valuePath) ([]any, bool, error) {
	if len(items) == 0 {
		return items, false, nil
	}
	key, entered := r.enter(reflect.ValueOf(items))
	if !entered {
		return items, false, nil
	}
	defer delete(r.onPath, key)
	out := items
	changed := false
	read := items
	if rules.kind == reflect.Array {
		// An array holds no element past its length, and its write is
		// refused for one (checkArrayLengths).
		read = items[:min(len(items), rules.length)]
	}
	for i, item := range read {
		null := jsonNil(reflect.ValueOf(item))
		if depth == 0 && null {
			continue
		}
		resolved, itemChanged, err := r.entry(rules, item, depth+1, at.member(strconv.Itoa(i)))
		if err != nil {
			err = fmt.Errorf("element %d: %w", i, err)
			return nil, false, err
		}
		if !itemChanged {
			continue
		}
		if !changed {
			out = slices.Clone(items)
			changed = true
		}
		out[i] = resolved
	}
	return out, changed, nil
}

// zero is the document of t's zero value, of rules, which a map entry or a
// list element within a document takes for a null t holds none of, and a
// member left out whose rules fill it (missing): for a struct
// encoding/json decodes, an object that names no member, resolved as any
// other; for a fixed-size array whose elements' rules fill them, each
// element's own; for any other type, its own JSON of its zero value.
func (r *documentResolver) zero(t reflect.Type, rules *documentRules, depth int, at *valuePath) (any, error) {
	kind := t.Kind()
	if rules != nil && rules.kind == reflect.Struct && kind == reflect.Struct {
		empty, _, err := r.object(rules, map[string]any{}, depth, at)
		return empty, err
	}
	if rules != nil && rules.kind == reflect.Array && kind == reflect.Array && rules.fills {
		elements := make([]any, rules.length)
		for i := range elements {
			element, err := r.zero(rules.elemType, rules.elem, depth+1, at.member(strconv.Itoa(i)))
			if err != nil {
				err = fmt.Errorf("element %d: %w", i, err)
				return nil, err
			}
			elements[i] = element
		}
		return elements, nil
	}
	document, err := documentOf(reflect.Zero(t).Interface())
	return document, err
}

// untypedDocument reports a type that holds any JSON document: an interface,
// or json.RawMessage, which implements the marshaler interfaces but keeps a
// merged object's shape verbatim, so a merge into it merges as into any
// document.
func untypedDocument(t reflect.Type) bool {
	ok := t.Kind() == reflect.Interface || t == reflect.TypeFor[json.RawMessage]()
	return ok
}

// Declared JSON uses Go's JSON contract before scalar/driver conversion. The
// decoded value validates the input and controls ordinary field omission; custom
// subtrees retain their original representation for the single storage decode.
func normalizeDeclaredJSON(t reflect.Type, value any) (any, error) {
	rv := reflect.ValueOf(value)
	if jsonNil(rv) {
		return nil, nil
	}
	raw, err := encodeJSON(value)
	if err != nil {
		return nil, err
	}
	decoded := reflect.New(t)
	err = decodeStrict(raw, decoded.Interface())
	if err != nil {
		unfit := newUnfitError(t, raw, err)
		return nil, unfit
	}
	elem := decoded.Elem()
	if jsonNil(elem) {
		err = errors.New("the document is a JSON null, which the field does not store as a document")
		return nil, err
	}
	document, err := exactjson.Document(raw)
	if err != nil {
		return nil, err
	}
	err = checkArrayLengths(t, document)
	if err != nil {
		return nil, err
	}
	canonical, err := canonicalJSONReplacement(decoded.Elem(), document)
	if err == nil && canonical == nil {
		// A present JSON null is different from the nil Go input handled above.
		declaredJSON := json.RawMessage(raw)
		return declaredJSON, nil
	}
	return canonical, err
}

// typedMember is the member of a field's typed document that an
// operation below the field names (typedMemberAt): member name of
// parent, a struct, a map or a list, of type t. field is the struct field
// it is, which tags how encoding/json writes it, nil in a map or a list.
// holder is the struct field whose value parent is, nil where parent is
// the field's own value or an entry of a map or a list, and holderPath its
// members' names below the field. declared marks a field declared JSON,
// which a whole write writes as normalizeDeclaredJSON does.
type typedMember struct {
	parent reflect.Type
	name   string
	// at is the member's pointer below its field's document, as tokens.
	at         []string
	t          reflect.Type
	field      *core.Field
	holder     *core.Field
	holderPath []string
	declared   bool
	// rule is field's rule in parent (memberRule), nil in a map or a list,
	// and holderRule that of the field whose value parent is, holder or the
	// document's own field, nil without one.
	rule, holderRule *memberRule
}

// typedMemberAt is the member path names below a field whose Go type
// declares its document's shape, nil where the field has no Go type or the
// member is within an interface, a json.RawMessage or a type that decodes
// itself, whose document's shape is its own. It refuses a path
// ApplyValidatedPatch, decoding the field once the patch applies, would
// refuse: a member a struct does not name exactly, a map key encoding/json
// does not decode or writes under another name (two names for one key),
// and a member of a value that has none. SQL writes a stored document
// without decoding it, so this, with what an operation writes of the member
// (typedMember.written) or leaves once it removes it
// (typedMember.removal), is what holds that document to its type.
func typedMemberAt(schema *PatchSchema, path string) (*typedMember, error) {
	tokens, err := core.ParsePointer(path)
	if err != nil {
		return nil, err
	}
	column, ok := schema.pathSet().resolve(core.FormatPointer(tokens[0]))
	if !ok {
		return nil, nil
	}
	t := column.GoType
	var holder *core.Field
	var holderPath []string
	// A list field's validators hold each of its elements, as they hold an
	// array_append's.
	holderRule := &memberRule{t: column.GoType, validators: column.Validators}
	for i, token := range tokens[1:] {
		for t != nil && t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t == nil || untypedDocument(t) || core.CustomJSON(t) {
			return nil, nil
		}
		parent := t
		var field *core.Field
		var rule *memberRule
		switch {
		case t.Kind() == reflect.Map:
			reason := refusedMapKey(t, token)
			if reason != "" {
				unfit := unknownMemberBelow(tokens[1:i+2], reason)
				return nil, unfit
			}
			t = t.Elem()
		case t.Kind() == reflect.Struct:
			field = jsonMember(t, token)
			if field == nil {
				unfit := unknownMemberBelow(tokens[1:i+2], unknownMemberReason(token))
				return nil, unfit
			}
			rule, err = memberRuleOf(t, token)
			if err != nil {
				return nil, err
			}
			t = field.Type()
		case t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8:
			unfit := unknownMemberBelow(tokens[1:i+2], unknownMemberReason(token)+": it is below base64 text, which has no members")
			return nil, unfit
		case t.Kind() == reflect.Slice || t.Kind() == reflect.Array:
			t = t.Elem()
		default:
			unfit := unknownMemberBelow(tokens[1:i+2], unknownMemberReason(token)+": it is below a value that has no members")
			return nil, unfit
		}
		last := i == len(tokens)-2
		if last {
			member := &typedMember{parent: parent, name: token, at: slices.Clip(tokens[1:]), t: t, field: field, holder: holder, holderPath: holderPath, declared: column.SQLType.IsJSON(), rule: rule, holderRule: holderRule}
			return member, nil
		}
		holder, holderPath, holderRule = field, slices.Clip(tokens[1:i+2]), rule
	}
	return nil, nil
}

// appendedMember is the element an array_append adds to list, the member
// path names: nil where list's type is no list with elements of a type,
// which the value it holds as the patch applies decides.
func appendedMember(schema *PatchSchema, path string, list *typedMember) (*typedMember, error) {
	t := derefType(list.t)
	kind := t.Kind()
	isList := kind == reflect.Slice || kind == reflect.Array
	if !isList || !holdsRules(t) {
		return nil, nil
	}
	element, err := typedMemberAt(schema, path+"/-")
	return element, err
}

// refusedMapKey is why token is no key of map type t that a path names:
// encoding/json does not decode it, or writes the key it decodes under
// another name, so the document would hold two names for one key. It is
// empty for a key a path names.
func refusedMapKey(t reflect.Type, token string) string {
	_, canonical, err := jsonkeys.CanonicalMapKey(t.Key(), token)
	if err != nil {
		reason := unknownKeyReason(t.Key(), token)
		return reason
	}
	if canonical != token {
		reason := fmt.Sprintf("member %q is the key its map writes as %q", token, canonical)
		return reason
	}
	return ""
}

// written is value, which an add, a replace or an append writes whole as
// m, as m's type writes it there, the way a whole write of the field writes it
// (typedMember.write). The memberErrors are of an operation whose document
// m's type writes by no value: one m's type leaves out once written, an add
// to a fixed-size array, which changes how many elements it holds, and one
// that leaves a member, m or one within it, without a value it needs
// (resolveDocument). The value they come with is the one sent, or for the
// last, the one written.
func (m *typedMember) written(op PatchOp, value any) (any, []*memberError, error) {
	parentKind := m.parent.Kind()
	if op != PatchOpReplace && parentKind == reflect.Array {
		resized := []*memberError{m.resized()}
		return value, resized, nil
	}
	written, present, members, err := m.write(value)
	if err != nil {
		return nil, members, err
	}
	if !present && len(members) == 0 {
		omitted := []*memberError{{reason: slotName(m.parent, m.name) + " is left out when it is empty; remove it instead"}}
		return value, omitted, nil
	}
	return written, members, nil
}

// write is value as m's type writes it, false where the type leaves m out,
// and the members left without a value they need. The value is resolved
// as a whole write of m's parent resolves its member (typedMember.resolve),
// so a null that m, or a member, entry or element within it, holds none of
// is no value, then decoded as m, which refuses a value that does not fit
// it, and encoded again: a part of an object is filled with its members'
// defaults or zero values, and a number has its type's one spelling.
func (m *typedMember) write(value any) (any, bool, []*memberError, error) {
	member, present, members, err := m.resolve(value)
	if err != nil {
		return nil, false, members, err
	}
	if len(members) > 0 {
		// Refused for what it leaves out, and, as a whole write of the field
		// is, for the constraints the rest breaks as its type writes it, zero
		// values included. A member of a type that writes no zero value does
		// not encode: what was sent is judged then.
		encoded, kept, encodeErr := m.encoded(member, present)
		_, unfit := unfitOf(encodeErr)
		if unfit {
			// What was sent does not decode, whatever it leaves out.
			return nil, false, members, encodeErr
		}
		if encodeErr != nil || !kept {
			return member, true, members, nil
		}
		return encoded, true, members, nil
	}
	value, kept, ok := m.byRules(member, present)
	if ok {
		return value, kept, members, nil
	}
	if present {
		err = checkMemberFits(m.parent, m.name, member)
		if err != nil {
			return nil, false, members, err
		}
	}
	written, present, err := writtenMember(m.t, m.options(), member, present, m.declared)
	_, unfit := unfitOf(err)
	if err != nil && !unfit {
		err = fmt.Errorf("member %q: %w", m.name, err)
	}
	if err != nil {
		return nil, false, members, err
	}
	return written, present, members, nil
}

// encoded is value, or no value where present is false, as m's type writes
// it, false where it leaves m out.
func (m *typedMember) encoded(value any, present bool) (any, bool, error) {
	written, kept, ok := m.byRules(value, present)
	if ok {
		return written, kept, nil
	}
	written, kept, err := writtenMember(m.t, m.options(), value, present, m.declared)
	return written, kept, err
}

// byRules is encoded by the rules of m's parent. ok is false where they do
// not tell: for a field declared JSON, and for a value m does not take.
func (m *typedMember) byRules(value any, present bool) (document any, kept, ok bool) {
	if m.declared {
		return nil, false, false
	}
	if m.rule != nil {
		document, kept, ok = m.rule.byRules(value, present)
		return document, kept, ok
	}
	rules, err := rulesOf(m.parent)
	if err != nil || rules == nil || rules.addressed || !present {
		return nil, false, false
	}
	entry, ok := rules.element.of(rules.elem, value, 1)
	return entry.document, ok, ok
}

// resolve is value, which an add or a replace writes as m, resolved as a
// whole write resolves its document (resolveDocument) for a patch, as m
// alone: a null m holds none of is no value, false, as a struct member's
// is, which takes its patch default, or else its zero value, as a map
// entry's or a list element's does, and the document within it is
// resolved as any other. The memberErrors are of m, or of a member within
// it, left without a value a patch needs: required on patch, or of a type
// that writes no zero value.
func (m *typedMember) resolve(value any) (any, bool, []*memberError, error) {
	r := newDocumentResolver(operationPatch)
	r.base = pathOf(m.at...)
	if m.rule != nil {
		member, present, _, err := r.member(m.rule, value, 1, nil)
		return member, present, r.failures, err
	}
	rules, err := rulesOf(m.parent)
	if err != nil {
		return nil, false, nil, err
	}
	if rules == nil {
		return value, true, nil, nil
	}
	member, _, err := r.entry(rules, value, 1, nil)
	return member, true, r.failures, err
}

// options are the tag options encoding/json writes m by: its struct
// field's, none in a map or a list.
func (m *typedMember) options() string {
	if m.field == nil {
		return ""
	}
	options := m.field.Tags().FieldNameOptions
	return options
}

// removal is the memberError of a remove of m that a patch may not make or
// that leaves a document m's type writes by no value, nil for one that
// leaves one it writes: the remove of a member a patch requires
// (requiredRemoval), of a struct member the type writes again
// (memberRule.zeroOmitted), and of a fixed-size array's element. A remove
// that empties a map or a list the type leaves out when it is empty leaves
// a document it writes, since the update drops the member (emptiable).
func (m *typedMember) removal() *memberError {
	parentKind := m.parent.Kind()
	required := m.requiredRemoval()
	switch {
	case required != nil:
		return required
	case m.rule != nil && !m.rule.zeroOmitted:
		removed := &memberError{reason: fmt.Sprintf("removing %s: it is written again as its zero value; replace it instead", memberPhrase(m.at))}
		return removed
	case parentKind == reflect.Array:
		resized := m.resized()
		return resized
	}
	return nil
}

// requiredRemoval is the memberError of an operation that removes m, a
// member a patch requires, which a patch can neither remove nor set to
// null; nil for any other member.
func (m *typedMember) requiredRemoval() *memberError {
	if m.rule == nil || !m.rule.rules.Required.Has(core.WritePatch) {
		return nil
	}
	required := &memberError{reason: memberPhrase(m.at) + " is required on patch, so it cannot be removed"}
	return required
}

// emptiable is what a remove of m may leave empty of the members a type
// leaves out when they are empty (PatchOperation.emptiable): m's parent,
// where m is an entry of a map or a list its holder omits when empty.
func (m *typedMember) emptiable() [][]string {
	if m.holder == nil || !omitsEmpty(m.holder) {
		return nil
	}
	emptiable := [][]string{m.holderPath}
	return emptiable
}

// resized is the memberError of an operation that changes how many elements
// m's parent, a fixed-size array, holds.
func (m *typedMember) resized() *memberError {
	failure := &memberError{container: true, reason: fmt.Sprintf("the array holds exactly %d elements; replace it whole instead", m.parent.Len())}
	return failure
}

// omitsEmpty reports whether encoding/json leaves struct member f out once
// it is an empty map or list (omitempty).
func omitsEmpty(f *core.Field) bool {
	t := f.Type()
	var empty reflect.Value
	kind := t.Kind()
	switch kind {
	case reflect.Map:
		empty = reflect.MakeMap(t)
	case reflect.Slice:
		empty = reflect.MakeSlice(t, 0, 0)
	default:
		return false
	}
	omits := jsonFieldOmitted(f, empty)
	return omits
}

// slotName names token, a member of parent, in a message: a struct's member,
// a map's key, a list's element.
func slotName(parent reflect.Type, token string) string {
	kind := parent.Kind()
	switch kind {
	case reflect.Struct:
		name := fmt.Sprintf("member %q", token)
		return name
	case reflect.Map:
		name := fmt.Sprintf("key %q", token)
		return name
	}
	name := "element " + token
	return name
}

// writtenMember is value decoded as a member of type t tagged with options
// and encoded again, as a whole write of a field declared JSON or not
// writes it (normalizeMergeReplacement), or the member with no value where
// present is false: the member as its type writes it, as a decoded JSON
// document, and false where the type leaves it out.
func writtenMember(t reflect.Type, options string, value any, present, declared bool) (any, bool, error) {
	wrapped := map[string]any{}
	if present {
		wrapped[wrappedMember] = value
	}
	wrapper := memberWrapper(t, options)
	var written any
	var err error
	if declared {
		written, err = normalizeDeclaredJSON(wrapper, wrapped)
	} else {
		written, err = codedAs(wrapper, wrapped)
	}
	unfit, located := unfitOf(err)
	if located {
		member := unfit.inside()
		return nil, false, member
	}
	if err != nil {
		return nil, false, err
	}
	document, _ := written.(map[string]any)
	member, kept := document[wrappedMember]
	return member, kept, nil
}

// wrappedMember names memberWrapper's member.
const wrappedMember = "value"

// memberWrapper is a struct of one member, wrappedMember, of type t tagged with
// options, so that encoding/json applies them to a member alone as it does
// in its own struct: omitempty, omitzero and ,string.
func memberWrapper(t reflect.Type, options string) reflect.Type {
	tag := reflect.StructTag("json:" + strconv.Quote(wrappedMember+","+options))
	wrapper := reflect.StructOf([]reflect.StructField{{Name: "Value", Type: t, Tag: tag}})
	return wrapper
}

// checkMemberFits decodes value as member name of parent inside a
// one-member instance of parent, so the member's tag options apply as
// encoding/json applies them. An array's element is decoded in a list of
// its type: one element is no array of its length.
func checkMemberFits(parent reflect.Type, name string, value any) error {
	raw, err := encodeJSON(value)
	if err != nil {
		return err
	}
	var wrapped []byte
	matched := parent.Kind() == reflect.Slice || parent.Kind() == reflect.Array
	if matched {
		wrapped = slices.Concat([]byte("["), raw, []byte("]"))
		parent = reflect.SliceOf(parent.Elem())
	} else {
		var key []byte
		key, err = encodeJSON(name)
		if err != nil {
			return err
		}
		wrapped = slices.Concat([]byte("{"), key, []byte(":"), raw, []byte("}"))
	}
	err = checkJSONMembers(parent, wrapped)
	unfit, located := unfitOf(err)
	if located {
		member := unfit.inside()
		return member
	}
	if err != nil {
		err = fmt.Errorf("member %q: %w", name, err)
		return err
	}
	return nil
}

// jsonMember is the field of struct type t that encoding/json names name,
// matched exactly: RFC 6901 names a member by its exact name, where a
// decode would also take a field's name in another case.
func jsonMember(t reflect.Type, name string) *core.Field {
	walk, err := core.JSONFieldsOf(t)
	if err != nil {
		return nil
	}
	f, _ := walk.External(name)
	return f
}

func jsonNil(v reflect.Value) bool {
	if !v.IsValid() {
		return true
	}
	kind := v.Kind()
	switch kind {
	case reflect.Map, reflect.Slice, reflect.Pointer, reflect.Interface:
		isNil := v.IsNil()
		return isNil
	}
	return false
}

func canonicalJSONReplacement(value reflect.Value, document any) (any, error) {
	t := value.Type()
	matched := core.CustomJSON(t) || t.Kind() == reflect.Interface
	if matched {
		return document, nil
	}
	kind := value.Kind()
	if kind == reflect.Pointer {
		if value.IsNil() {
			return nil, nil
		}
		jsonReplacement, err := canonicalJSONReplacement(value.Elem(), document)
		return jsonReplacement, err
	}
	kind = value.Kind()
	switch kind {
	case reflect.Struct:
		fields, err := mergeStructFields(t)
		if err != nil {
			return nil, err
		}
		input, _ := document.(map[string]any)
		out := make(map[string]any, len(fields))
		for _, name := range corebase.SortedKeys(fields) {
			field := fields[name]
			fv, err := field.Value(value)
			if err != nil { // encoding/json omits fields behind a nil embedded pointer.
				continue
			}
			if jsonFieldOmitted(field, fv) {
				continue
			}
			member, present, err := replacementMember(input, name)
			if err != nil {
				return nil, err
			}
			if !present {
				member, present, err = missingJSONMember(field, fv)
				if err != nil {
					err = withinMember(name, name, err)
					return nil, err
				}
				if !present {
					continue
				}
			} else if !field.Quoted() {
				member, err = canonicalJSONReplacement(fv, member)
				if err != nil {
					err = withinMember(name, name, err)
					return nil, err
				}
			}
			out[name] = member
		}
		return out, nil
	case reflect.Map:
		input, ok := document.(map[string]any)
		if !ok {
			return document, nil
		}
		out := make(map[string]any, len(input))
		sources := make(map[string]string, len(input))
		for _, name := range corebase.SortedKeys(input) {
			key, canonical, err := jsonkeys.CanonicalMapKey(t.Key(), name)
			if err != nil {
				unfit := unknownKey(t.Key(), name)
				return nil, unfit
			}
			err = claimJSONMapKey(sources, name, canonical)
			if err != nil {
				return nil, err
			}
			member, err := canonicalJSONReplacement(value.MapIndex(key), input[name])
			if err != nil {
				err = withinMember(name, canonical, err)
				return nil, err
			}
			out[canonical] = member
		}
		return out, nil
	case reflect.Slice, reflect.Array:
		elem := t.Elem().Kind()
		if elem == reflect.Uint8 {
			jsonReplacement, err := documentOf(value.Interface())
			return jsonReplacement, err
		}
		input, ok := document.([]any)
		if !ok {
			return document, nil
		}
		out := make([]any, len(input))
		for i, member := range input {
			normalized, err := canonicalJSONReplacement(value.Index(i), member)
			if err != nil {
				err = withinElement(i, err)
				return nil, err
			}
			out[i] = normalized
		}
		return out, nil
	default:
		jsonReplacement, err := documentOf(value.Interface())
		return jsonReplacement, err
	}
}

func replacementMember(input map[string]any, name string) (any, bool, error) {
	var result any
	found := false
	for key, value := range input {
		if strings.EqualFold(key, name) {
			if found {
				err := fmt.Errorf("multiple JSON members resolve to %q", name)
				return nil, false, err
			}
			result, found = value, true
		}
	}
	return result, found, nil
}

func jsonFieldOmitted(field *core.Field, value reflect.Value) bool {
	if field.HasFieldNameOption(jsonOmitEmpty) && emptyValue(value) {
		return true
	}
	if field.HasFieldNameOption(jsonOmitZero) {
		zeroer := reflect.TypeFor[interface{ IsZero() bool }]()
		v := value.Type()
		if v.Implements(zeroer) {
			matched := (value.Kind() == reflect.Pointer && value.IsNil()) ||
				(value.Kind() == reflect.Interface && (value.IsNil() || (value.Elem().Kind() == reflect.Pointer && value.Elem().IsNil())))
			if matched {
				return true
			}
			zero, ok := reflect.TypeAssert[interface{ IsZero() bool }](value)
			isZero := ok && zero.IsZero()
			return isZero
		}
		pointerTo := reflect.PointerTo(value.Type())
		if pointerTo.Implements(zeroer) {
			copy := reflect.New(value.Type())
			copy.Elem().Set(value)
			zero, ok := reflect.TypeAssert[interface{ IsZero() bool }](copy)
			matched := ok && zero.IsZero()
			return matched
		}
		isZero := value.IsZero()
		return isZero
	}
	return false
}

// emptyValue reports a value encoding/json's omitempty leaves out: false, 0,
// nil, and text, a list or a map of no length.
func emptyValue(value reflect.Value) bool {
	kind := value.Kind()
	switch kind {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		empty := value.Len() == 0
		return empty
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Interface, reflect.Pointer:
		zero := value.IsZero()
		return zero
	}
	return false
}

func missingJSONMember(field *core.Field, value reflect.Value) (any, bool, error) {
	// The stdlib owns ,string and custom-method rules. Encoding this missing
	// zero field cannot replay a supplied custom value's encoding.
	wrapper := reflect.New(memberWrapper(field.Type(), field.Tags().FieldNameOptions)).Elem()
	wrapper.Field(0).Set(value)
	raw, err := encodeJSON(wrapper.Interface())
	if err != nil {
		return nil, false, err
	}
	err = json.Unmarshal(raw, reflect.New(wrapper.Type()).Interface())
	if err != nil {
		return nil, false, err
	}
	document, err := exactjson.Document(raw)
	if err != nil {
		return nil, false, err
	}
	wrapped, _ := document.(map[string]any)
	member, present := wrapped[wrappedMember]
	return member, present, nil
}

// member is value, a merge patch's member of type t at at, normalized: an
// object merged into it (object), any other value, and one whose type codes
// itself, written whole.
func (m *typedMerge) member(t reflect.Type, value any, present bool, at []string) (any, []*memberError, error) {
	obj, ok := value.(map[string]any)
	if ok && !codesItself(t) {
		mergeMember, members, err := m.object(t, obj, present, at)
		return mergeMember, members, err
	}
	normalized, err := normalizeMergeReplacement(t, value, m.declared)
	m.replaces(at, normalized)
	return normalized, nil, err
}

func normalizeMergeReplacement(t reflect.Type, value any, declared bool) (any, error) {
	if declared {
		mergeReplacement, err := normalizeDeclaredJSON(t, value)
		return mergeReplacement, err
	}
	mergeReplacement, err := normalizeTyped(t, value)
	return mergeReplacement, err
}

// rewrittenMember is the memberError of a merge's null for member name,
// which a message names as phrase (memberPhrase), of a struct that writes
// it again once it is deleted (memberRule.zeroOmitted), naming what makes
// the change: the value the struct writes for the member when it is empty,
// which a merge sends but for a null, which it cannot.
func rewrittenMember(name string, named *valuePath, field *core.Field) *memberError {
	empty, _, err := missingJSONMember(field, reflect.Zero(field.Type()))
	var text []byte
	if err == nil {
		text, err = encodeJSON(empty)
	}
	remedy := fmt.Sprintf("send %s instead", text)
	switch {
	case err != nil:
		remedy = "send a value instead"
	case empty == nil:
		remedy = "set it to null with JSON Patch replace"
	}
	failure := &memberError{below: pathOf(name), named: named, lead: "deleting ", reason: ": it is written again as its zero value; " + remedy}
	return failure
}

func claimJSONMapKey(sources map[string]string, name, canonical string) error {
	previous, exists := sources[canonical]
	if exists {
		err := fmt.Errorf("JSON map keys %q and %q both encode as %q", previous, name, canonical)
		return err
	}
	sources[canonical] = name
	return nil
}

// mergeStructFields are the members a JSON object merge into t may name:
// the fields encoding/json writes, as it names them (core.JSONFieldsOf).
func mergeStructFields(t reflect.Type) (map[string]*core.Field, error) {
	walk, err := core.JSONFieldsOf(t)
	if err != nil {
		return nil, err
	}
	fields := make(map[string]*core.Field, walk.Len())
	for f := range walk.Fields() {
		if !f.Hidden() {
			fields[f.External()] = f
		}
	}
	return fields, nil
}

// The encoding/json tag options a member's value is written by: the two that
// leave it out come first.
const (
	jsonOmitEmpty = "omitempty"
	jsonOmitZero  = "omitzero"
	// jsonString quotes a scalar member.
	jsonString = "string"
)

func fieldOmits(f *core.Field) bool {
	ok := f.HasFieldNameOption(jsonOmitEmpty) || f.HasFieldNameOption(jsonOmitZero)
	return ok
}

// mergeEmptiable is what merge, the normalized object of a merge patch into
// a document of type t, may leave empty of the maps t leaves out when they
// are empty (PatchOperation.emptiable), each by its members' names below
// the document, prefixed by at: a struct member omitted when empty whose
// merge deletes keys and sets none (mergeMayOmitMap), at any depth.
func mergeEmptiable(t reflect.Type, merge map[string]any, at []string) [][]string {
	t = derefType(t)
	if t == nil || untypedDocument(t) || core.CustomJSON(t) {
		return nil
	}
	var emptiable [][]string
	for _, name := range corebase.SortedKeys(merge) {
		nested, object := merge[name].(map[string]any)
		if !object {
			continue
		}
		path := append(slices.Clip(at), name)
		var member reflect.Type
		kind := t.Kind()
		switch kind {
		case reflect.Map:
			member = t.Elem()
		case reflect.Struct:
			field := jsonMember(t, name)
			if field == nil {
				continue
			}
			member = field.Type()
			if omitsEmpty(field) && mergeMayOmitMap(member, nested) {
				emptiable = append(emptiable, path)
			}
		default:
			continue
		}
		emptiable = append(emptiable, mergeEmptiable(member, nested, path)...)
	}
	return emptiable
}

// mergeMayOmitMap reports whether obj, merged into a map of type t, may
// leave it empty: it deletes keys and sets none, so the map keeps only the
// keys the row holds beside them. One it sets guarantees a key remains.
func mergeMayOmitMap(t reflect.Type, obj map[string]any) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	kind := t.Kind()
	if kind != reflect.Map {
		return false
	}
	for _, value := range obj {
		if value != nil {
			return false
		}
	}
	return true
}
