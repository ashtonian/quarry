package patch

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/quarryerr"
)

// errNoSchema refuses a parse with no schema to validate against.
var errNoSchema = errors.New("patch: no schema to parse against")

// Validator judges a path's normalized value; nil passes. A declared
// constraint's failure is a *ConstraintError.
type Validator func(value any) error

// ConstraintError identifies a declared constraint and its schema limit: the
// cause of each E2077 an enum, bound or element count refuses. Enum limits
// are the comma-separated allowlist; bounds keep the schema's text.
type ConstraintError struct {
	// Constraint is the tag that declares it: core.ConstraintEnum, …
	Constraint string
	Limit      string
	detail     string
}

// newConstraintError is a constraint's failure with detail, the
// value-specific diagnostic, as its text.
func newConstraintError(constraint, limit, detail string) *ConstraintError {
	constraintError := &ConstraintError{Constraint: constraint, Limit: limit, detail: detail}
	return constraintError
}

func (e *ConstraintError) Error() string {
	if e.detail != "" {
		return e.detail
	}
	msg := e.Constraint + " constraint: " + e.Limit
	return msg
}

// The Details keys of E2119, a relation operation naming more values than
// its path's limit (PatchSchema.MaxRelationValues).
const (
	DetailValueCount = quarryerr.DetailCount
	DetailValueLimit = quarryerr.DetailLimit
)

// DetailFailureCount is the Details key, on the first error of an
// operation refused for more than 10 reasons, of how many there were: the
// parsers report the first 10 (maxOperationFailures).
const DetailFailureCount = "failures"

// maxOperationFailures bounds the failures reported for one operation. An
// array can fail once per element, and a body under the size limit holds
// thousands of them, each a retained error joined into the text a handler
// logs.
const maxOperationFailures = 10

// stepFailure is why a valueChecker refuses an operation, before the parser
// that asked frames it with the operation's path and, for JSON Patch, its
// index: quarryerr.CodeOpNotAllowed, or another code with its cause and details.
type stepFailure struct {
	code    quarryerr.Code
	cause   error
	details []quarryerr.ErrorOption // quarryerr.WithDetail entries
	// below is where the member of the operation's value stands, below its
	// path, whose constraint the failure is of; nil for the value itself,
	// and for a memberError, which holds its own.
	below *valuePath
}

// at is the pointer of what f is the failure of, for an operation on path:
// the member a document is left without (memberError.pointer), the one whose
// constraint is broken, or the value itself.
func (f stepFailure) at(path string) string {
	member, isMember := errors.AsType[*memberError](f.cause)
	if isMember {
		pointer := member.pointer(path)
		return pointer
	}
	pointer := path + f.below.pointer()
	return pointer
}

// of is at for an op on path: a member of the value an array_append adds is
// one of the element past the list's last, which "-" names.
func (f stepFailure) of(op PatchOp, path string) string {
	if op != PatchOpArrayAppend {
		pointer := f.at(path)
		return pointer
	}
	element := path + "/-"
	pointer := f.at(element)
	if pointer == element {
		return path
	}
	return pointer
}

// options are the options framing f: at, which places the operation, then
// f's cause and details.
func (f stepFailure) options(at ...quarryerr.ErrorOption) []quarryerr.ErrorOption {
	options := slices.Concat(at, []quarryerr.ErrorOption{quarryerr.WithCause(f.cause)}, f.details)
	return options
}

// valueChecker is what checks values against a schema's paths: the
// schema's relation value limit and the configuration's document depth
// (core.ParserConfig.MaxDocumentDepth), and, for an operation below a field,
// the member of the field's typed document it names (typedMemberAt), or the
// element an array_append adds to it.
type valueChecker struct {
	maxRelationValues int
	maxDocumentDepth  int
	member            *typedMember
}

// newValueChecker is the checker of schema's values under config, which
// Effective has filled in.
func newValueChecker(schema *PatchSchema, config *core.ParserConfig) valueChecker {
	checker := valueChecker{
		maxRelationValues: schema.MaxRelationValues,
		maxDocumentDepth:  config.MaxDocumentDepth,
	}
	return checker
}

