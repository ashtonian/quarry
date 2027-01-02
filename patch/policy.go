package patch

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/quarryerr"
)

// PatchPolicyConstraints restricts the paths a patch may write and the
// values it may write there. Build one with NewPatchPolicyConstraints, which
// checks every pattern and compiles every value pattern, so a bad pattern is
// a startup error and never a request's. It is immutable and safe for
// concurrent use.
type PatchPolicyConstraints struct {
	forbidden []pathPattern
	// constraints are the value rules by key; patterns are their keys,
	// most specific first.
	constraints map[string]*valueRule
	patterns    []pathPattern
	validators  []PatchValidator
}

// ValueConstraint restricts the values written at a path. AllowedValues and
// DeniedValues compare as the path's scalar type orders it
// (corevalue.CompareCanonical) — numbers by value, a UUID in any spelling, a
// timestamp at its instant, an interval by value as PostgreSQL compares
// it, so denying P1M denies P30D and PT720H, and allowing P1M allows them —
// byte for byte at a byte column's, listed as a []byte or its base64 text,
// and as JSON at a document path or one no schema types (corevalue.JSONEqual,
// numbers by value). DeniedValues also denies a timestamp PostgreSQL holds
// as a listed one, in the same microsecond (corevalue.MicrosecondTimestamp),
// since a TIMESTAMPTZ column would hold the write as the denied value.
// Pattern is a regular expression a string must match; Min and Max bound a
// number.
type ValueConstraint struct {
	AllowedValues []any
	DeniedValues  []any
	Pattern       string
	Min           *float64
	Max           *float64
}

// valueRule is a ValueConstraint with its pattern compiled.
type valueRule struct {
	ValueConstraint
	pattern *regexp.Regexp
}

// PatchValidator judges one operation of a patch: a non-nil error refuses
// the patch with E2077 naming the operation, the error its cause. A
// validator that depends on who is asking closes over the application's
// own identity of the caller, so it is built for the request
// (quarry.WithPatchValidators) or, when it holds for every request, given
// to the policy (ValidateWith).
type PatchValidator func(op *PatchOperation) error

// PolicyOption configures NewPatchPolicyConstraints.
type PolicyOption func(*policyConfig)

type policyConfig struct {
	forbidden   []string
	constraints []keyedConstraint
	validators  []PatchValidator
}

type keyedConstraint struct {
	pattern    string
	constraint ValueConstraint
}

// ForbidPaths forbids writing the paths the patterns match. A pattern is a
// JSON Pointer whose tokens are each a literal, * (exactly one token) or **
// (zero or more): "/tenant_id", "/internal/**".
func ForbidPaths(patterns ...string) PolicyOption {
	forbidPaths := func(c *policyConfig) { c.forbidden = append(c.forbidden, patterns...) }
	return forbidPaths
}

// ConstrainValues restricts the values written at the paths pattern matches.
// A path is judged by its own key, else by the most specific pattern that
// matches it.
func ConstrainValues(pattern string, constraint ValueConstraint) PolicyOption {
	constrainValues := func(c *policyConfig) {
		c.constraints = append(c.constraints, keyedConstraint{pattern, constraint})
	}
	return constrainValues
}

// ValidateWith adds validators each operation must pass, in order, after
// the policy's paths and values.
func ValidateWith(validators ...PatchValidator) PolicyOption {
	validateWith := func(c *policyConfig) { c.validators = append(c.validators, validators...) }
	return validateWith
}

