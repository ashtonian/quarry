package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The checks of a write against the resource's schema document: what the
// server's parser refuses of a create, a replace, a merge patch or a JSON
// Patch, as far as the document states it, found before the request is
// sent. quarry's write corpora (testdata/create_conformance.json,
// replace_conformance.json, patch_conformance.json and
// json_patch_conformance.json) hold them to the server's code, index and
// paths.

// CheckCreate is the server's refusal of the create body, as far as s, the
// resource's schema document, states it, nil for one it takes: a body, or a
// batch of them where body encodes as an array, whose first row refused its
// refusals name (Error.Index).
//
// body is judged as it encodes. Its refusals are *Errors without a Status,
// in the server's order and joined when there are several (errors.As finds
// the first): a member a create does not write (E2091), or no field (E2076);
// a value not of its field's type, outside its enum or bounds, or that a
// member of the typed document it writes breaks a rule of (E2077, at the
// member's Path), a relation's keys (E2118, E2119); then a required member
// left out (E2090). A batch past WriteSchema.MaxRows is E2096.
//
// A member left out that has a default is the server's to fill. What s does
// not state is the server's to refuse: a member a typed document's type does
// not have, a member's own type there, the spelling of a timestamp or a UUID,
// and what only the stored rows decide.
func (s *Schema) CheckCreate(body any) error {
	sent, err := sentDocument(body)
	if err != nil {
		return err
	}
	var fields BodySchema
	if s.Create != nil {
		fields = *s.Create
	}
	check := bodyCheck{fields: fields, write: writeCreate}
	rows, batch := sent.([]any)
	if !batch {
		refused := joined(check.refusals(sent))
		return refused
	}
	for i, row := range rows {
		if s.Write != nil && s.Write.MaxRows > 0 && i >= s.Write.MaxRows {
			past := &Error{Code: CodeTooManyCreateRows, Index: &i, Message: fmt.Sprintf("a create batch holds at most %d rows", s.Write.MaxRows)}
			return past
		}
		refusals := check.refusals(row)
		if len(refusals) > 0 {
			refused := joined(atIndex(i, refusals))
			return refused
		}
	}
	return nil
}

// CheckReplace is the server's refusal of the replace body, as CheckCreate
// is a create's. A member a replace holds rather than writes
// (ReplaceSchema.Held) is not judged: the server compares it with the stored
// value.
func (s *Schema) CheckReplace(body any) error {
	sent, err := sentDocument(body)
	if err != nil {
		return err
	}
	check := bodyCheck{write: writeReplace}
	if s.Replace != nil {
		check.fields = s.Replace.BodySchema
		check.held = s.Replace.Held
	}
	refused := joined(check.refusals(sent))
	return refused
}

// CheckMergePatch is the server's refusal of the merge patch (RFC 7396)
// patch, as CheckCreate is a create's: a path no patch writes (E2076), a
// null or an operation its field does not take (E2077, E2064), a value as a
// body's is judged, and more operations than one patch may hold (E2066). An
// object merges into the stored document, so of a typed document's members
// it is judged for those it names; what it leaves out is the stored row's to
// decide.
func (s *Schema) CheckMergePatch(patch any) error {
	sent, err := sentDocument(patch)
	if err != nil {
		return err
	}
	members, ok := sent.(map[string]any)
	if !ok {
		refused := &Error{Code: CodeInvalidJSON, Message: "a merge patch is a JSON object"}
		return refused
	}
	check := newPatchCheck(s.Patch)
	operations := mergeOperations(members, 1)
	if check.maxOperations > 0 && operations > check.maxOperations {
		refused := tooManyOperations(operations, check.maxOperations)
		return refused
	}
	var refusals []*Error
	for _, name := range slices.Sorted(maps.Keys(members)) {
		refusals = append(refusals, check.member(name, members[name])...)
	}
	refused := joined(refusals)
	return refused
}

