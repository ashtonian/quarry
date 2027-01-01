package patch

import (
	"bytes"
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/exactjson"
	"github.com/ashtonian/quarry/internal/reqbody"
	"github.com/ashtonian/quarry/quarryerr"
)

// Parser parses and validates JSON Patch documents.
type Parser struct {
	schema  *PatchSchema
	config  *core.ParserConfig
	decoder core.JSONDecoder
	parse   parseConfig
}

// NewParser creates a new patch Parser, which parses under opts.
func NewParser(schema *PatchSchema, config *core.ParserConfig, opts ...ParseOption) *Parser {
	config = config.Effective()
	parser := &Parser{schema: schema, config: config, decoder: config.Decoder(), parse: newParseConfig(opts)}
	return parser
}

// RawPatchOp is a decoded patch operation. Used directly by [Parser.ParseOps]
// for non-JSON inputs, and internally by [Parser.Parse] after JSON decoding.
type RawPatchOp struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	From  string `json:"from,omitempty"`
	Value any    `json:"value,omitempty"`
	// HasValue reports that the operation carried a value member, so an
	// explicit null is told from no value at all. Parse sets it; a caller of
	// ParseOps sets it for a null value — a non-nil Value implies it.
	HasValue bool `json:"-"`
}

// The members of an RFC 6902 operation object, which RawPatchOp's json tags
// also spell, for the operations patch reads and writes as maps: a struct
// field cannot tell a missing value from a null one.
const (
	memberOp    = "op"
	memberPath  = "path"
	memberFrom  = "from"
	memberValue = "value"
)

// present reports whether op carried a value member.
func (r RawPatchOp) present() bool {
	present := r.HasValue || r.Value != nil
	return present
}

// ParseOps validates pre-decoded patch operations against the schema.
// Use this when the input has already been decoded from a non-JSON format
// (protobuf, msgpack, YAML, etc.).
func (p *Parser) ParseOps(ops []RawPatchOp) (*ParsedPatch, error) {
	if p.schema == nil {
		return nil, errNoSchema
	}
	validateOps, err := p.validateOps(ops, operationPatch, true)
	return validateOps, err
}

// ParseMembers validates ops as the members of one document written whole
// over a stored row, a replace body's, each operation writing one member:
// as ParseOps validates them, but a refusal names its member's path alone,
// with no index, and MaxOperations does not bound them, since the document
// holds no operations a client could count: its members are the schema's.
func (p *Parser) ParseMembers(ops []RawPatchOp) (*ParsedPatch, error) {
	if p.schema == nil {
		return nil, errNoSchema
	}
	members, err := p.validateOps(ops, operationReplace, false)
	return members, err
}

// ParseCreateMembers validates raw as the members of a new row's document,
// a create body's, each written whole into its field: as Parser.ParseMembers
// validates a replace's members, each a replace of its field with the
// member's value, so a document is stored as its type writes it, and a
// relation's memberships are exactly the keys given. A null clears
// nothing stored, so it needs no remove. A refusal names its member's path
// alone, and MaxOperations does not bound the members, since the document
// holds no operations a client could count: its members are the schema's.
func ParseCreateMembers(raw map[string]any, schema *PatchSchema, config *core.ParserConfig) (*ParsedPatch, error) {
	if schema == nil {
		return nil, errNoSchema
	}
	if raw == nil {
		err := quarryerr.NewError(quarryerr.CodeInvalidJSON, "a document's members are an object")
		return nil, err
	}
	ops := memberReplaces(raw)
	members, err := NewParser(schema, config).validateOps(ops, operationCreate, false)
	return members, err
}

// ParsePatchMembers validates raw as the members a patch writes, each whole:
// a replace of its field with the member's value, so an object replaces the
// document the field holds, where a merge patch's merges into it
// (ParseMergePatchMap). A null clears the field, which takes remove, as every
// clear a patch makes. A refusal names its member's path alone, and
// MaxOperations does not bound the members, since they are the schema's, each
// once.
func ParsePatchMembers(raw map[string]any, schema *PatchSchema, config *core.ParserConfig) (*ParsedPatch, error) {
	if schema == nil {
		return nil, errNoSchema
	}
	if raw == nil {
		err := quarryerr.NewError(quarryerr.CodeInvalidJSON, "a patch's members are an object")
		return nil, err
	}
	ops := memberReplaces(raw)
	members, err := NewParser(schema, config).validateOps(ops, operationPatch, false)
	return members, err
}

// memberReplaces are the replaces that write each member of raw whole, in
// member order.
func memberReplaces(raw map[string]any) []RawPatchOp {
	ops := make([]RawPatchOp, 0, len(raw))
	for _, name := range corebase.SortedKeys(raw) {
		ops = append(ops, RawPatchOp{Op: string(PatchOpReplace), Path: core.FormatPointer(name), Value: raw[name], HasValue: true})
	}
	return ops
}

// writeOperation is the write a parse serves, one of core's
// WriteOperations, which a document member's default and required tags are
// scoped to: a patch, whose operations (a JSON Patch document's, or a merge
// patch's members) its client counts and orders; a replace, whose members
// each write their field whole over the stored row (ParseMembers); or a
// create, whose members each write their field whole into a new row,
// where a null clears nothing stored (ParseCreateMembers). A value written
// whole is resolved for its operation (resolveDocument).
type writeOperation = core.WriteOperations

const (
	operationPatch   = core.WritePatch
	operationReplace = core.WriteReplace
	operationCreate  = core.WriteCreate
)