// NewPatchPolicyConstraints builds a policy, refusing a pattern whose token
// holds * among other characters ("/internal_*", which would otherwise match
// nothing), a value constraint given twice for one key, a value pattern that
// does not compile, and a nil validator.
func NewPatchPolicyConstraints(opts ...PolicyOption) (*PatchPolicyConstraints, error) {
	var cfg policyConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	pc := &PatchPolicyConstraints{constraints: make(map[string]*valueRule, len(cfg.constraints))}
	var errs []error
	for _, text := range cfg.forbidden {
		pattern, err := parsePattern(text)
		if err != nil {
			errs = append(errs, fmt.Errorf("forbidden path: %w", err))
			continue
		}
		pc.forbidden = append(pc.forbidden, pattern)
	}
	for _, kc := range cfg.constraints {
		pattern, err := parsePattern(kc.pattern)
		if err != nil {
			errs = append(errs, fmt.Errorf("value constraint: %w", err))
			continue
		}
		_, duplicate := pc.constraints[kc.pattern]
		if duplicate {
			errs = append(errs, fmt.Errorf("value constraint %q is given twice", kc.pattern))
			continue
		}
		rule := &valueRule{ValueConstraint: kc.constraint}
		if kc.constraint.Pattern != "" {
			rule.pattern, err = regexp.Compile(kc.constraint.Pattern)
			if err != nil {
				errs = append(errs, fmt.Errorf("value constraint %q: pattern %q: %w", kc.pattern, kc.constraint.Pattern, err))
				continue
			}
		}
		pc.constraints[kc.pattern] = rule
		pc.patterns = append(pc.patterns, pattern)
	}
	slices.SortFunc(pc.patterns, compareSpecificity)
	for i, v := range cfg.validators {
		if v == nil {
			errs = append(errs, fmt.Errorf("validator %d is nil", i))
		}
	}
	pc.validators = slices.Clone(cfg.validators)
	err := errors.Join(errs...)
	if err != nil {
		err = fmt.Errorf("patch policy: %w", err)
		return nil, err
	}
	return pc, nil
}

// Forbids reports whether pc forbids writing path, a JSON Pointer, whole, as
// a replace operation writes it: a forbidden pattern matches path or can
// match one below it. A nil pc forbids nothing.
func (pc *PatchPolicyConstraints) Forbids(path string) bool {
	if pc == nil {
		return false
	}
	tokens := pointerTokens(path)
	forbids := slices.ContainsFunc(pc.forbidden, func(p pathPattern) bool {
		reaches := p.reaches(tokens)
		return reaches
	})
	return forbids
}

// ApplyPolicy judges a ParsedPatch against policy pc and validators, the
// request's own: each operation in order, by what it writes and reads, not
// by its envelope (a whole value writes every path below its own, a merge
// object the members it names, a remove null and a move its source),
// against pc's forbidden paths, its value constraints and its validators,
// then validators. A merge that writes its object whole where the row holds
// none writes members it does not name too: where pc refuses one, the patch
// is taken and the update of such a row refused (Precondition). A nil pc
// holds the patch to validators alone. On
// success pc is recorded on patch (AuditInfo). A patch no parser produced
// is ErrUnparsed, and a nil validator a server error, before any operation
// is judged.
func ApplyPolicy(patch *ParsedPatch, pc *PatchPolicyConstraints, validators ...PatchValidator) error {
	checkParsedErr := checkParsed(patch)
	if checkParsedErr != nil {
		return checkParsedErr
	}
	for i, v := range validators {
		if v == nil {
			err := fmt.Errorf("patch policy: request validator %d is nil", i)
			return err
		}
	}
	if pc == nil && len(validators) == 0 {
		return nil
	}
	j := policyJudge{pc: pc, schema: patch.schema}
	operations := patch.inOrder()
	for i, op := range operations {
		at := position{index: i, indexed: patch.indexed}
		err := j.holdOperation(op, at)
		if err != nil {
			return err
		}
		for _, v := range validators {
			err = runValidator(v, op, at)
			if err != nil {
				return err
			}
		}
	}
	for i, op := range operations {
		at := position{index: i, indexed: patch.indexed}
		err := j.refuseWholes(op, at)
		if err != nil {
			return err
		}
	}
	patch.policy = pc
	return nil
}

// runValidator is validator v's verdict on op, the operation of its patch
// at. v is handed a copy: it judges what the patch writes and changes none
// of it.
func runValidator(v PatchValidator, op *PatchOperation, at position) error {
	err := v(op.copied())
	if err == nil {
		return nil
	}
	refused := quarryerr.NewError(quarryerr.CodePatchValueInvalid, fmt.Sprintf("policy validator failed for path '%s'%s: %v", op.Path, at.phrase(), err),
		at.options(quarryerr.WithPath(op.Path), quarryerr.WithCause(err))...)
	return refused
}