// check is the check both wire formats run on one operation's value: the
// operation is allowed on the path, a clear is nullable, the value
// normalizes (a relation's keys once each, within the limit) with every
// string in it valid UTF-8 without U+0000 (corevalue.CheckValueText), its
// validators pass, the members of a typed document it writes hold their
// constraint tags (memberViolations), and an array set whole holds the
// path's element counts. value is what the operation writes, at a path
// depth tokens deep. It returns the normalized value, for a merge's object
// the objects below the field it merges into that the stored document may
// not hold (absentObject), and the failures: the first of the first three
// checks, else every validator's, the members' and the count's, in order. The members a merge, or a whole write of a
// typed document or of a member of one (valueChecker.member), would leave
// as their document's type never writes them or without a value they need
// (memberError) come before those. The value beside failures that are all
// findings (stepFailure.finding) is the one the operation would write: an
// add's or a replace's of such a member as the member's type writes it.
//
// merge marks an RFC 7396 member: an object merges into the document rather
// than replacing it, but for one whose type codes itself (codesItself),
// and a null reports that the field is not nullable
// before that its remove is not allowed. operation is the write the value
// serves: a create's null clears nothing stored, so it needs no remove.
//
// Clearing a field's stored value needs remove by every spelling: a
// remove, a merge member's null, and a replace or an add of null at the
// field itself. A patch clears no field it requires (clearsRequired).
func (c valueChecker) check(ps *PathSchema, op PatchOp, value any, depth int, merge bool, operation writeOperation) (any, mergeWholes, []stepFailure) {
	// The object a merge merges is the map sent, not one a wrapper holds.
	_, object := value.(map[string]any)
	value = columnValue(ps, value, depth)
	if merge {
		err := checkNullability(ps, op, value, depth)
		if err != nil {
			stepFailures := invalidValue(err)
			return nil, mergeWholes{}, stepFailures
		}
		if !ps.AllowsOp(op) {
			notAllowed := []stepFailure{{code: quarryerr.CodeOpNotAllowed}}
			return nil, mergeWholes{}, notAllowed
		}
		if operation == operationPatch && clearsRequired(ps, op, value, depth) {
			required := []stepFailure{{code: quarryerr.CodeOpNotAllowed, cause: errRequiredOnPatch}}
			return nil, mergeWholes{}, required
		}
	} else {
		if !ps.AllowsOp(op) {
			notAllowed := []stepFailure{{code: quarryerr.CodeOpNotAllowed}}
			return nil, mergeWholes{}, notAllowed
		}
		err := checkNullability(ps, op, value, depth)
		if err != nil {
			stepFailures := invalidValue(err)
			return nil, mergeWholes{}, stepFailures
		}
		clears := operation != operationCreate && clearsStored(ps, op, value, depth)
		if clears && !ps.AllowsOp(PatchOpRemove) {
			clearing := []stepFailure{{code: quarryerr.CodeOpNotAllowed, cause: errClearNeedsRemove}}
			return nil, mergeWholes{}, clearing
		}
		if operation == operationPatch && clearsRequired(ps, op, value, depth) {
			required := []stepFailure{{code: quarryerr.CodeOpNotAllowed, cause: errRequiredOnPatch}}
			return nil, mergeWholes{}, required
		}
	}
	merges := merge && object && !codesItself(ps.GoType)
	checked, wholes, failures := c.checkValue(ps, op, value, depth, merges, operation)
	return checked, wholes, failures
}

// errClearNeedsRemove is why a replace or an add of null at a field is
// refused where the field's operations allow no remove.
var errClearNeedsRemove = errors.New("a null clears the field, which its operations allow no remove of")

// errRequiredOnPatch is why a patch may not clear a field its required tag
// names patch on.
var errRequiredOnPatch = errors.New("the field is required on patch, so a patch can neither remove it nor set it to null")

// clearsRequired reports whether op, depth path tokens deep with value,
// clears ps, a field a patch requires (PathSchema.Required): a remove of a
// column's field, or a null a replace or an add writes at the field
// itself, a merge's included. A relation's remove names memberships to
// end, which leaves the field.
func clearsRequired(ps *PathSchema, op PatchOp, value any, depth int) bool {
	if depth != 1 || !ps.Required.Has(core.WritePatch) {
		return false
	}
	if op == PatchOpRemove {
		column := ps.Relation == nil
		return column
	}
	clears := clearsField(op, value)
	return clears
}

// appendedElement is the check an array_append of the native array ps
// holds its value to, whatever operations ps allows: value normalizes as
// the array's element and ps's validators pass. An append clears nothing
// and sets no element count, so this is check past the permission.
func (c valueChecker) appendedElement(ps *PathSchema, value any) (any, []stepFailure) {
	checked, _, failures := c.checkValue(ps, PatchOpArrayAppend, value, 1, false, operationPatch)
	return checked, failures
}