// Parse validates and parses a JSON Patch document from JSON bytes.
func (p *Parser) Parse(body []byte) (*ParsedPatch, error) {
	if p.schema == nil {
		return nil, errNoSchema
	}
	if p.config.MaxInputSize > 0 && len(body) > p.config.MaxInputSize {
		err := reqbody.TooLarge("patch", p.config.MaxInputSize)
		return nil, err
	}

	// Operations are decoded as objects first, with the configured decoder, which keeps
	// numbers exact, to learn which members are present:
	// a struct field cannot tell a missing "value" from "value": null.
	var docs []map[string]any
	decodeErr := p.decoder.Decode(body, &docs)
	if decodeErr != nil {
		err := reqbody.Undecoded(p.decoder, body, "a JSON Patch is a JSON array of operations", decodeErr)
		return nil, err
	}
	if docs == nil {
		err := quarryerr.NewError(quarryerr.CodeInvalidJSON, "JSON Patch must be an array of operations")
		return nil, err
	}
	ops := make([]RawPatchOp, len(docs))
	for i, doc := range docs {
		op, err := rawOpFrom(doc, i)
		if err != nil {
			return nil, err
		}
		ops[i] = op
	}
	validateOps, err := p.validateOps(ops, operationPatch, true)
	return validateOps, err
}

// rawOpFrom reads one decoded JSON Patch operation object.
func rawOpFrom(doc map[string]any, i int) (RawPatchOp, error) {
	var op RawPatchOp
	for _, m := range []struct {
		name string
		dst  *string
	}{{memberOp, &op.Op}, {memberPath, &op.Path}, {memberFrom, &op.From}} {
		v, ok := doc[m.name]
		if !ok {
			continue
		}
		s, isString := v.(string)
		if !isString {
			err := quarryerr.NewError(quarryerr.CodeInvalidJSON, fmt.Sprintf("member %q of the operation at index %d must be a string", m.name, i),
				quarryerr.WithIndex(i))
			return op, err
		}
		*m.dst = s
	}
	op.Value, op.HasValue = doc[memberValue]
	return op, nil
}

// validateOps validates ops, the operations of a write serving operation.
// counted marks the operations of a JSON Patch document, which its client
// counts and orders: MaxOperations bounds them, and each refusal names its
// operation's index. A document's members are neither, so a refusal names a
// member's path alone.
func (p *Parser) validateOps(ops []RawPatchOp, operation writeOperation, counted bool) (*ParsedPatch, error) {
	if counted && p.schema.MaxOperations > 0 && len(ops) > p.schema.MaxOperations {
		err := quarryerr.NewError(quarryerr.CodeTooManyOps, fmt.Sprintf("too many operations: %d exceeds maximum %d", len(ops), p.schema.MaxOperations))
		return nil, err
	}

	result := &ParsedPatch{
		operations: make([]*PatchOperation, 0, len(ops)),
		schema:     p.schema,
		indexed:    counted,
	}

	var failures operationErrors
	written := wholeWrites{}
	for i, raw := range ops {
		at := position{index: i, indexed: counted}
		parsed, findings, err := p.validateOperation(raw, at, operation, written)
		if err != nil {
			failures.refuse(err)
			continue
		}
		written.note(parsed)
		result.operations = append(result.operations, parsed)
		result.findings = append(result.findings, findings...)
		failures.keep(findings)
	}
	err := failures.refusal()
	if err != nil {
		return nil, err
	}

	result.affected = affectedPaths(result.operations)

	return result, nil
}

// position names an operation in the refusals of its validation: by its
// index in a JSON Patch document, or by its path alone for a member of a
// document a replace writes whole (ParseMembers).
type position struct {
	index   int
	indexed bool
}

// phrase names the operation in a message: " at index i", or "" for a
// member.
func (at position) phrase() string {
	if !at.indexed {
		return ""
	}
	phrase := fmt.Sprintf(" at index %d", at.index)
	return phrase
}

// options are opts and, for an operation of a JSON Patch document, its
// index.
func (at position) options(opts ...quarryerr.ErrorOption) []quarryerr.ErrorOption {
	if !at.indexed {
		return opts
	}
	options := append(slices.Clone(opts), quarryerr.WithIndex(at.index))
	return options
}