// policyJudge applies one policy to one patch, reading the schema the patch
// was parsed against for which paths are arrays. A nil pc judges nothing.
type policyJudge struct {
	pc     *PatchPolicyConstraints
	schema *PatchSchema
}

// holdOperation holds op, the operation of its patch at, to the policy:
// its forbidden paths, its value constraints, then its validators.
func (j policyJudge) holdOperation(op *PatchOperation, at position) error {
	if j.pc == nil {
		return nil
	}
	err := j.checkForbidden(op, at)
	if err != nil {
		return err
	}
	for _, w := range op.writes() {
		err = j.checkElementWrite(op, w, at)
		if err != nil {
			return err
		}
		err = j.checkValues(w, j.judged(w.path), at)
		if err != nil {
			return err
		}
	}
	for _, v := range j.pc.validators {
		err = runValidator(v, op, at)
		if err != nil {
			return err
		}
	}
	return nil
}

// refuseWholes keeps on op, a merge the policy takes, the refusal of each
// object it writes whole where the document holds none
// (PatchOperation.mergedWhole and absent), as its type's defaults are
// members the merge does not name. Only the stored row tells whether the
// merge writes one, so the update that meets such a row fails, as it does
// for a refusal the parse kept, which stands. Its own error is the server's.
func (j policyJudge) refuseWholes(op *PatchOperation, at position) error {
	if j.pc == nil || !op.Merge {
		return nil
	}
	if op.mergedWhole != nil && op.wholeRefusal == nil {
		refusal, err := j.wholeRefusal(op, op.Path, op.mergedWhole, noDocument, at)
		if err != nil {
			return err
		}
		op.wholeRefusal = refusal
	}
	for i := range op.absent {
		absent := &op.absent[i]
		if len(absent.failures) > 0 || absent.forbidden != nil {
			continue
		}
		path := op.Path + core.FormatPointer(absent.member...)
		refusal, err := j.wholeRefusal(op, path, absent.whole, noObject(absent.member), at)
		if err != nil {
			return err
		}
		absent.forbidden = refusal
	}
	return nil
}

// wholeRefusal is the policy's refusal of a member whole holds, an object
// op writes at path where nothing is stored, or nil; reason is why it
// writes the object. A member whole does not hold is as it was, absent.
func (j policyJudge) wholeRefusal(op *PatchOperation, path string, whole any, reason string, at position) (*quarryerr.Error, error) {
	err := j.forbiddenMembers(op, j.restricted(path), whole, at)
	if err == nil {
		err = j.judgeMembers(j.judged(path), whole, at)
	}
	if err == nil {
		return nil, nil
	}
	refused, ok := errors.AsType[*quarryerr.Error](err)
	if !ok {
		return nil, err
	}
	refusal := new(*refused)
	refusal.Message = reason + ": " + refused.Message
	return refusal, nil
}

// forbiddenMembers refuses a member or element value holds below path, at
// any depth, that a forbidden pattern matches.
func (j policyJudge) forbiddenMembers(op *PatchOperation, path judgedPath, value any, at position) error {
	if !path.patterns.below() {
		return nil
	}
	for _, c := range documentMembers(value) {
		member := path.member(c.token)
		err := j.forbidden(op, member, false, at)
		if err != nil {
			return err
		}
		err = j.forbiddenMembers(op, member, c.value, at)
		if err != nil {
			return err
		}
	}
	return nil
}

// checkForbidden refuses an operation that writes or reads a forbidden path:
// one a pattern matches, or one below a path it writes or reads whole.
func (j policyJudge) checkForbidden(op *PatchOperation, at position) error {
	for _, w := range op.writes() {
		err := j.forbiddenWrite(op, w, j.restricted(w.path), at)
		if err != nil {
			return err
		}
	}
	for _, path := range op.reads() {
		err := j.forbidden(op, j.restricted(path), true, at)
		if err != nil {
			return err
		}
	}
	return nil
}

