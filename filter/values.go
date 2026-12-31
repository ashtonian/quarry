package filter

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/internal/jsondoc"
	"github.com/ashtonian/quarry/quarryerr"
)

// fromWire reads a request's operand for field under op in the field's wire
// form (FieldSchema.Wire): a comparison's value, or each member of a set.
// Policy constraints carry Go values and skip it.
func fromWire(field *FieldSchema, op FilterOperator, value any) (any, error) {
	if field.Wire == "" {
		return value, nil
	}
	switch op {
	case OpEq, OpNe, OpGt, OpGte, OpLt, OpLte:
		member, err := wireMember(field, value)
		return member, err
	case OpIn, OpNin:
		items, ok := corevalue.AnySlice(value)
		if !ok {
			return value, nil // normalizeValue refuses a set that is no array
		}
		out := make([]any, len(items))
		for i, item := range items {
			v, err := wireMember(field, item)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}
	return value, nil
}

func wireMember(field *FieldSchema, value any) (any, error) {
	v, err := core.FromWire(field.Wire, field.DataType, value)
	if err != nil {
		err = filterbase.ValueMismatch(field.ExternalName, err)
		return nil, err
	}
	return v, nil
}

// normalizeValue validates value for field under op and returns the
// canonical form the AST carries: exact int64/uint64 for
// integers, finite float64 for floats, canonical text for decimals, UUIDs
// and timestamps (relative tokens resolved), generic documents for JSON fields,
// typed geo values for geo operators. SQL builders and in-memory evaluators
// consume this value as-is — nothing downstream re-interprets raw decoder
// output. Every string in it, a document's member names included, is valid
// UTF-8 without U+0000 (corevalue.CheckValueText).
func (p *FilterParser) normalizeValue(field *FieldSchema, op FilterOperator, value any) (any, error) {
	v, err := p.normalizeOperand(field, op, value)
	if err != nil {
		return nil, err
	}
	err = corevalue.CheckValueText(v)
	if err != nil {
		err = filterbase.ValueMismatch(field.ExternalName, err)
		return nil, err
	}
	return v, nil
}

func (p *FilterParser) normalizeOperand(field *FieldSchema, op FilterOperator, value any) (any, error) {
	switch {
	case op == OpHasKey:
		operand, err := p.normalizeText(field, value, textKey)
		return operand, err
	case core.IsDocument(field.DataType):
		operand, err := p.normalizeDocument(field, value)
		return operand, err
	case field.DataType == core.FieldTypeArray:
		operand, err := p.normalizeElements(field, value)
		return operand, err
	case op == OpContains:
		operand, err := p.normalizeText(field, value, textSubstring)
		return operand, err
	case op == OpLike || op == OpILike:
		operand, err := p.normalizeText(field, value, textPattern)
		return operand, err
	case op == OpIn || op == OpNin:
		arr, ok := corevalue.AnySlice(value)
		if !ok {
			err := filterbase.FieldError(quarryerr.CodeInvalidArray, field.ExternalName, fmt.Sprintf("$%s requires an array value", op))
			return nil, err
		}
		if len(arr) > p.config.MaxArraySize {
			err := quarryerr.NewError(quarryerr.CodeArrayTooLarge, fmt.Sprintf("array size %d exceeds maximum %d", len(arr), p.config.MaxArraySize),
				quarryerr.WithField(field.ExternalName))
			return nil, err
		}
		out := make([]any, len(arr))
		for i, item := range arr {
			v, err := p.normalizeMember(field, item)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case op.IsGeo():
		operand, err := parseGeoValue(field, op, value)
		return operand, err
	}
	operand, err := p.normalizeMember(field, value)
	return operand, err
}

// textOperand is what a text operand is matched as.
type textOperand int

const (
	// textKey is a `$has_key` member name.
	textKey textOperand = iota
	// textSubstring is a string's `$contains` substring.
	textSubstring
	// textPattern is a `$like` / `$ilike` pattern.
	textPattern
)

// normalizeText returns a `$has_key` name, a `$contains` substring or a
// `$like` / `$ilike` pattern, the last two held to MaxPatternLength. Enum
// and custom validators do not apply: the value is a fragment, not a field
// value.
func (p *FilterParser) normalizeText(field *FieldSchema, value any, kind textOperand) (any, error) {
	stored, _, err := corevalue.StoredValue(value)
	var v any
	if err == nil {
		v, err = corevalue.NormalizeScalar(core.FieldTypeString, reflect.Invalid, stored)
	}
	s, _ := v.(string) // FieldTypeString normalizes to a string
	if err == nil && kind != textKey {
		err = checkPatternLength(s, p.config)
	}
	if err == nil && kind == textPattern {
		err = filterbase.CheckLike(s)
	}
	if err != nil {
		err = filterbase.ValueMismatch(field.ExternalName, err)
		return nil, err
	}
	return v, nil
}

// checkPatternLength refuses text longer than config's MaxPatternLength
// characters (core.ParserConfig says why).
func checkPatternLength(text string, config *core.ParserConfig) error {
	limit := config.Effective().MaxPatternLength
	length := utf8.RuneCountInString(text)
	if length <= limit {
		return nil
	}
	err := fmt.Errorf("text of %d characters exceeds maximum %d", length, limit)
	return err
}

// normalizeDocument returns a JSON field's `$eq` / `$ne` / `$contains`
// value as a generic document, bounded like the filter itself: nesting by
// MaxDepth, values by MaxArraySize. Null is not a document comparison —
// `$null` tests for a missing value.
func (p *FilterParser) normalizeDocument(field *FieldSchema, value any) (any, error) {
	if value == nil {
		err := filterbase.FieldError(quarryerr.CodeValueTypeMismatch, field.ExternalName, "null is not a comparable document; use $null")
		return nil, err
	}
	// Before anything else reads it: a refusal below would name a path as
	// deep as the operand.
	if !jsondoc.Within(value, p.config.MaxDepth) {
		err := p.documentTooDeep(field)
		return nil, err
	}
	err := portableNumbers(value)
	if err != nil {
		err = filterbase.ValueMismatch(field.ExternalName, err)
		return nil, err
	}
	doc, err := corevalue.NormalizeJSON(value)
	if err != nil {
		err = filterbase.ValueMismatch(field.ExternalName, err)
		return nil, err
	}
	err = portableNumbers(doc)
	if err != nil {
		err = filterbase.ValueMismatch(field.ExternalName, err)
		return nil, err
	}
	// A Go value read through its JSON encoding shows its depth only now.
	depth, nodes := jsondoc.Shape(doc)
	if depth > p.config.MaxDepth {
		err = p.documentTooDeep(field)
		return nil, err
	}
	if nodes > p.config.MaxArraySize {
		err = filterbase.FieldError(quarryerr.CodeArrayTooLarge, field.ExternalName, fmt.Sprintf("document has %d values, maximum %d", nodes, p.config.MaxArraySize))
		return nil, err
	}
	return doc, nil
}

func (p *FilterParser) documentTooDeep(field *FieldSchema) error {
	err := filterbase.FieldError(quarryerr.CodeDepthExceeded, field.ExternalName, fmt.Sprintf("document depth exceeds maximum %d", p.config.MaxDepth))
	return err
}

// normalizeElements returns an array field's `$contains` value as the
// elements every match must hold, each normalized to the element type. A
// lone scalar means a one-element set.
func (p *FilterParser) normalizeElements(field *FieldSchema, value any) (any, error) {
	arr, ok := corevalue.AnySlice(value)
	if !ok {
		arr = []any{value}
	}
	if len(arr) > p.config.MaxArraySize {
		err := quarryerr.NewError(quarryerr.CodeArrayTooLarge, fmt.Sprintf("array size %d exceeds maximum %d", len(arr), p.config.MaxArraySize),
			quarryerr.WithField(field.ExternalName))
		return nil, err
	}
	// Enum values constrain elements; Validate judges a whole field value.
	elem := &FieldSchema{ExternalName: field.ExternalName, DataType: field.Elem, NumberKind: field.NumberKind, EnumValues: field.EnumValues}
	out := make([]any, len(arr))
	for i, item := range arr {
		v, err := p.normalizeMember(elem, item)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	// SQLite stores arrays as JSON text and compares their elements as JSON
	// numbers, so elements share the document domain.
	err := portableNumbers(out)
	if err != nil {
		err = filterbase.ValueMismatch(field.ExternalName, err)
		return nil, err
	}
	return out, nil
}

// portableNumbers rejects JSON numbers backends would compare differently
// (unportableNumber), naming the number's path in v. Rejecting the predicate
// keeps one answer on every backend instead of silently rounding it on some.
func portableNumbers(v any) error {
	path, reason := unportableNumber(v)
	if reason == "" {
		return nil
	}
	slices.Reverse(path)
	path = append(path, reason)
	err := errors.New(strings.Join(path, ": "))
	return err
}

// unportableNumber is the first number in v that backends would compare
// differently: an integer above math.MaxInt64 (SQLite reads it as a rounded
// REAL) or a decimal literal a float64 does not hold exactly (see
// corevalue.PortableDecimal). It returns why, "" for none, and the number's
// path from the inside out, which the caller joins once: an error wrapped at
// each level would copy the levels below it at every one.
func unportableNumber(v any) (path []string, reason string) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			path, reason = unportableNumber(e)
			if reason != "" {
				path = append(path, k)
				return path, reason
			}
		}
	case []any:
		for i, e := range x {
			path, reason = unportableNumber(e)
			if reason != "" {
				path = append(path, "["+strconv.Itoa(i)+"]")
				return path, reason
			}
		}
	case uint64:
		if x > math.MaxInt64 {
			reason = fmt.Sprintf("%d is outside the portable JSON integer range (int64)", x)
			return nil, reason
		}
	case json.Number:
		s := string(x)
		if !strings.ContainsAny(s, ".eE") {
			_, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				reason = s + " is outside the portable JSON integer range (int64)"
				return nil, reason
			}
			return nil, ""
		}
		if !corevalue.PortableDecimal(s) {
			reason = s + " has more precision than a float64 holds; send its shortest float64 form"
			return nil, reason
		}
	}
	return nil, ""
}