// validateOperation validates raw, the operation at of a write serving
// operation, the columns the patch's earlier operations write whole being
// written, and returns it with the findings a parse under WithFindings
// keeps of it.
func (p *Parser) validateOperation(raw RawPatchOp, at position, operation writeOperation, written wholeWrites) (*PatchOperation, []Finding, error) {
	if !isValidPatchOp(raw.Op) {
		err := quarryerr.NewError(quarryerr.CodeInvalidPatchOp, fmt.Sprintf("invalid operation '%s'%s", raw.Op, at.phrase()),
			at.options()...)
		return nil, nil, err
	}
	op := PatchOp(raw.Op)
	if opTakesValue(op) && !raw.present() {
		// RFC 6902 §4.1, §4.3, §4.6: add, replace and test carry a
		// value (as array_append carries its element); without one an
		// operation is malformed, not a clear.
		err := quarryerr.NewError(quarryerr.CodeInvalidPatchOp, fmt.Sprintf("'value' required for %s%s", raw.Op, at.phrase()),
			at.options(quarryerr.WithPath(raw.Path))...)
		return nil, nil, err
	}

	pathSchema, depth, err := p.resolvePath(raw.Path, at)
	if err != nil {
		return nil, nil, err
	}

	// An operation carries only the value it writes: a remove writes null
	// whatever value a client attached, and a move or copy writes its
	// source's. A relation's remove names the members it removes.
	var value any
	if opTakesValue(op) || (pathSchema.Relation != nil && op == PatchOpRemove) {
		value = normalizeNilPointer(raw.Value)
	}
	// A column whose type writes itself has no members to walk unless it
	// is declared JSON, so it is refused before the type is read.
	err = written.belowText(p.schema, raw.Path)
	if err != nil {
		refused := invalidMember(raw.Path, at, err)
		return nil, nil, refused
	}
	checker, memberErr := p.checkerOf(op, raw.Path, depth)
	supplied := value
	value, _, failures := checker.check(pathSchema, op, value, depth, false, operation)
	if refusesOutright(pathSchema, op, failures) {
		err = operationFailures(failures, op, raw.Path, at)
		return nil, nil, err
	}
	array, element, appendFailures := p.arrayEnd(checker, op, raw.Path, supplied)
	failures = append(failures, unnamed(appendFailures, failures)...)
	if p.parse.refuses(pathSchema, op, failures) {
		err = operationFailures(failures, op, raw.Path, at)
		return nil, nil, err
	}
	if memberErr != nil {
		invalid := invalidMember(raw.Path, at, memberErr)
		return nil, nil, invalid
	}
	findings := findingsOf(failures, at.index, op, raw.Path, at)

	var fromSchema *PathSchema
	var fromEmptiable [][]string
	if op == PatchOpMove || op == PatchOpCopy {
		if raw.From == "" {
			newErrorErr := quarryerr.NewError(quarryerr.CodeInvalidPatchOp, fmt.Sprintf("'from' required for %s%s", raw.Op, at.phrase()),
				at.options(quarryerr.WithPath(raw.Path))...)
			return nil, nil, newErrorErr
		}
		// The source must itself be a schema path: move/copy read it, and
		// an unlisted source would expose a field the schema never made
		// patchable.
		var from *PathSchema
		var fromDepth int
		from, fromDepth, err = p.resolvePath(raw.From, at)
		if err != nil {
			return nil, nil, err
		}
		if op == PatchOpMove && isBelow(raw.Path, raw.From) {
			malformed := quarryerr.NewError(quarryerr.CodeInvalidPatchOp, fmt.Sprintf("move from '%s' to '%s'%s: a location cannot be moved into one of its children", raw.From, raw.Path, at.phrase()),
				at.options(quarryerr.WithPath(raw.Path))...)
			return nil, nil, malformed
		}
		err = written.belowText(p.schema, raw.From)
		if err != nil {
			refused := quarryerr.NewError(quarryerr.CodePatchValueInvalid, fmt.Sprintf("%s from '%s' to '%s'%s: %v", op, raw.From, raw.Path, at.phrase(), err),
				at.options(quarryerr.WithPath(raw.Path), quarryerr.WithCause(err))...)
			return nil, nil, refused
		}
		if op == PatchOpMove {
			var removed []Finding
			removed, fromEmptiable, err = p.removedSource(raw, from, fromDepth, at, operation)
			if err != nil {
				return nil, nil, err
			}
			findings = append(findings, removed...)
		}
		err = checkTransfer(from, fromDepth, pathSchema, depth)
		if err != nil {
			refused := quarryerr.NewError(quarryerr.CodePatchValueInvalid, fmt.Sprintf("%s from '%s' to '%s'%s: %v", op, raw.From, raw.Path, at.phrase(), err),
				at.options(quarryerr.WithPath(raw.Path), quarryerr.WithCause(err))...)
			return nil, nil, refused
		}
		fromSchema = from
	}
	parsed := &PatchOperation{Op: op, Path: raw.Path, From: raw.From, Value: value, Schema: pathSchema, fromSchema: fromSchema, array: array, element: element, fromEmptiable: fromEmptiable}
	if fromSchema != nil {
		parsed.destination = checker.member
	}
	if op == PatchOpRemove && checker.member != nil {
		parsed.emptiable = checker.member.emptiable()
	}
	return parsed, findings, nil
}

// isBelow reports whether path, a JSON Pointer, addresses a location below
// parent's. In a pointer a "/" separates tokens and nothing else, and each
// name escapes one way, so the text decides it.
func isBelow(path, parent string) bool {
	below := strings.HasPrefix(path, parent+"/")
	return below
}

// checkerOf is the checker of an operation at path, depth tokens deep: one
// that holds a member of a field's typed document to the document's type
// (typedMemberAt), with the error of a path that type refuses, which is
// reported after what the checks find, as a value the path's schema
// refuses would be. An array_append's member is the element it adds.
func (p *Parser) checkerOf(op PatchOp, path string, depth int) (valueChecker, error) {
	checker := newValueChecker(p.schema, p.config)
	if depth <= 1 {
		return checker, nil
	}
	var memberErr error
	checker.member, memberErr = typedMemberAt(p.schema, path)
	if op == PatchOpArrayAppend && checker.member != nil {
		checker.member, memberErr = appendedMember(p.schema, path, checker.member)
	}
	return checker, memberErr
}

// invalidMember is the refusal of the operation at, of path below a field,
// whose typed document holds no such member as err says.
func invalidMember(path string, at position, err error) *quarryerr.Error {
	member, reason := unknownMemberAt(path, err)
	invalid := quarryerr.NewError(quarryerr.CodePatchValueInvalid, fmt.Sprintf("invalid member '%s'%s: %s", member, at.phrase(), reason),
		at.options(quarryerr.WithPath(member), quarryerr.WithCause(err))...)
	return invalid
}

// unknownMemberAt is the pointer of the member err refuses path for, and
// why: the first one the field's type declares none for (typedMemberAt),
// which may be above the one path names, and path itself for any other
// refusal.
func unknownMemberAt(path string, err error) (string, string) {
	unfit, located := unfitOf(err)
	tokens, parseErr := core.ParsePointer(path)
	if !located || parseErr != nil || len(tokens) == 0 {
		reason := err.Error()
		return path, reason
	}
	unknown := unfit.misfits[0]
	member := core.FormatPointer(tokens[0]) + unknown.below.pointer()
	return member, unknown.reason
}