// invalidValue is the failure of a value err refuses, E2077: one for each
// value of a document its type does not take (unfitError), at that value.
func invalidValue(err error) []stepFailure {
	unfit, located := unfitOf(err)
	if located {
		failures := unfit.failures()
		return failures
	}
	failures := []stepFailure{{code: quarryerr.CodePatchValueInvalid, cause: err}}
	return failures
}

// checkValue is check once the operation is allowed and its clear nullable.
func (c valueChecker) checkValue(ps *PathSchema, op PatchOp, value any, depth int, merge bool, operation writeOperation) (any, mergeWholes, []stepFailure) {
	var failures []stepFailure
	var wholes mergeWholes
	relation := ps.Relation != nil
	if relation {
		var refused *stepFailure
		value, refused = relationValue(op, value)
		if refused != nil {
			stepFailures := []stepFailure{*refused}
			return nil, mergeWholes{}, stepFailures
		}
	}
	switch {
	case op == PatchOpRemove && !relation:
		if c.member != nil {
			removal := c.member.removal()
			if removal != nil {
				failures = invalidValue(removal)
			}
		}
		failures = append(failures, validate(ps, nil)...)
	case opTakesValue(op) || relation && op == PatchOpRemove:
		left, bounded := c.levelsLeft(ps, op, depth)
		if bounded && !nestsWithin(value, left) && nestsWithin(value, maxDocumentDepth) {
			// Refused before the walks below take it to its leaves. Past the
			// depth a request decodes to, or holding itself, it is a Go
			// caller's, whose encoding refuses it.
			stepFailures := []stepFailure{*c.tooDeep()}
			return nil, mergeWholes{}, stepFailures
		}
		// A relation's remove names members, normalized like the other
		// membership verbs'.
		var (
			normalized any
			members    []*memberError
			err        error
		)
		if merge {
			normalized, wholes, members, err = normalizeMergeValue(ps, op, value)
		} else {
			value, members, err = c.writtenMember(op, value)
			if err == nil {
				var resolved []*memberError
				normalized, resolved, err = normalizeOpValue(ps, op, value, depth, operation)
				members = append(members, resolved...)
			}
		}
		for _, member := range members {
			failures = append(failures, invalidValue(member)...)
		}
		if err == nil {
			tooDeep := c.documentDepth(ps, op, normalized, depth)
			if tooDeep != nil {
				failures = append(failures, *tooDeep)
				return nil, mergeWholes{}, failures
			}
		}
		if err == nil {
			err = corevalue.CheckValueText(normalized)
		}
		if err != nil {
			failures = append(failures, invalidValue(err)...)
			return nil, mergeWholes{}, failures
		}
		if relation {
			var tooMany *stepFailure
			normalized, tooMany = c.relationValues(normalized)
			if tooMany != nil {
				stepFailures := []stepFailure{*tooMany}
				return nil, mergeWholes{}, stepFailures
			}
		}
		checked := normalized
		if op == PatchOpTest {
			// A test keeps the document it compares; validators judge the
			// value as a replace normalizes it, which writes nothing.
			checked, err = normalizeValue(ps, PatchOpReplace, value, depth)
			if err != nil {
				stepFailures := invalidValue(err)
				return nil, mergeWholes{}, stepFailures
			}
		}
		value = normalized
		failures = append(failures, validate(ps, checked)...)
		if op != PatchOpTest {
			violations := c.memberViolations(ps, op, normalized, depth)
			failures = append(failures, ofOtherMembers(violations, members)...)
		}
	}
	err := checkItems(ps, op, value, depth)
	if err != nil {
		failures = append(failures, splitFailures(err)...)
	}
	return value, wholes, failures
}

// writtenMember is value as an add, a replace or an append of c.member
// writes it (typedMember.written), with the members that leaves as its document's
// type never writes them or without a value they need; value itself for
// any other operation.
func (c valueChecker) writtenMember(op PatchOp, value any) (any, []*memberError, error) {
	writes := op == PatchOpAdd || op == PatchOpReplace || op == PatchOpArrayAppend
	if c.member == nil || !writes {
		return value, nil, nil
	}
	written, members, err := c.member.written(op, value)
	return written, members, err
}

// refusedMembers are the members of refused, but for a container, which
// stands around the member the operation names (memberError.container).
func refusedMembers(refused []*memberError) *memberSet {
	members := newMemberSet()
	for _, member := range refused {
		if !member.container {
			members.add(member.below)
		}
	}
	return members
}