// normalizeMember runs one scalar through type normalization, the enum
// allowlist and the field's custom validator, in that order.
func (p *FilterParser) normalizeMember(field *FieldSchema, value any) (any, error) {
	v, err := p.normalizeScalar(field, value)
	if err != nil {
		code := quarryerr.CodeValueTypeMismatch
		if field.DataType == core.FieldTypeUUID {
			code = quarryerr.CodeInvalidUUID
		}
		err = filterbase.FieldError(code, field.ExternalName, err.Error(), quarryerr.WithCause(err))
		return nil, err
	}
	if len(field.EnumValues) > 0 {
		err = validateEnum(field.EnumValues, v)
		if err != nil {
			err = filterbase.FieldError(quarryerr.CodeInvalidEnumValue, field.ExternalName, err.Error())
			return nil, err
		}
	}
	if field.Validate != nil {
		err = field.Validate(v)
		if err != nil {
			err = filterbase.ValueMismatch(field.ExternalName, err)
			return nil, err
		}
	}
	return v, nil
}

// normalizeScalar converts one value to the canonical Go type for
// field.DataType via corevalue.NormalizeScalar, after reading it as the
// database holds it (corevalue.StoredValue): a policy's or a caller's Go value
// may be a driver.Valuer, which stands for the value it writes, and a
// decoded request value is its own. Timestamps additionally accept
// relative tokens (`now-7d`), resolved against the parser clock; a
// token-shaped value that cannot resolve is an error, never a literal passed
// through to SQL.
func (p *FilterParser) normalizeScalar(field *FieldSchema, value any) (any, error) {
	value, _, err := corevalue.StoredValue(value)
	if err != nil {
		return nil, err
	}
	if field.DataType == core.FieldTypeTimestamp {
		s, ok := value.(string)
		if ok {
			resolved, isToken, err := resolveRelativeTime(s, p.now())
			if err != nil {
				return nil, err
			}
			if isToken {
				scalar := corevalue.FormatTimestamp(resolved)
				return scalar, nil
			}
			_, err = time.Parse(time.RFC3339Nano, s)
			if err != nil {
				err = fmt.Errorf("invalid timestamp %q, expected RFC 3339 or a relative token such as now-7d", s)
				return nil, err
			}
		}
	}
	scalar, normalizeScalarErr := corevalue.NormalizeScalar(field.DataType, field.NumberKind, value)
	return scalar, normalizeScalarErr
}

func validateEnum(allowed []string, value any) error {
	s, ok := value.(string)
	if !ok {
		return nil
	}
	if core.EnumAllows(allowed, s) {
		return nil
	}
	err := fmt.Errorf("value '%s' not in allowed values %v", s, allowed)
	return err
}