// removedSource holds the source of raw, a move, which removes it (RFC 6902
// §4.4), at from, fromDepth tokens deep, to what a remove of it is held to
// (valueChecker.check): its field allows remove, holds null, is not
// required on patch and its validators take null, and a member of a typed
// document is one the document's type may lose (typedMember.removal). Each
// failure is the remove's, saying the move makes it, and those that are
// findings stay on a parse WithFindings, by the source's path. It returns
// them, and what the remove may leave empty that the type leaves out when
// it is empty (typedMember.emptiable).
func (p *Parser) removedSource(raw RawPatchOp, from *PathSchema, fromDepth int, at position, operation writeOperation) ([]Finding, [][]string, error) {
	checker, memberErr := p.checkerOf(PatchOpMove, raw.From, fromDepth)
	_, _, failures := checker.check(from, PatchOpRemove, nil, fromDepth, false, operation)
	failures = movedAway(failures, raw.Path)
	if p.parse.refuses(from, PatchOpRemove, failures) {
		err := operationFailures(failures, PatchOpMove, raw.From, at)
		return nil, nil, err
	}
	if memberErr != nil {
		invalid := invalidMember(raw.From, at, memberErr)
		return nil, nil, invalid
	}
	findings := findingsOf(failures, at.index, PatchOpMove, raw.From, at)
	if checker.member == nil {
		return findings, nil, nil
	}
	emptiable := checker.member.emptiable()
	return findings, emptiable, nil
}

// movedAway is failures, those of the remove a move to path makes of its
// source, each saying the move makes it.
func movedAway(failures []stepFailure, path string) []stepFailure {
	moved := make([]stepFailure, len(failures))
	for i, f := range failures {
		if f.cause == nil {
			f.cause = fmt.Errorf("the move to '%s' removes it, which its operations do not allow", path)
		} else {
			f.cause = fmt.Errorf("the move to '%s' removes it: %w", path, f.cause)
		}
		moved[i] = f
	}
	return moved
}

// operationFailures frames the failures of the operation at, an op of
// path, as the parsers report them: the first maxOperationFailures, the
// first of them carrying how many there were.
func operationFailures(failures []stepFailure, op PatchOp, path string, at position) error {
	failures = boundFailures(failures)
	errs := make([]error, len(failures))
	for j, f := range failures {
		errs[j] = operationFailure(f, op, path, at)
	}
	err := errors.Join(errs...)
	return err
}

// operationFailure frames f, a failure of the operation at, an op of path,
// by the pointer of what it is the failure of (stepFailure.of).
func operationFailure(f stepFailure, op PatchOp, path string, at position) *quarryerr.Error {
	if f.code == quarryerr.CodeOpNotAllowed && f.cause != nil {
		failure := quarryerr.NewError(f.code, fmt.Sprintf("operation '%s' not allowed on path '%s'%s: %v", op, path, at.phrase(), f.cause),
			at.options(quarryerr.WithPath(path))...)
		return failure
	}
	if f.code == quarryerr.CodeOpNotAllowed {
		failure := quarryerr.NewError(f.code, fmt.Sprintf("operation '%s' not allowed on path '%s'%s", op, path, at.phrase()),
			at.options(quarryerr.WithPath(path))...)
		return failure
	}
	failure := valueFailure(f, f.of(op, path), at)
	return failure
}

// valueFailure frames f, the failure of a value the operation at writes, by
// where, the pointer of what it is the failure of.
func valueFailure(f stepFailure, where string, at position) *quarryerr.Error {
	failure := quarryerr.NewError(f.code, fmt.Sprintf("invalid value for path '%s'%s: %v", where, at.phrase(), f.cause),
		f.options(at.options(quarryerr.WithPath(where))...)...)
	return failure
}

// unnamed are the failures whose cause named does not report already, by
// its text: an add at an array's end is held to its element's path and to
// the array's, which may declare one constraint.
func unnamed(failures, named []stepFailure) []stepFailure {
	kept := slices.DeleteFunc(slices.Clone(failures), func(f stepFailure) bool {
		repeated := slices.ContainsFunc(named, func(n stepFailure) bool {
			same := f.cause != nil && n.cause != nil && f.cause.Error() == n.cause.Error()
			return same
		})
		return repeated
	})
	return kept
}

// operationErrors gathers what a parse reports of its operations, in their
// order. Findings alone refuse nothing; beside a refusal they are reported
// with it, as a parse without WithFindings reports them.
type operationErrors struct {
	errs    []error
	refused bool
}

func (e *operationErrors) refuse(err error) {
	e.errs = append(e.errs, err)
	e.refused = true
}

func (e *operationErrors) keep(findings []Finding) {
	errs := make([]error, len(findings))
	for i, f := range findings {
		errs[i] = f.Err
	}
	err := errors.Join(errs...)
	if err != nil {
		e.errs = append(e.errs, err)
	}
}

// refusal is the parse's error, nil when no operation was refused.
func (e *operationErrors) refusal() error {
	if !e.refused {
		return nil
	}
	err := errors.Join(e.errs...)
	return err
}

// arrayEnd is, for an add at the end of a native array field (RFC 6902's
// "-": "/tags/-"), the field's path schema and the value as an array_append
// of the field takes it: normalized as the field's element and held to the
// field's validators. The add is that append, and compiles to it. The path
// the add resolved to, the element's, allows it and validates it too, as
// for any add. Nil for any other operation. The element comes with the
// failures of the constraints it breaks (valueChecker.check).
func (p *Parser) arrayEnd(checker valueChecker, op PatchOp, path string, value any) (*PathSchema, any, []stepFailure) {
	if op != PatchOpAdd {
		return nil, nil, nil
	}
	tokens, err := core.ParsePointer(path)
	if err != nil || len(tokens) != 2 || tokens[1] != "-" {
		return nil, nil, nil
	}
	array, ok := p.schema.pathSet().resolve(core.FormatPointer(tokens[0]))
	if !ok || array.Relation != nil || array.DataType != core.FieldTypeArray {
		return nil, nil, nil
	}
	element, failures := checker.appendedElement(array, value)
	return array, element, failures
}