// ofOtherMembers are violations but for those of a member the write is
// refused for already, as one of refused, or of a member within it. They
// judge a value the document never holds: the zero value its type writes
// for a member left out, or one the type leaves out.
func ofOtherMembers(violations []stepFailure, refused []*memberError) []stepFailure {
	if len(violations) == 0 || len(refused) == 0 {
		return violations
	}
	already := refusedMembers(refused)
	others := make([]stepFailure, 0, len(violations))
	for _, violation := range violations {
		if !already.covers(violation.below) {
			others = append(others, violation)
		}
	}
	return others
}

// memberViolations are the member constraints value, the normalized value
// of an op at a path depth tokens deep, breaks: of the typed document it
// writes whole or merges into at its field, of the element it appends to
// one, or of the member of one it writes (typedMember.violations).
func (c valueChecker) memberViolations(ps *PathSchema, op PatchOp, value any, depth int) []stepFailure {
	if depth == 1 && op == PatchOpArrayAppend {
		violations := elementViolations(ps, value)
		return violations
	}
	if depth == 1 {
		violations := memberViolations(ps, value)
		return violations
	}
	if c.member == nil {
		return nil
	}
	violations, err := c.member.violations(value)
	if err != nil {
		failures := invalidValue(err)
		return failures
	}
	return violations
}

// memberViolations are the member constraints value breaks, what a write
// sets the field ps to whole, or the object it merges into it, which holds
// the members the merge writes: each member it holds against its
// constraint tags, at any depth (documentRules.violations).
func memberViolations(ps *PathSchema, value any) []stepFailure {
	if ps.GoType == nil || ps.Relation != nil {
		return nil
	}
	rules, err := rulesOf(ps.GoType)
	if err != nil {
		failures := invalidValue(err)
		return failures
	}
	violations := ruleViolations(rules, value)
	return violations
}

// elementViolations is memberViolations of value, the element an
// array_append adds to the list field ps.
func elementViolations(ps *PathSchema, value any) []stepFailure {
	if ps.GoType == nil || ps.Relation != nil {
		return nil
	}
	rules, err := rulesOf(ps.GoType)
	if err != nil {
		failures := invalidValue(err)
		return failures
	}
	if rules == nil {
		return nil
	}
	violations := ruleViolations(rules.elem, value)
	return violations
}

// ruleViolations are the constraints value, a document of the rules' type,
// breaks (documentRules.violations), by their members' pointers below it.
func ruleViolations(rules *documentRules, value any) []stepFailure {
	if value == nil || rules == nil || !rules.constrained {
		return nil
	}
	document, err := checkedDocument(value)
	if err != nil {
		failures := invalidValue(err)
		return failures
	}
	var failures []stepFailure
	rules.violations(document, nil, &failures)
	return failures
}

// documentDepth refuses, with E2074, a value that would nest its field's
// document deeper than its path leaves room for (levelsLeft). A Go value is
// measured as its type writes it, so checkValue asks this of the normalized
// value, and nestsWithin of what a request sent, before anything else reads
// it.
func (c valueChecker) documentDepth(ps *PathSchema, op PatchOp, value any, depth int) *stepFailure {
	left, bounded := c.levelsLeft(ps, op, depth)
	if !bounded {
		return nil
	}
	within, err := documentWithin(value, left)
	if err != nil {
		failure := &stepFailure{code: quarryerr.CodePatchValueInvalid, cause: err}
		return failure
	}
	if within {
		return nil
	}
	failure := c.tooDeep()
	return failure
}

// levelsLeft is how many levels a value of op, at a path of ps depth tokens
// deep, may nest, and whether its path bounds it, as one that holds a
// document or an array does: its field's document nests at most
// maxDocumentDepth, arrays and objects alike, since
// SQLite's JSON functions read no document past their own depth, and a
// deeper one stored would fail every statement that reads the column through
// them. The value starts as many levels below its field as its path names
// members, and an appended element one level further down. A path of any
// other type, and a relation, hold values their types keep from nesting.
func (c valueChecker) levelsLeft(ps *PathSchema, op PatchOp, depth int) (int, bool) {
	nests := depth > 1 || documentType(ps.DataType) || ps.DataType == core.FieldTypeArray
	if !nests || ps.Relation != nil {
		return 0, false
	}
	below := depth - 1
	if op == PatchOpArrayAppend {
		below = depth
	}
	left := c.maxDocumentDepth - below
	return left, true
}

