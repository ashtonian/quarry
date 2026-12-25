package client

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// maxFieldFailures is the most failures the server reports for one value.
const maxFieldFailures = 10

// documentCheck holds the document a write gives the value at at to the
// rules its schema publishes for its members (ValueSchema.Members, Element
// and Values), as the server's parser does. What the schema does not state,
// a member the type does not have or a member's own type, leaves the
// document unreadable: it is judged only for what it leaves out and for the
// values its type does not take that the schema tells of, a fixed-size
// array of another length (ValueSchema.ExactItems) and a member sent under
// two names, as the server cannot read the rest of it either.
type documentCheck struct {
	at      string
	write   string
	missing []missingMember
	// unfit are the values the document's type does not take, in the order
	// the server finds them: the fixed-size arrays of another length than
	// their type's and the members sent under two names, which the server
	// refuses before it holds the document to a constraint.
	unfit      []*Error
	broken     []*Error
	unreadable bool
}

// missingMember is the refusal of a member the document leaves out,
// unfilled where it is its zero value's, which a holder its type leaves out
// when it is empty does not write.
type missingMember struct {
	refused  *Error
	unfilled bool
}

func newDocumentCheck(at, write string) *documentCheck {
	check := &documentCheck{at: at, write: write}
	return check
}

// documentLevel is a value's schema within the document, and the value that
// holds it, which a type that holds itself names its rules by
// (ValueSchema.Repeats).
type documentLevel struct {
	schema *ValueSchema
	above  *documentLevel
}

// below is the level of a value l's holds, whose schema is schema.
func (l *documentLevel) below(schema *ValueSchema) *documentLevel {
	below := &documentLevel{schema: schema, above: l}
	if schema.Repeats == 0 {
		return below
	}
	repeated := l
	for up := 1; up < schema.Repeats && repeated != nil; up++ {
		repeated = repeated.above
	}
	if repeated == nil {
		return below
	}
	return repeated
}

// refusals are the document's, in the server's order: the members it leaves
// out, then the values its type does not take, or else the constraints it
// breaks, but for one at or below a member refused already.
func (c *documentCheck) refusals() []*Error {
	refusals := make([]*Error, 0, len(c.missing)+len(c.unfit)+len(c.broken))
	for _, m := range c.missing {
		refusals = append(refusals, m.refused)
	}
	refusals = append(refusals, c.unfit...)
	if c.readable() {
		refusals = append(refusals, c.ofOtherMembers()...)
	}
	bounded := refusals[:min(len(refusals), maxFieldFailures)]
	return bounded
}

// readable reports a document the server decodes into its type, and so
// holds to its constraints.
func (c *documentCheck) readable() bool {
	readable := !c.unreadable && len(c.unfit) == 0
	return readable
}

func (c *documentCheck) ofOtherMembers() []*Error {
	var others []*Error
	for _, refused := range c.broken {
		within := slices.ContainsFunc(c.missing, func(m missingMember) bool {
			at := m.refused.Path
			holds := refused.Path == at || strings.HasPrefix(refused.Path, at+"/")
			return holds
		})
		if !within {
			others = append(others, refused)
		}
	}
	return others
}

// whole judges value, not null, written whole at below, of the schema level
// holds.
func (c *documentCheck) whole(value any, level *documentLevel, below string) {
	schema := level.schema
	value = c.sized(value, schema, below)
	switch {
	case schema.Element != nil:
		items, ok := value.([]any)
		if !ok {
			c.unreadable = true
			return
		}
		for i, item := range items {
			if item == nil && level.above == nil && !schema.Element.Nullable {
				// The field's own list, whose null element is refused at the
				// field rather than read as an element of no members.
				c.unreadable = true
				continue
			}
			c.entry(item, schema.Element, level, below+"/"+strconv.Itoa(i))
		}
	case schema.Members != nil || schema.Values != nil:
		object, ok := value.(map[string]any)
		if !ok {
			c.unreadable = true
			return
		}
		if schema.Members != nil {
			c.object(object, level, below)
			return
		}
		for _, key := range slices.Sorted(maps.Keys(object)) {
			c.entry(object[key], schema.Values, level, below+Pointer(key))
		}
	}
}

// sized refuses value where it is a list of another length than the
// fixed-size array schema describes, and is value as the server reads it:
// no element past the array's length.
func (c *documentCheck) sized(value any, schema *ValueSchema, below string) any {
	items, isList := value.([]any)
	if !isList || schema.ExactItems == nil || len(items) == *schema.ExactItems {
		return value
	}
	c.unfit = append(c.unfit, invalidValue(c.at+below, "expected exactly %d elements, got %d", *schema.ExactItems, len(items)))
	read := items[:min(len(items), *schema.ExactItems)]
	return read
}

// entry judges a list's element or a map's value. A null whose type holds
// none is its zero value: an object of no members, or a fixed-size array's
// elements, each such a null.
func (c *documentCheck) entry(value any, schema *ValueSchema, holder *documentLevel, below string) {
	level := holder.below(schema)
	if value != nil {
		c.whole(value, level, below)
		return
	}
	if schema.Nullable {
		return
	}
	held := level.schema
	switch {
	case held.Members != nil:
		c.object(map[string]any{}, level, below)
	case held.ExactItems != nil && held.Element != nil:
		for i := range *held.ExactItems {
			c.entry(nil, held.Element, level, below+"/"+strconv.Itoa(i))
		}
	}
}