// resolvePath validates a JSON Pointer (RFC 6901 syntax, valid UTF-8
// without U+0000, depth within ParserConfig.MaxDepth) and returns its
// schema entry and token count.
func (p *Parser) resolvePath(path string, at position) (*PathSchema, int, error) {
	tokens, err := core.ParsePointer(path)
	if err == nil {
		// SQL binds a member's tokens as text (a jsonb path).
		err = corevalue.CheckText(path)
	}
	if err != nil {
		err = quarryerr.NewError(quarryerr.CodeInvalidPatchOp, fmt.Sprintf("invalid path%s: %v", at.phrase(), err),
			at.options(quarryerr.WithPath(path), quarryerr.WithCause(err))...)
		return nil, 0, err
	}
	if len(tokens) == 0 {
		err = quarryerr.NewError(quarryerr.CodePatchFieldNotFound, fmt.Sprintf("path%s targets the whole document; patch a field instead", at.phrase()),
			at.options(quarryerr.WithPath(path))...)
		return nil, 0, err
	}
	if len(tokens) > p.config.MaxDepth {
		err = quarryerr.NewError(quarryerr.CodeDepthExceeded, fmt.Sprintf("path '%s'%s has %d segments; maximum is %d", path, at.phrase(), len(tokens), p.config.MaxDepth),
			at.options(quarryerr.WithPath(path))...)
		return nil, 0, err
	}
	ps, err := matchPath(p.schema, path)
	if err != nil {
		err = quarryerr.NewError(quarryerr.CodePatchFieldNotFound, fmt.Sprintf("path '%s'%s: %v", path, at.phrase(), err),
			at.options(quarryerr.WithPath(path), quarryerr.WithCause(err))...)
		return nil, 0, err
	}
	n := len(tokens)
	return ps, n, nil
}

func matchPath(schema *PatchSchema, path string) (*PathSchema, error) {
	ps, ok := schema.pathSet().resolve(path)
	if ok {
		return ps, nil
	}
	err := errors.New("path not allowed")
	return nil, err
}

func isValidPatchOp(op string) bool {
	isValidOp := IsValidOp(PatchOp(op))
	return isValidOp
}

// opTakesValue reports whether op consumes the raw.Value field and so
// should run the field-level value validators. RFC 6902 add / replace
// / test all take a value; remove drops the column to NULL; move /
// copy take a `from` path. The extension array_append takes a
// scalar value (the single element to append) and is validator-eligible.
func opTakesValue(op PatchOp) bool {
	switch op {
	case PatchOpReplace, PatchOpAdd, PatchOpTest, PatchOpArrayAppend:
		return true
	}
	return false
}

// checkTransfer refuses a move or a copy, from from, fromDepth tokens
// deep, to to, toDepth deep, whose source holds a value the destination
// does not: both write the source's value into the destination, so two
// fields must hold one type in one wire form. Members inside JSON
// documents carry no static type and are checked when the patched document
// decodes. A move's removal of its source is held as a remove of it
// (Parser.removedSource).
func checkTransfer(from *PathSchema, fromDepth int, to *PathSchema, toDepth int) error {
	fields := fromDepth == 1 && toDepth == 1
	matched := fields && from.GoType != nil && to.GoType != nil && valueType(from.GoType) != valueType(to.GoType)
	if matched {
		mismatch := transferMismatch(from, to)
		return mismatch
	}
	if fields && from.Wire != to.Wire {
		// The document holds each in its own wire form; the value would not
		// decode into the other.
		mismatch := fmt.Errorf("the source travels as %s, the destination as %s", wireName(from.Wire), wireName(to.Wire))
		return mismatch
	}
	return nil
}

// wireName describes a wire form for messages.
func wireName(w core.Wire) string {
	if w == core.WireString {
		return "a JSON string holding it"
	}
	return "its JSON type"
}

// valueType is the type a field's non-null value has: pointers stripped.
func valueType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// normalizeNilPointer gives typed nil pointers the same null contract as
// explicit JSON null, without stripping nonnil pointer methods or changing
// map and slice encoding semantics.
func normalizeNilPointer(v any) any {
	value := reflect.ValueOf(v)
	var seen map[any]struct{}
	for value.IsValid() && (value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface) {
		if value.IsNil() {
			return nil
		}
		next := value.Elem()
		matched := next.Kind() != reflect.Pointer && next.Kind() != reflect.Interface
		if matched {
			return v
		}
		kind := value.Kind()
		if kind == reflect.Pointer {
			pointer := value.Interface()
			_, cycle := seen[pointer]
			if cycle {
				return v
			}
			if seen == nil {
				seen = make(map[any]struct{})
			}
			seen[pointer] = struct{}{}
		}
		value = next
	}
	return v
}

// columnValue is v, a value written depth path tokens deep at ps, as the
// field's column holds it: a nullable wrapper a Go caller gives
// (core.NullWrapperOf) is the value it holds, nil while it is NULL. A
// column declared JSON holds the wrapper's own JSON, as a document's member
// does.
func columnValue(ps *PathSchema, v any, depth int) any {
	if depth != 1 || ps.Relation != nil || ps.SQLType.IsJSON() {
		return v
	}
	held, err := core.Deref(v)
	if err != nil || held == nil {
		return v // a chain of pointers normalization refuses, or a null it reads
	}
	rv := reflect.ValueOf(held)
	w, wrapped := core.NullWrapperOf(rv.Type())
	if !wrapped {
		return v
	}
	value, valid := w.Held(rv)
	if !valid {
		return nil
	}
	column := value.Interface()
	return column
}

// transferMismatch is why a move or a copy from from to to is refused for
// their types, in the schema document's terms: each field's data type, and
// for two of one data type that they hold different values.
func transferMismatch(from, to *PathSchema) error {
	if from.DataType != to.DataType {
		mismatch := fmt.Errorf("the source's data type is %s, the destination's %s", from.DataType, to.DataType)
		return mismatch
	}
	mismatch := fmt.Errorf("the source and the destination are both %s, of types that hold different values", from.DataType)
	return mismatch
}