// tooDeep is the failure of a value that nests past levelsLeft.
func (c valueChecker) tooDeep() *stepFailure {
	cause := fmt.Errorf("%w: the field's document would nest deeper than %d levels", errDocumentTooDeep, c.maxDocumentDepth)
	failure := &stepFailure{code: quarryerr.CodeDepthExceeded, cause: cause}
	return failure
}

// errDocumentTooDeep is the cause of a value refused by MaxDocumentDepth.
var errDocumentTooDeep = errors.New("document nested past MaxDocumentDepth")

// boundFailures keeps an operation's first maxOperationFailures failures,
// the first carrying how many there were (DetailFailureCount).
func boundFailures(failures []stepFailure) []stepFailure {
	if len(failures) <= maxOperationFailures {
		return failures
	}
	kept := slices.Clone(failures[:maxOperationFailures])
	kept[0].details = append(slices.Clone(kept[0].details), quarryerr.WithDetail(DetailFailureCount, len(failures)))
	return kept
}

// relationValue decides a relation operation's value as it parses, so that
// nothing the parser accepts is refused later for its shape: the value is a
// list of keys, none null. A replace with null is the clear, the same
// operation as [] (RFC 7396 reads null as removing the member, and the
// member is the membership); an add or remove names at least one key.
func relationValue(op PatchOp, value any) (any, *stepFailure) {
	refuse := func(format string, args ...any) *stepFailure {
		refuse := &stepFailure{code: quarryerr.CodeRelationValueInvalid, cause: fmt.Errorf(format, args...)}
		return refuse
	}
	if value == nil {
		if op == PatchOpReplace {
			return []any{}, nil
		}
		failure := refuse("%s names the keys it changes; it needs at least one", op)
		return nil, failure
	}
	items, ok := corevalue.AnySlice(value)
	if !ok {
		return value, nil // not a list: normalization refuses it (E2077)
	}
	if len(items) == 0 && op != PatchOpReplace {
		failure := refuse("%s names the keys it changes; it needs at least one", op)
		return nil, failure
	}
	for i, item := range items {
		nilPointer := normalizeNilPointer(item)
		if nilPointer == nil {
			failure := refuse("element %d is null; a key is never null", i)
			return nil, failure
		}
	}
	return value, nil
}

// relationValues are a relation operation's keys once each, in the order
// first named, refused with E2119 beyond the limit: every key is a pair
// written per owner, so the count bounds the statements' rows.
func (c valueChecker) relationValues(value any) (any, *stepFailure) {
	items, ok := value.([]any)
	if !ok {
		return value, nil
	}
	seen := make(map[any]struct{}, len(items))
	unique := make([]any, 0, len(items))
	for _, v := range items {
		id := v
		key, ok := v.(core.Key)
		if ok {
			// A normalized key of several columns repeats when its text does.
			id = corevalue.KeyText(key)
		}
		matched := id != nil && reflect.TypeOf(id).Comparable()
		if matched {
			_, repeated := seen[id]
			if repeated {
				continue
			}
			seen[id] = struct{}{}
		}
		unique = append(unique, v)
	}
	if c.maxRelationValues > 0 && len(unique) > c.maxRelationValues {
		failure := &stepFailure{
			code:    quarryerr.CodeRelationPatchTooLarge,
			cause:   fmt.Errorf("%d values exceed the maximum %d", len(unique), c.maxRelationValues),
			details: []quarryerr.ErrorOption{quarryerr.WithDetail(DetailValueCount, len(unique)), quarryerr.WithDetail(DetailValueLimit, c.maxRelationValues)},
		}
		return nil, failure
	}
	return unique, nil
}

// validate runs the path's validators on value.
func validate(ps *PathSchema, value any) []stepFailure {
	var failures []stepFailure
	for _, validator := range ps.Validators {
		err := validator(value)
		if err != nil {
			failures = append(failures, splitFailures(err)...)
		}
	}
	return failures
}

// splitFailures keeps each invalid value its own failure, even when a
// validator checked several array elements or several declared constraints
// and joined them.
func splitFailures(cause error) []stepFailure {
	joined, ok := cause.(interface{ Unwrap() []error })
	if ok {
		var failures []stepFailure
		for _, child := range joined.Unwrap() {
			failures = append(failures, splitFailures(child)...)
		}
		return failures
	}
	failures := []stepFailure{{code: quarryerr.CodePatchValueInvalid, cause: cause}}
	return failures
}