// object judges a struct's object: the members it gives, then those it
// leaves out. A member it gives under two names, as "w" and "W" are both a
// member named w, is refused at the member, as the server's decode refuses
// it, and neither value is judged.
func (c *documentCheck) object(object map[string]any, level *documentLevel, below string) {
	members := level.schema.Members
	given := make(map[string]any, len(object))
	var twice map[string]bool
	for name, value := range object {
		declared, ok := declaredName(members, name)
		if !ok {
			continue
		}
		_, held := given[declared]
		if held {
			if twice == nil {
				twice = map[string]bool{}
			}
			twice[declared] = true
			continue
		}
		given[declared] = value
	}
	names := slices.Sorted(maps.Keys(members))
	for _, name := range names {
		value, ok := given[name]
		if !ok {
			continue
		}
		if twice[name] {
			c.unfit = append(c.unfit, invalidValue(c.at+below+Pointer(name), "the member is sent more than once"))
			continue
		}
		member := members[name]
		c.member(value, &member, level, below+Pointer(name))
	}
	for _, name := range names {
		_, ok := given[name]
		if !ok {
			member := members[name]
			c.leftOut(&member, below+Pointer(name))
		}
	}
}

// member judges a struct's member, given value, within an object written
// whole.
func (c *documentCheck) member(value any, schema *BodyFieldSchema, holder *documentLevel, below string) {
	if value == nil {
		c.nullMember(schema, below)
		return
	}
	c.heldWhenEmpty(value, schema, func() {
		c.whole(value, holder.below(&schema.ValueSchema), below)
	})
	if schema.RefusesEmpty || !emptyValue(value) {
		c.constraints(value, &schema.ValueSchema, below)
	}
}

// nullMember judges a null a whole write gives a member: its value where its
// type holds one, else the member left out.
func (c *documentCheck) nullMember(schema *BodyFieldSchema, below string) {
	if schema.Nullable {
		if c.write == writePatch && requiredItself(schema) {
			c.refuseMissing(below, "is required on patch, so it cannot be null", false)
		}
		return
	}
	if !c.mustHoldElement(schema, below) {
		c.leftOut(schema, below)
	}
}

// writtenMember judges value, which an operation names a struct's member to
// write: the member's object is written whole, and an empty value its
// constraints refuse is refused though its type would leave it out.
func (c *documentCheck) writtenMember(value any, schema *BodyFieldSchema, holder *documentLevel) {
	if value == nil {
		c.nullMember(schema, "")
		return
	}
	c.heldWhenEmpty(value, schema, func() {
		c.whole(value, holder.below(&schema.ValueSchema), "")
	})
	c.constraints(value, &schema.ValueSchema, "")
}

// merge judges a merge patch's object at below for the members it names, a
// null deleting one.
func (c *documentCheck) merge(object map[string]any, level *documentLevel, below string) {
	schema := level.schema
	for _, name := range slices.Sorted(maps.Keys(object)) {
		value := object[name]
		at := below + Pointer(name)
		if schema.Members == nil {
			if schema.Values != nil && value != nil {
				c.merged(value, level.below(schema.Values), at)
			}
			continue
		}
		member, ok := schema.Members[name]
		if ok {
			c.mergedMember(value, &member, level, at)
			continue
		}
		_, respelled := declaredName(schema.Members, name)
		if respelled {
			// A merge names a member as its type does.
			c.unreadable = true
		}
	}
	if schema.Element != nil {
		c.unreadable = true
	}
}

func (c *documentCheck) mergedMember(value any, schema *BodyFieldSchema, holder *documentLevel, below string) {
	if value != nil {
		c.heldWhenEmpty(value, schema, func() {
			c.merged(value, holder.below(&schema.ValueSchema), below)
		})
		c.constraints(value, &schema.ValueSchema, below)
		return
	}
	if requiredItself(schema) {
		c.refuseMissing(below, "is required on patch, so a merge cannot delete it", false)
		return
	}
	c.mustHoldElement(schema, below)
}

func (c *documentCheck) merged(value any, level *documentLevel, below string) {
	object, ok := value.(map[string]any)
	if ok {
		c.merge(object, level, below)
		return
	}
	c.whole(value, level, below)
}

// leftOut refuses a member the write requires, at the members its refusal
// names (BodyFieldSchema.RequiredAt). One with a default is the server's to
// fill.
func (c *documentCheck) leftOut(schema *BodyFieldSchema, below string) {
	if !schema.Required {
		return
	}
	why := "is required on " + c.write
	if len(schema.RequiredAt) == 0 {
		c.refuseMissing(below, why, schema.RefusesEmpty)
		return
	}
	for _, member := range schema.RequiredAt {
		c.refuseMissing(below+member, why, true)
	}
}