// checkNullability rejects writing null into, or removing, a field whose Go
// type cannot hold null: SQL would store NULL into a non-nullable column (or
// fail to scan it back) while a patch applied to the Go value stored its
// zero value.
// Nested paths address members inside a JSON value, not the field itself;
// relation paths use remove as a membership verb.
func checkNullability(ps *PathSchema, op PatchOp, value any, depth int) error {
	if depth != 1 || ps.Relation != nil || ps.Nullable() {
		return nil
	}
	clears := clearsField(op, value)
	if !clears {
		return nil
	}
	reason := "field is not nullable"
	if mustHoldElement(ps.GoType, ps.Bounds) {
		reason = fmt.Sprintf("field cannot be cleared to an empty array (minitems %d)", *ps.Bounds.MinItems)
	}
	if op == PatchOpRemove {
		reason += " and cannot be removed"
	}
	if mustHoldElement(ps.GoType, ps.Bounds) {
		err := newConstraintError(core.ConstraintMinItems, strconv.Itoa(*ps.Bounds.MinItems), reason)
		return err
	}
	err := &nullError{reason: reason}
	return err
}

// clearsField reports whether op writes NULL to the field it reaches: a
// remove, or a replace or an add of null.
func clearsField(op PatchOp, value any) bool {
	if op == PatchOpRemove {
		return true
	}
	clears := value == nil && (op == PatchOpReplace || op == PatchOpAdd)
	return clears
}

// clearsStored reports whether op, of a value at depth, clears the stored
// value of the field ps by a spelling other than remove: a replace or an
// add of null at the field itself. A relation's null names its
// memberships, and a document member's null is a JSON null within it.
func clearsStored(ps *PathSchema, op PatchOp, value any, depth int) bool {
	if depth != 1 || ps.Relation != nil || op == PatchOpRemove {
		return false
	}
	clears := clearsField(op, value)
	return clears
}

// checkItems refuses an array a replace or add sets whole outside the path's
// element counts. Clearing a path that must hold an element is refused as a
// null (Nullable). An element added, appended or removed, and an array moved
// or copied in, change an array the parser does not see; the store counts
// those.
func checkItems(ps *PathSchema, op PatchOp, value any, depth int) error {
	b := ps.Bounds
	if depth != 1 || !b.CountsItems() || ps.Relation != nil || (op != PatchOpReplace && op != PatchOpAdd) {
		return nil
	}
	array := reflect.ValueOf(value)
	kind := array.Kind()
	if kind != reflect.Slice {
		return nil
	}
	n := array.Len()
	err := itemCountFailure(b, n)
	return err
}

// itemCountFailure is the failure of n elements outside b's element
// counts, nil within them.
func itemCountFailure(b core.Bounds, n int) error {
	if b.MinItems != nil && n < *b.MinItems {
		err := constraintFailure(core.ConstraintMinItems, strconv.Itoa(*b.MinItems), "%d elements is fewer than the minimum %d", n, *b.MinItems)
		return err
	}
	if b.MaxItems != nil && n > *b.MaxItems {
		err := constraintFailure(core.ConstraintMaxItems, strconv.Itoa(*b.MaxItems), "%d elements is more than the maximum %d", n, *b.MaxItems)
		return err
	}
	return nil
}