// restricted is path as the forbidden patterns judge it.
func (j policyJudge) restricted(path string) judgedPath {
	restricted := judgedPath{path: path, patterns: walkPatterns(j.pc.forbidden, pointerTokens(path))}
	return restricted
}

// judged is path as the value constraints judge it.
func (j policyJudge) judged(path string) judgedPath {
	tokens := pointerTokens(path)
	judged := judgedPath{path: path, patterns: walkPatterns(j.pc.patterns, tokens)}
	if j.schema != nil && judged.patterns.below() {
		judged.keys = walkPatterns(j.schema.pathSet().patterns, tokens)
	}
	return judged
}

// forbiddenWrite refuses w, written at path, when a forbidden pattern matches
// what it writes.
func (j policyJudge) forbiddenWrite(op *PatchOperation, w write, path judgedPath, at position) error {
	err := j.forbidden(op, path, w.kind != writeMerge, at)
	if err != nil {
		return err
	}
	if w.kind != writeMerge || !path.patterns.below() {
		return nil
	}
	for _, member := range w.members() {
		err = j.forbiddenWrite(op, member, path.member(member.token()), at)
		if err != nil {
			return err
		}
	}
	return nil
}

// forbidden refuses path when a pattern matches it or, for a path written or
// read whole, a path below it.
func (j policyJudge) forbidden(op *PatchOperation, path judgedPath, whole bool, at position) error {
	for _, m := range path.patterns {
		exact := m.reached.whole()
		covers := whole && m.reached.below()
		if !exact && !covers {
			continue
		}
		pattern := m.pattern.text
		named := path.text()
		var msg string
		switch {
		case named == op.From && exact:
			msg = fmt.Sprintf("%s source path '%s' is forbidden by policy%s", op.Op, named, at.phrase())
		case named == op.From:
			msg = fmt.Sprintf("%s source path '%s' covers '%s', which policy forbids%s", op.Op, named, pattern, at.phrase())
		case exact:
			msg = fmt.Sprintf("path '%s' is forbidden by policy%s", named, at.phrase())
		default:
			msg = fmt.Sprintf("path '%s' covers '%s', which policy forbids%s", named, pattern, at.phrase())
		}
		err := quarryerr.NewError(quarryerr.CodePatchPolicyForbidden, msg, at.options(quarryerr.WithPath(named))...)
		return err
	}
	return nil
}

// checkValues holds what w writes at path to the value constraints: the one
// each written path selects judges the value there. Below a whole write an
// absent member reads as null; below a merge it is untouched.
func (j policyJudge) checkValues(w write, path judgedPath, at position) error {
	switch w.kind {
	case writeCopy:
		// The value is read from the document when the patch applies, so no
		// constraint at or below the destination can judge it here: anything
		// could be staged in an unconstrained field and moved over this one.
		rule := j.constraint(path)
		if rule != nil || path.patterns.below() {
			err := quarryerr.NewError(quarryerr.CodePatchPolicyValue, fmt.Sprintf("path '%s' has value constraints; only add/replace are allowed%s", w.path, at.phrase()),
				at.options(quarryerr.WithPath(w.path))...)
			return err
		}
		return nil
	case writeMerge:
		rule := j.constraint(path)
		if rule != nil {
			named := path.text()
			err := quarryerr.NewError(quarryerr.CodePatchPolicyValue, fmt.Sprintf("path '%s' has value constraints, which a merge into it cannot be checked against; replace it whole%s", named, at.phrase()),
				at.options(quarryerr.WithPath(named))...)
			return err
		}
		if !path.patterns.below() {
			return nil
		}
		for _, member := range w.members() {
			err := j.checkValues(member, path.member(member.token()), at)
			if err != nil {
				return err
			}
		}
		return nil
	case writeElements:
		items, _ := w.value.([]any)
		err := j.judgeElements(path, items, w.schema, at)
		if err != nil {
			return err
		}
		// A new element's own path is the append token.
		appended := path.member("-")
		for _, item := range items {
			err = j.checkWhole(appended, item, nil, at)
			if err != nil {
				return err
			}
		}
		return nil
	}
	err := j.checkWhole(path, w.value, w.schema, at)
	return err
}