// CheckJSONPatch is the server's refusal of the JSON Patch (RFC 6902)
// operations, as CheckMergePatch is a merge patch's, each refusal naming its
// operation (Error.Index). An operation below a field is held to the rule of
// the typed document's member it names. An operation's build error
// (Operation.Err) is returned as it is.
func (s *Schema) CheckJSONPatch(operations []Operation) error {
	check := newPatchCheck(s.Patch)
	if check.maxOperations > 0 && len(operations) > check.maxOperations {
		refused := tooManyOperations(len(operations), check.maxOperations)
		return refused
	}
	var refusals []*Error
	for i, operation := range operations {
		err := operation.Err()
		if err != nil {
			return err
		}
		found, err := check.operation(operation)
		if err != nil {
			return err
		}
		refusals = append(refusals, atIndex(i, found)...)
	}
	refused := joined(refusals)
	return refused
}

// The writes a value is judged for, as a refusal names them.
const (
	writeCreate  = "create"
	writeReplace = "replace"
	writePatch   = "patch"
)

// sentDocument is body as a server decodes what it encodes to, its numbers
// exact.
func sentDocument(body any) (any, error) {
	data, err := json.Marshal(body)
	if err != nil {
		err = fmt.Errorf("encoding the body to check: %w", err)
		return nil, err
	}
	var sent any
	err = Unmarshal(data, &sent)
	if err != nil {
		err = fmt.Errorf("reading the body to check: %w", err)
		return nil, err
	}
	return sent, nil
}

// joined are refusals as one error: nil for none, the refusal alone for one.
func joined(refusals []*Error) error {
	switch len(refusals) {
	case 0:
		return nil
	case 1:
		only := refusals[0]
		return only
	}
	errs := make([]error, len(refusals))
	for i, refused := range refusals {
		errs[i] = refused
	}
	err := errors.Join(errs...)
	return err
}

// atIndex is refusals, each naming the row or operation at index.
func atIndex(index int, refusals []*Error) []*Error {
	for _, refused := range refusals {
		refused.Index = &index
	}
	return refusals
}

func tooManyOperations(got, most int) *Error {
	refused := &Error{Code: CodeTooManyOps, Message: fmt.Sprintf("a patch holds at most %d operations, got %d", most, got)}
	return refused
}

// bodyCheck judges a create's or a replace's bodies.
type bodyCheck struct {
	fields BodySchema
	held   []string
	write  string
}

// refusals are those of one body, in the server's order.
func (c bodyCheck) refusals(sent any) []*Error {
	body, ok := sent.(map[string]any)
	if !ok {
		refused := []*Error{{Code: CodeInvalidJSON, Message: fmt.Sprintf("a %s body is a JSON object", c.write)}}
		return refused
	}
	names := slices.Sorted(maps.Keys(body))
	for _, name := range names {
		if slices.Contains(c.fields.Refused, name) {
			refused := []*Error{{Code: CodeMemberNotWritable, Path: Pointer(name), Message: fmt.Sprintf("member %q is not written by a %s", name, c.write)}}
			return refused
		}
	}
	var refusals []*Error
	for _, name := range names {
		if slices.Contains(c.held, name) {
			continue
		}
		refusals = append(refusals, c.member(name, body[name])...)
	}
	if len(refusals) > 0 {
		return refusals
	}
	for _, name := range slices.Sorted(maps.Keys(c.fields.Fields)) {
		_, named := body[name]
		if c.fields.Fields[name].Required && !named {
			refused := []*Error{{Code: CodeRequiredMember, Path: Pointer(name), Message: fmt.Sprintf("a %s body must name member %q", c.write, name)}}
			return refused
		}
	}
	return nil
}

func (c bodyCheck) member(name string, value any) []*Error {
	at := Pointer(name)
	field, ok := c.fields.Fields[name]
	if !ok {
		refused := []*Error{{Code: CodePatchFieldNotFound, Path: at, Message: fmt.Sprintf("member %q is no field a %s writes", name, c.write)}}
		return refused
	}
	if value == nil {
		refused := nullRefusal(at, &field.ValueSchema)
		return refused
	}
	refusals := fieldRefusals(at, value, &field.ValueSchema, c.write, false, c.fields.MaxRelationValues)
	return refusals
}