// normalizeOpValue is normalizeValue of v, the value of an operation of a
// write serving operation, once a value an add or a replace writes whole
// at its field, or an array_append adds to it, is resolved for operation
// (resolveDocument, resolveElement), with the members the resolution
// refuses. A document that leaves a member without
// a value it needs may not normalize, a member of a type that writes no
// zero value failing to encode: its refusal is those members, beside the
// value as resolved. One that holds a value its type does not take
// (unfitError) is refused for that too, whatever it leaves out.
func normalizeOpValue(ps *PathSchema, op PatchOp, v any, depth int, operation writeOperation) (any, []*memberError, error) {
	typed := depth == 1 && ps.GoType != nil && ps.Relation == nil
	var members []*memberError
	var err error
	switch {
	case typed && (op == PatchOpReplace || op == PatchOpAdd):
		v, members, err = resolveDocument(ps.GoType, operation, v)
	case typed && op == PatchOpArrayAppend:
		v, members, err = resolveElement(ps.GoType, operation, v)
	}
	if err != nil {
		return nil, nil, err
	}
	normalized, err := normalizeValue(ps, op, v, depth)
	_, unfit := unfitOf(err)
	if unfit {
		return nil, members, err
	}
	if err != nil && len(members) > 0 {
		return v, members, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return normalized, members, nil
}

// normalizeValue validates an operation's value against its path schema
// and returns the canonical value, so an accepted operation
// applies on every backend:
//
//   - scalars normalize per DataType, integers range-checked against the Go kind;
//   - a byte column's value is the bytes its base64 text encodes;
//   - arrays of scalars normalize element-wise (array_append's value is one element);
//   - other composite values (structs, maps) must decode into GoType.
//
// Nested paths address members inside a JSON value, and a path with no Go
// type to shape its document holds one: their values are documents
// (documentValue). Relation paths carry arrays of target IDs, normalized
// element-wise.
func normalizeValue(ps *PathSchema, op PatchOp, v any, depth int) (any, error) {
	if depth != 1 {
		opValue, err := documentValue(v)
		return opValue, err
	}
	if v == nil && op != PatchOpArrayAppend {
		return nil, nil
	}
	if ps.Relation != nil {
		opValue, err := normalizeRelationKeys(ps, v)
		return opValue, err
	}
	supplied := v
	v, err := core.FromWire(ps.Wire, ps.DataType, v)
	if err != nil {
		return nil, err
	}
	target := columnType(ps.GoType)
	if op == PatchOpArrayAppend {
		switch {
		case target == nil:
			var opValue any
			opValue, err = untypedElement(v)
			return opValue, err
		case target.Kind() == reflect.Array:
			err = fmt.Errorf("array_append cannot grow a fixed-size array of %d elements", target.Len())
			return nil, err
		case target.Kind() != reflect.Slice:
			var opValue any
			opValue, err = documentValue(v)
			return opValue, err
		}
		var opValue any
		opValue, err = normalizeTyped(target.Elem(), v)
		return opValue, err
	}
	if ps.SQLType.IsJSON() && ps.GoType != nil {
		var normalized any
		normalized, err = normalizeDeclaredJSON(ps.GoType, v)
		if err == nil {
			err = checkNullability(ps, op, normalized, depth)
		}
		if err == nil && op == PatchOpTest && normalized != nil {
			var opValue any
			opValue, err = documentValue(v)
			return opValue, err
		}
		return normalized, err
	}
	if ps.DataType == core.FieldTypeBytes && op != PatchOpTest {
		var opValue any
		opValue, err = normalizeBytes(v)
		return opValue, err
	}
	if target == nil {
		switch {
		case documentType(ps.DataType):
			var opValue any
			opValue, err = documentValue(v)
			return opValue, err
		case ps.DataType == core.FieldTypeArray:
			var opValue any
			opValue, err = untypedElements(v)
			return opValue, err
		}
		var opValue any
		opValue, err = corevalue.NormalizeScalar(ps.DataType, reflect.Invalid, v)
		return opValue, err
	}
	normalized, err := normalizeTyped(target, v)
	if err == nil && op == PatchOpTest && ps.Wire == "" {
		// RFC 6902 tests compare the supplied document, not a replacement
		// with missing struct members filled or omitted by Go encoding. A
		// quoted field's test compares its canonical wire text instead, so
		// "5.0" tests equal to a stored 5 as it replaces one.
		var opValue any
		opValue, err = documentValue(supplied)
		return opValue, err
	}
	return normalized, err
}

// normalizeRelationKeys normalizes a membership's keys as the target's key:
// each from the path's wire form (a quoted key's JSON string, or a Go value
// code passes), then to the key's Go type.
func normalizeRelationKeys(ps *PathSchema, v any) (any, error) {
	if len(ps.RelationKey) > 1 {
		keys, err := normalizeCompositeKeys(ps.RelationKey, v)
		return keys, err
	}
	if ps.Wire != "" {
		items, ok := corevalue.AnySlice(v)
		if !ok {
			err := fmt.Errorf("expected an array, got %s", corebase.JSONKind(v))
			return nil, err
		}
		key := ps.DataType
		if ps.GoType != nil {
			key = core.TypeOf(ps.GoType.Elem()).Type
		}
		keys := make([]any, len(items))
		for i, item := range items {
			k, err := core.FromWire(ps.Wire, key, item)
			if err != nil {
				err = fmt.Errorf("element %d: %w", i, err)
				return nil, err
			}
			keys[i] = k
		}
		v = keys
	}
	if ps.GoType == nil {
		return v, nil
	}
	keys, err := normalizeTyped(ps.GoType, v)
	return keys, err
}

// normalizeCompositeKeys normalizes a membership's keys of several columns:
// each an array of a value per column, every value from its column's wire
// form to its column's Go type, as a core.Key.
func normalizeCompositeKeys(columns []RelationKey, v any) (any, error) {
	items, ok := corevalue.AnySlice(v)
	if !ok {
		err := fmt.Errorf("expected an array of keys, got %s", corebase.JSONKind(v))
		return nil, err
	}
	keys := make([]any, len(items))
	for i, item := range items {
		values, isKey := corevalue.AnySlice(item)
		if !isKey || len(values) != len(columns) {
			err := fmt.Errorf("element %d: a key is an array of %d values, one per key column", i, len(columns))
			return nil, err
		}
		key := make(core.Key, len(columns))
		for j, c := range columns {
			value, err := core.FromWire(c.Wire, core.TypeOf(c.Type).Type, values[j])
			if err == nil {
				value, err = normalizeTyped(columnType(c.Type), value)
			}
			if err != nil {
				err = fmt.Errorf("element %d, key column %d: %w", i, j, err)
				return nil, err
			}
			key[j] = value
		}
		keys[i] = key
	}
	return keys, nil
}

// holdsJSONNull reports whether a document's member or element of type t
// holds null as encoding/json writes it: a pointer, slice, map or interface,
// whose nil is null, or a type whose own JSON methods write its zero value as
// null, as decimal.NullDecimal and uuid.NullUUID do. A type encoding/json
// writes as its fields, such as sql.NullString, holds no null there, whether
// or not its column holds NULL (core.IsNullableType): the application's own
// write of the document stores {"String":"","Valid":false}. A MarshalJSON
// that panics on the zero value holds no null either.
func holdsJSONNull(t reflect.Type) (holds bool) {
	kind := t.Kind()
	switch kind {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		return true
	}
	if !core.MarshalsJSON(t) {
		return false
	}
	defer func() {
		r := recover()
		if r != nil {
			holds = false
		}
	}()
	// Through a pointer, as encoding/json reaches a member or an element:
	// its pointer-receiver methods count too.
	data, err := encodeJSON(reflect.New(t).Interface())
	holds = err == nil && string(data) == "null"
	return holds
}

// columnType is the Go type a column of field type t holds a value of:
// t's pointers stripped, and a nullable wrapper's value (core.NullWrapperOf),
// which the column holds while the wrapper is Valid. nil for nil.
func columnType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil {
		return nil
	}
	w, wrapped := core.NullWrapperOf(t)
	if wrapped {
		v := columnType(w.ValueType())
		return v
	}
	return t
}