// checkWhole judges value written whole at path, and every path below it a
// constraint reaches: those value holds, in document order, then those a
// constraint names that it does not.
func (j policyJudge) checkWhole(path judgedPath, value any, schema *PathSchema, at position) error {
	err := j.judge(path, value, schema, at)
	if err != nil {
		return err
	}
	err = j.judgeMembers(path, value, at)
	if err != nil {
		return err
	}
	judgeAbsent := func(member judgedPath) error {
		err := j.judge(member, nil, nil, at)
		return err
	}
	for _, m := range path.patterns {
		for _, rest := range m.remainders() {
			err = absentMembers(rest, path, value, judgeAbsent)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// judgeMembers judges the members and elements value holds below path, at any
// depth a constraint reaches.
func (j policyJudge) judgeMembers(path judgedPath, value any, at position) error {
	if !path.patterns.below() {
		return nil
	}
	for _, c := range documentMembers(value) {
		member := path.member(c.token)
		err := j.judge(member, c.value, nil, at)
		if err != nil {
			return err
		}
		err = j.judgeMembers(member, c.value, at)
		if err != nil {
			return err
		}
	}
	return nil
}

// judge holds value, written whole at path, to the constraint path selects.
// On an array path the constraint judges each element, as the path's
// validators do, whichever operation writes them: this is the one place
// that rule is read, so a whole array, a member of a document and an
// appended element are held to it alike. schema is path's schema when the
// caller has it; otherwise it is looked up.
func (j policyJudge) judge(path judgedPath, value any, schema *PathSchema, at position) error {
	rule := j.constraint(path)
	if rule == nil {
		return nil
	}
	if schema == nil {
		schema = j.schemaOf(path)
	}
	if isArray(schema) {
		items, _ := corevalue.AnySlice(value)
		err := j.judgeElements(path, items, schema, at)
		return err
	}
	err := rule.check(path, value, orderOf(schema), at)
	return err
}

// judgeElements holds items, elements written into the array at path, to the
// constraint path selects.
func (j policyJudge) judgeElements(path judgedPath, items []any, schema *PathSchema, at position) error {
	rule := j.constraint(path)
	if rule == nil {
		return nil
	}
	order := orderOf(schema)
	for _, item := range items {
		err := rule.check(path, item, order, at)
		if err != nil {
			return err
		}
	}
	return nil
}

// checkElementWrite holds a write below an array path to the constraint on
// that array, which judges its elements whole: an element added or replaced
// (`/tags/-`, `/tags/0`) is judged as the element it is, and a removed one
// writes nothing. A write the parser cannot judge as an element — a move or
// copy into one, whose value is read as the patch applies, or a write inside
// an element — is refused, as a merge into a constrained path is.
func (j policyJudge) checkElementWrite(op *PatchOperation, w write, at position) error {
	tokens := pointerTokens(w.path)
	for n := len(tokens) - 1; n > 0; n-- {
		array := j.judged(joinPointer(tokens[:n]))
		schema := j.schemaOf(array)
		rule := j.constraint(array)
		if !isArray(schema) || rule == nil {
			continue
		}
		if n < len(tokens)-1 || w.kind == writeCopy || w.kind == writeMerge {
			refused := quarryerr.NewError(quarryerr.CodePatchPolicyValue, fmt.Sprintf("path '%s' is inside an element of '%s', whose value constraint judges each element whole; write the element with add or replace%s", w.path, array.path, at.phrase()),
				at.options(quarryerr.WithPath(w.path))...)
			return refused
		}
		if w.kind == writeClear && (op.Op == PatchOpRemove || op.Op == PatchOpMove) {
			continue // the element is removed, not written
		}
		err := j.judgeElements(array, []any{w.value}, schema, at)
		if err != nil {
			return err
		}
	}
	return nil
}

// schemaOf is the schema the patch's schema resolves path to, or nil.
func (j policyJudge) schemaOf(path judgedPath) *PathSchema {
	if j.schema == nil {
		return nil
	}
	set := j.schema.pathSet()
	if path.below == nil {
		ps, _ := set.resolve(path.path)
		return ps
	}
	key, ok := path.keys.matched()
	if !ok {
		return nil
	}
	ps := set.byKey[key.text]
	return ps
}

func isArray(schema *PathSchema) bool {
	ok := schema != nil && schema.DataType == core.FieldTypeArray
	return ok
}

// constraint is the one that judges path: that of the most specific key
// that matches it, which a key of the path's own is.
func (j policyJudge) constraint(path judgedPath) *valueRule {
	pattern, ok := path.patterns.matched()
	if !ok {
		return nil
	}
	rule := j.pc.constraints[pattern.text]
	return rule
}

// valueOrder is how a value constraint compares the values written at a
// path: as the scalar type the path holds — its schema's, an array path's
// element type — in that type's one order (corevalue.CompareCanonical), so a
// UUID in any spelling, a timestamp in any zone and the intervals P1M and
// P30D are each one value, as the database compares them; and as JSON
// (corevalue.JSONEqual, numbers by value) at a document path or one no schema
// types.
type valueOrder struct {
	info  core.TypeInfo
	typed bool
}

// orderOf is the order a constraint compares values written at a path of
// schema by.
func orderOf(schema *PathSchema) valueOrder {
	if schema == nil {
		return valueOrder{}
	}
	info := core.TypeInfo{Type: schema.DataType, NumberKind: core.NumericKind(schema.GoType)}
	if schema.DataType == core.FieldTypeArray {
		if schema.GoType == nil {
			return valueOrder{}
		}
		array := core.TypeOf(schema.GoType)
		info = core.TypeInfo{Type: array.Elem, NumberKind: array.NumberKind}
	}
	if info.Type == core.FieldTypeBytes {
		order := valueOrder{info: info}
		return order
	}
	if !core.IsKeyType(info.Type) {
		return valueOrder{}
	}
	order := valueOrder{info: info, typed: true}
	return order
}

// equal reports whether a written value equals a constraint's listed
// value. A listed value the path's type cannot hold equals no value
// written there.
func (o valueOrder) equal(value, listed any) bool {
	if o.info.Type == core.FieldTypeBytes {
		equal := equalBytes(value, listed)
		return equal
	}
	if !o.typed {
		equal := corevalue.JSONEqual(value, listed)
		return equal
	}
	c, err := corevalue.CompareCanonical(o.info, value, listed)
	equal := err == nil && c == 0
	return equal
}

// equalBytes reports whether a byte column's written value and a listed
// one, each bytes or their base64 text, are the same bytes. Null equals
// null alone.
func equalBytes(value, listed any) bool {
	a, err := bytesOrNull(value)
	if err != nil {
		return false
	}
	b, err := bytesOrNull(listed)
	if err != nil {
		return false
	}
	if a == nil || b == nil {
		equal := a == nil && b == nil
		return equal
	}
	equal := bytes.Equal(a, b)
	return equal
}

// bytesOrNull is v's bytes (corevalue.NormalizeScalar), nil for null.
func bytesOrNull(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	normalized, err := corevalue.NormalizeScalar(core.FieldTypeBytes, reflect.Invalid, v)
	if err != nil {
		return nil, err
	}
	raw, _ := normalized.([]byte) // the one type NormalizeScalar gives bytes
	return raw, nil
}

// denies reports whether a written value is a denied listed value: equal
// to it, or, at a timestamp path, held as it is at the microsecond, as a
// PostgreSQL column holds both.
func (o valueOrder) denies(value, listed any) bool {
	if o.equal(value, listed) {
		return true
	}
	if !o.typed || o.info.Type != core.FieldTypeTimestamp {
		return false
	}
	x, err := microsecond(o.info, value)
	if err != nil {
		return false
	}
	y, err := microsecond(o.info, listed)
	denies := err == nil && x == y
	return denies
}

// microsecond is a timestamp's canonical text at the microsecond, as
// PostgreSQL holds it.
func microsecond(info core.TypeInfo, v any) (string, error) {
	text, err := corevalue.CanonicalText(info, v)
	if err != nil {
		return "", err
	}
	microsecondTimestamp, err := corevalue.MicrosecondTimestamp(text)
	return microsecondTimestamp, err
}

// decimal reports a decimal path, whose values are canonical text.
func (o valueOrder) decimal() bool {
	decimal := o.typed && o.info.Type == core.FieldTypeDecimal
	return decimal
}

// compareBound orders a written value against a bound exactly: as the
// path's number type, a decimal path's text by value; as a number at a
// path of no number type. ok is false when value is no number.
func (o valueOrder) compareBound(value any, bound float64) (int, bool) {
	if o.numeric() {
		c, err := corevalue.CompareCanonical(o.info, value, bound)
		ok := err == nil
		return c, ok
	}
	compareNumbers, numbers := corevalue.CompareNumbers(value, bound)
	return compareNumbers, numbers
}

// numeric reports a path of a number type.
func (o valueOrder) numeric() bool {
	if !o.typed {
		return false
	}
	switch o.info.Type {
	case core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal:
		return true
	}
	return false
}

// check judges one value written at path. Null is judged by AllowedValues and
// DeniedValues; a pattern judges strings and the bounds numbers, and any
// other value at a path they constrain is refused rather than passed.
func (vc *valueRule) check(path judgedPath, value any, order valueOrder, at position) error {
	refuse := func(format string, args ...any) error {
		named := path.text()
		reason := fmt.Sprintf(format, args...)
		msg := fmt.Sprintf("value for path '%s' %s%s", named, reason, at.phrase())
		err := quarryerr.NewError(quarryerr.CodePatchPolicyValue, msg, at.options(quarryerr.WithPath(named))...)
		return err
	}
	if len(vc.AllowedValues) > 0 && !valueInList(value, vc.AllowedValues, order.equal) {
		err := refuse("is not in allowed values")
		return err
	}
	if len(vc.DeniedValues) > 0 && valueInList(value, vc.DeniedValues, order.denies) {
		err := refuse("is denied by policy")
		return err
	}
	if value == nil {
		return nil
	}
	if vc.pattern != nil {
		s, ok := value.(string)
		if !ok {
			err := refuse("is not a string, which pattern '%s' requires", vc.Pattern)
			return err
		}
		if !vc.pattern.MatchString(s) {
			err := refuse("does not match pattern '%s'", vc.Pattern)
			return err
		}
	}
	if vc.Min == nil && vc.Max == nil {
		return nil
	}
	if !corevalue.IsNumber(value) && !order.decimal() {
		err := refuse("is not a number, which its bounds require")
		return err
	}
	if vc.Min != nil {
		c, ok := order.compareBound(value, *vc.Min)
		if !ok || c < 0 {
			err := refuse("is below minimum %v", *vc.Min)
			return err
		}
	}
	if vc.Max != nil {
		c, ok := order.compareBound(value, *vc.Max)
		if !ok || c > 0 {
			err := refuse("exceeds maximum %v", *vc.Max)
			return err
		}
	}
	return nil
}

// valueInList reports whether value matches a member of list, by the
// path's order (valueOrder.equal, or valueOrder.denies for a deny list):
// numbers by exact value, not Go type — a normalized int64 matches a
// policy's float64 or int literal, and a decimal path's value a listed
// number or decimal string of equal value — and a typed path's values as
// its type, so a listed UUID or timestamp matches in any spelling.
func valueInList(value any, list []any, matches func(value, listed any) bool) bool {
	for _, listed := range list {
		if matches(value, listed) {
			return true
		}
	}
	return false
}

// PatchPolicyFromWritableFields builds a policy forbidding every path of
// allPaths the writable set leaves out.
func PatchPolicyFromWritableFields(allPaths []string, writable map[string]bool) (*PatchPolicyConstraints, error) {
	var forbidden []string
	for _, p := range allPaths {
		if !writable[p] {
			forbidden = append(forbidden, p)
		}
	}
	patchPolicyFromWritableFields, err := NewPatchPolicyConstraints(ForbidPaths(forbidden...))
	return patchPolicyFromWritableFields, err
}