// patchCheck judges the members and operations of patches of one resource.
type patchCheck struct {
	paths             map[string]PatchPathSchema
	patterns          []pathPattern
	maxOperations     int
	maxRelationValues int
}

func newPatchCheck(schema *PatchSchema) *patchCheck {
	if schema == nil {
		none := &patchCheck{}
		return none
	}
	check := &patchCheck{
		paths: schema.Paths, patterns: patternsOf(schema.Paths),
		maxOperations: schema.MaxOperations, maxRelationValues: schema.MaxRelationValues,
	}
	return check
}

// member is a merge patch's member name, whose value is value.
func (c *patchCheck) member(name string, value any) []*Error {
	at := Pointer(name)
	path, ok := c.resolve(at)
	if !ok {
		refused := pathNotFound(at)
		return refused
	}
	if value != nil {
		if !slices.Contains(path.AllowedOps, patchReplace) {
			refused := operationNotAllowed(patchReplace, at, "")
			return refused
		}
		refusals := fieldRefusals(at, value, &path.ValueSchema, writePatch, true, c.maxRelationValues)
		return refusals
	}
	refusals := nullRefusal(at, &path.ValueSchema)
	if len(refusals) > 0 {
		return refusals
	}
	if path.Required {
		refused := operationNotAllowed(patchRemove, at, requiredOnPatch)
		return refused
	}
	// A relation's null is the clear, a replace with no keys.
	op := patchRemove
	if path.Relation {
		op = patchReplace
	}
	if !slices.Contains(path.AllowedOps, op) {
		refused := operationNotAllowed(op, at, "")
		return refused
	}
	return nil
}

// Why a patch may not clear a field.
const (
	requiredOnPatch  = "the field is required on patch, so a patch can neither remove it nor set it to null"
	clearNeedsRemove = "a null clears the field, which its operations allow no remove of"
)

// operation is one JSON Patch operation's refusals.
func (c *patchCheck) operation(operation Operation) ([]*Error, error) {
	path, refusals := c.target(operation.op, operation.path)
	if len(refusals) > 0 || path == nil {
		return refusals, nil
	}
	var value any
	if len(operation.value) > 0 {
		err := Unmarshal(operation.value, &value)
		if err != nil {
			err = fmt.Errorf("reading the value of the %s of %s to check: %w", operation.op, operation.path, err)
			return nil, err
		}
	}
	switch operation.op {
	case patchAdd, patchReplace:
		refusals = c.written(operation, path, value)
	case patchArrayAppend:
		refusals = c.appended(operation.path, value)
	case patchRemove:
		if path.Relation {
			refusals = membershipRefusals(operation.path, value, &path.ValueSchema, c.maxRelationValues)
		} else {
			refusals = c.removed(operation.path)
		}
	case patchMove:
		source, found := c.target(patchRemove, operation.from)
		refusals = found
		if len(found) == 0 && source != nil {
			refusals = c.removed(operation.from)
		}
	}
	return refusals, nil
}

// target is the schema of the path op is on, nil with no refusal for a path
// that is no JSON Pointer, whose refusal is the server's.
func (c *patchCheck) target(op, at string) (*PatchPathSchema, []*Error) {
	if at != "" && !strings.HasPrefix(at, "/") {
		return nil, nil
	}
	path, ok := c.resolve(at)
	if !ok {
		refused := pathNotFound(at)
		return nil, refused
	}
	if !slices.Contains(path.AllowedOps, op) {
		refused := operationNotAllowed(op, at, "")
		return nil, refused
	}
	return path, nil
}

// written are the refusals of value, which an add or a replace writes whole.
func (c *patchCheck) written(operation Operation, path *PatchPathSchema, value any) []*Error {
	at := operation.path
	segments := strings.Count(at, "/")
	if segments > 1 {
		refusals := c.memberWritten(at, path, value)
		return refusals
	}
	if value != nil {
		refusals := fieldRefusals(at, value, &path.ValueSchema, writePatch, false, c.maxRelationValues)
		return refusals
	}
	if path.Relation {
		return nil
	}
	refusals := nullRefusal(at, &path.ValueSchema)
	if len(refusals) > 0 {
		return refusals
	}
	if !slices.Contains(path.AllowedOps, patchRemove) {
		refusals = operationNotAllowed(operation.op, at, clearNeedsRemove)
	} else if path.Required {
		refusals = operationNotAllowed(operation.op, at, requiredOnPatch)
	}
	return refusals
}