// normalizeBytes is v, a byte column's value, as the bytes it holds or its
// base64 text encodes, in memory the operation owns; nil for a nil slice
// from a Go value, which clears the column as null does.
func normalizeBytes(v any) (any, error) {
	raw, err := bytesOrNull(v)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	owned := bytes.Clone(raw)
	return owned, nil
}

// normalizeTyped normalizes v for the Go type t: null where t holds it inside
// a document (holdsJSONNull), scalars, decimals included,
// via corevalue.NormalizeScalar, slices and arrays element by element, another
// type that is a database value (driver.Valuer) by decoding into it, and
// remaining composite kinds by decoding and re-encoding their canonical
// representation. SQL and typed apply must store the same JSON document.
func normalizeTyped(t reflect.Type, v any) (any, error) {
	v = normalizeNilPointer(v)
	if v == nil {
		if holdsJSONNull(t) {
			return nil, nil
		}
		unfit := misfitValue(fmt.Sprintf("expected %s, got null", expectedJSON(t)))
		return nil, unfit
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	dt, fieldTypeOK := scalarFieldType(t)
	if fieldTypeOK {
		typed, err := corevalue.NormalizeScalar(dt, core.NumericKind(t), v)
		return typed, err
	}
	kind := t.Kind()
	switch kind {
	case reflect.Slice, reflect.Array:
		elem := t.Elem().Kind()
		if elem == reflect.Uint8 {
			break // []byte travels as base64 text; the decoder decides
		}
		list, err := core.Deref(v) // a nullable list's pointer, from a Go value
		if err != nil {
			return nil, err
		}
		items, ok := corevalue.AnySlice(list)
		if !ok {
			unfit := misfitValue("expected an array, got " + corebase.JSONKind(v))
			return nil, unfit
		}
		matched := t.Kind() == reflect.Array && len(items) != t.Len()
		if matched {
			// Decoding would drop the extra elements or zero-fill the
			// missing ones while SQL stored what was sent.
			unfit := misfitValue(arrayLengthReason(t.Len(), len(items)))
			return nil, unfit
		}
		out := make([]any, len(items))
		for i, item := range items {
			n, err := normalizeTyped(t.Elem(), item)
			if err != nil {
				err = withinElement(i, err)
				return nil, err
			}
			out[i] = n
		}
		return out, nil
	case reflect.Interface:
		numMethod := t.NumMethod()
		if numMethod > 0 {
			return v, nil // no document decodes into it; the decoder decides
		}
		typed, err := documentValue(v)
		return typed, err
	case reflect.Map:
		written, ok := asWritten(t, v, 0)
		if ok {
			return written, nil
		}
	}
	dst, err := decodeTyped(t, v)
	if err != nil {
		return nil, err
	}
	// The driver encodes a database value; its JSON form ("200" for a
	// decimal) is not what the column stores.
	valuer, writes := databaseValue(dst)
	if writes {
		return valuer, nil
	}
	data, err := encodeJSON(dst.Interface())
	if err != nil {
		return nil, err
	}
	var canonical any
	err = core.StdlibJSON{}.Decode(data, &canonical)
	if err != nil {
		return nil, err
	}
	return canonical, nil
}

// decodeTyped is v decoded into a new t from its JSON, as a pointer to it.
func decodeTyped(t reflect.Type, v any) (reflect.Value, error) {
	data, err := encodeJSON(v)
	if err != nil {
		return reflect.Value{}, err
	}
	dst := reflect.New(t)
	err = exactjson.For(dst.Type()).UnmarshalExact(data, dst.Interface())
	if err == nil && !holdsFixedArray(t) {
		return dst, nil
	}
	// A refusal names a member t declares none for before one sent twice,
	// whichever the document holds first.
	err = checkJSONMembers(t, data)
	if err != nil {
		return reflect.Value{}, err
	}
	dst = reflect.New(t)
	err = core.StdlibJSON{}.Decode(data, dst.Interface())
	if err != nil {
		unfit := newUnfitError(t, data, err)
		return reflect.Value{}, unfit
	}
	return dst, nil
}

// databaseValue is what ptr points to as the driver.Valuer that writes it to
// its column: the value, or ptr where only the pointer is one. It is false
// for a type that is none.
func databaseValue(ptr reflect.Value) (any, bool) {
	switch {
	case ptr.Type().Elem().Implements(valuerType):
		value := ptr.Elem().Interface()
		return value, true
	case ptr.Type().Implements(valuerType):
		value := ptr.Interface()
		return value, true
	}
	return nil, false
}

// writingItself is value, a document or a list of elements, as the
// driver.Valuer t is, or a pointer to t is.
func writingItself(t reflect.Type, value any) (any, error) {
	held := reflect.ValueOf(value)
	typed := reflect.New(t)
	heldType := held.Type()
	switch heldType {
	case typed.Type():
		return value, nil
	case t:
		typed.Elem().Set(held)
	default:
		decoded, err := decodeTyped(t, value)
		if err != nil {
			return nil, err
		}
		typed = decoded
	}
	valuer, _ := databaseValue(typed)
	return valuer, nil
}

var valuerType = reflect.TypeFor[driver.Valuer]()

// scalarFieldType maps a Go type to the DataType corevalue.NormalizeScalar
// handles, or reports false for composite and unknown types. A nullable
// wrapper is composite: the type is a column's value's (columnType) or a
// document's member, which holds the wrapper's JSON (core.MemberTypeOf).
func scalarFieldType(t reflect.Type) (core.FieldType, bool) {
	ft := core.MemberTypeOf(t).Type
	switch ft {
	case core.FieldTypeString, core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal, core.FieldTypeBool,
		core.FieldTypeTimestamp, core.FieldTypeDate, core.FieldTypeUUID,
		core.FieldTypeTime, core.FieldTypeInterval, core.FieldTypeInet, core.FieldTypeCIDR, core.FieldTypeMACAddr:
		return ft, true
	}
	return "", false
}