func (c *documentCheck) refuseMissing(below, why string, unfilled bool) {
	at := c.at + below
	missing := missingMember{refused: invalidValue(at, "the member %s", why), unfilled: unfilled}
	c.missing = append(c.missing, missing)
}

// mustHoldElement refuses a null for a list that must hold an element, and
// reports whether it did.
func (c *documentCheck) mustHoldElement(schema *BodyFieldSchema, below string) bool {
	if schema.MinItems == nil || *schema.MinItems == 0 {
		return false
	}
	refusals := nullRefusal(c.at+below, &schema.ValueSchema)
	c.broken = append(c.broken, refusals...)
	refused := len(refusals) > 0
	return refused
}

// constraints judges value, not null, by the constraints schema states of
// it.
func (c *documentCheck) constraints(value any, schema *ValueSchema, below string) {
	at := c.at + below
	mistyped := typeRefusal(at, value, schema)
	if mistyped != nil {
		c.unreadable = true
		return
	}
	c.broken = append(c.broken, constraintRefusals(at, value, schema)...)
}

// heldWhenEmpty runs judge on value, a member's, but drops what it finds of
// an object the document may not hold: a struct held by value that may be
// left out, though empty it would break its members' constraints, is one its
// type leaves out when it is empty.
func (c *documentCheck) heldWhenEmpty(value any, schema *BodyFieldSchema, judge func()) {
	missing, broken := len(c.missing), len(c.broken)
	judge()
	object, ok := value.(map[string]any)
	if !ok || schema.Nullable || schema.Required || len(schema.Default) > 0 || !emptyObject(object) {
		return
	}
	c.broken = c.broken[:broken]
	kept := slices.DeleteFunc(slices.Clone(c.missing[missing:]), func(m missingMember) bool { return m.unfilled })
	c.missing = append(c.missing[:missing], kept...)
}

// requiredItself reports a member its own tag requires, not one whose
// members do.
func requiredItself(schema *BodyFieldSchema) bool {
	itself := schema.Required && len(schema.RequiredAt) == 0
	return itself
}

// declaredName is the member of members that takes the name sent, as
// encoding/json matches one: exactly, else by simple case folding.
func declaredName(members map[string]BodyFieldSchema, name string) (string, bool) {
	_, exact := members[name]
	if exact {
		return name, true
	}
	folded, found := "", false
	for declared := range members {
		if strings.EqualFold(declared, name) && (!found || declared < folded) {
			folded, found = declared, true
		}
	}
	return folded, found
}

// The kinds of value a JSON Patch path names in a document.
type namedKind int

const (
	namedField   namedKind = iota // the field itself
	namedMember                   // a struct's member
	namedEntry                    // an element of a list, or a map's value, that is a document
	namedElement                  // an element of a list of scalars, whose schema is the list's
)

// namedValue is the value a JSON Patch path names: its schema, and the level
// of the value that holds it.
type namedValue struct {
	kind   namedKind
	schema *BodyFieldSchema
	holder *documentLevel
}

// named is the value the path at names, false for one the schema document
// states no rule of.
func (c *patchCheck) named(at string) (namedValue, bool) {
	tokens := escapedTokens(at)
	column, ok := c.resolve("/" + tokens[0])
	if !ok {
		return namedValue{}, false
	}
	level := &documentLevel{schema: &column.ValueSchema}
	named := namedValue{kind: namedField, schema: &BodyFieldSchema{ValueSchema: column.ValueSchema}}
	for i, escaped := range tokens[1:] {
		held := level.schema
		named.holder = level
		switch {
		case held.Members != nil:
			member, ok := held.Members[pointerUnescaper.Replace(escaped)]
			if !ok {
				return namedValue{}, false
			}
			named.kind, named.schema = namedMember, &member
		case held.Element != nil:
			named.kind, named.schema = namedEntry, &BodyFieldSchema{ValueSchema: *held.Element}
		case held.Values != nil:
			named.kind, named.schema = namedEntry, &BodyFieldSchema{ValueSchema: *held.Values}
		case held.DataType == dataTypeArray && i == len(tokens)-2:
			named.kind = namedElement
			return named, true
		default:
			return namedValue{}, false
		}
		level = level.below(&named.schema.ValueSchema)
	}
	return named, true
}

// pointerUnescaper undoes a pointer token's escapes, each once, left to
// right.
var pointerUnescaper = strings.NewReplacer("~1", "/", "~0", "~") //nolint:gochecknoglobals // read-only

// judge holds value, which an add or a replace writes as n, to its rules.
func (n namedValue) judge(check *documentCheck, value any) {
	switch n.kind {
	case namedMember:
		check.writtenMember(value, n.schema, n.holder)
	case namedEntry:
		check.entry(value, &n.schema.ValueSchema, n.holder, "")
	case namedElement:
		if value == nil {
			return
		}
		mistyped := elementRefusal(check.at, value, &n.schema.ValueSchema)
		if mistyped == nil {
			check.broken = append(check.broken, tagRefusals(check.at, value, n.schema.Elem, &n.schema.ValueSchema)...)
		}
	case namedField:
	}
}