// memberWritten are the refusals of value written at at, below a field: what
// path, the schema of the path itself, states, then the rule of the member
// of the field's typed document it names.
func (c *patchCheck) memberWritten(at string, path *PatchPathSchema, value any) []*Error {
	var refusals []*Error
	if value != nil {
		refused := typeRefusal(at, value, &path.ValueSchema)
		if refused != nil {
			refusals = append(refusals, refused)
			return refusals
		}
		refusals = constraintRefusals(at, value, &path.ValueSchema)
	}
	named, ok := c.named(at)
	if !ok {
		return refusals
	}
	check := newDocumentCheck(at, writePatch)
	named.judge(check, value)
	refusals = append(refusals, check.refusals()...)
	return refusals
}

// appended are the refusals of value, which an array_append adds to the list
// at at: a native array's element, or a typed document's list's.
func (c *patchCheck) appended(at string, value any) []*Error {
	named, ok := c.named(at)
	if !ok || value == nil {
		return nil
	}
	list := &named.schema.ValueSchema
	if list.DataType != dataTypeArray {
		return nil
	}
	refused := elementRefusal(at, value, list)
	if refused != nil {
		refusals := []*Error{refused}
		return refusals
	}
	refusals := tagRefusals(at, value, list.Elem, list)
	return refusals
}

// removed are the refusals of a remove of the value at at: a member its
// document requires on patch cannot be removed. A field's own remove is one
// its operations allow.
func (c *patchCheck) removed(at string) []*Error {
	named, ok := c.named(at)
	if !ok || named.kind != namedMember || !requiredItself(named.schema) {
		return nil
	}
	refused := invalidValue(at, "%q is required on patch, so it cannot be removed", at)
	refusals := []*Error{refused}
	return refusals
}

func pathNotFound(at string) []*Error {
	refused := []*Error{{Code: CodePatchFieldNotFound, Path: at, Message: fmt.Sprintf("path %q is not patchable", at)}}
	return refused
}

func operationNotAllowed(op, at, why string) []*Error {
	message := fmt.Sprintf("operation %q is not allowed on path %q", op, at)
	if why != "" {
		message += ": " + why
	}
	refused := []*Error{{Code: CodeOpNotAllowed, Path: at, Message: message}}
	return refused
}

// fieldRefusals are those of value, not null, which write gives the field at
// at, whose schema is schema: a merge patch's member where merges.
func fieldRefusals(at string, value any, schema *ValueSchema, write string, merges bool, maxRelationValues int) []*Error {
	if schema.Relation {
		refusals := membershipRefusals(at, value, schema, maxRelationValues)
		return refusals
	}
	refused := typeRefusal(at, value, schema)
	if refused != nil {
		refusals := []*Error{refused}
		return refusals
	}
	check := newDocumentCheck(at, write)
	object, isObject := value.(map[string]any)
	root := &documentLevel{schema: schema}
	if merges && isObject {
		check.merge(object, root, "")
	} else {
		check.whole(value, root, "")
	}
	refusals := check.refusals()
	if len(check.resized) > 0 {
		// The server refuses an array it cannot read before any constraint.
		return refusals
	}
	refusals = append(refusals, constraintRefusals(at, value, schema)...)
	return refusals
}

// mergeOperations counts a merge patch's operations as the server does: its
// members, and each object below them.
func mergeOperations(object map[string]any, depth int) int {
	operations := 0
	for _, value := range object {
		nested, ok := value.(map[string]any)
		if depth == 1 || ok {
			operations++
		}
		if ok {
			operations += mergeOperations(nested, depth+1)
		}
	}
	return operations
}
