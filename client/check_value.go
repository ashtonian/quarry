package client

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The data types a check reads a value by (ValueSchema.DataType).
const (
	dataTypeArray     = "array"
	dataTypeString    = "string"
	dataTypeBool      = "bool"
	dataTypeInt       = "int"
	dataTypeFloat     = "float"
	dataTypeDecimal   = "decimal"
	dataTypeDate      = "date"
	dataTypeTimestamp = "timestamp"
	dataTypeTime      = "time"
	dataTypeInterval  = "interval"
	dataTypeInet      = "inet"
	dataTypeCIDR      = "cidr"
	dataTypeMACAddr   = "macaddr"
	dataTypeUUID      = "uuid"
	dataTypeBytes     = "bytes"
)

// wireString is the wire form of a value sent as a JSON string holding it
// (ValueSchema.Wire).
const wireString = "string"

// invalidValue is the refusal of the value at at (E2077).
func invalidValue(at, format string, args ...any) *Error {
	refused := &Error{Code: CodePatchValueInvalid, Path: at, Message: fmt.Sprintf("invalid value for path %q: %s", at, fmt.Sprintf(format, args...))}
	return refused
}

// brokenConstraint is the refusal of the value at at for the constraint
// named, whose limit is limit, as the server details one.
func brokenConstraint(at, constraint, limit, format string, args ...any) *Error {
	refused := invalidValue(at, format, args...)
	refused.Details = map[string]any{"constraint": constraint, "limit": limit}
	return refused
}

// nullRefusal is the refusal of a null at at, whose schema takes none.
func nullRefusal(at string, schema *ValueSchema) []*Error {
	if schema.Nullable || schema.Relation {
		return nil
	}
	refused := invalidValue(at, "null is not valid for %s", schema.DataType)
	if schema.MinItems != nil && *schema.MinItems > 0 {
		refused = brokenConstraint(at, "minitems", strconv.Itoa(*schema.MinItems), "null holds no element, and at least %d are needed", *schema.MinItems)
	}
	refusals := []*Error{refused}
	return refusals
}

// typeRefusal is the refusal of value, not null, that is not of schema's
// type: an array of its element type, a scalar in its wire form and within
// its number kind. Nil for one that is, and for a shape the server alone
// judges (a JSON document, a timestamp's spelling).
func typeRefusal(at string, value any, schema *ValueSchema) *Error {
	if schema.DataType != dataTypeArray {
		if !holdsScalar(value, schema.DataType, schema.Wire, schema.NumberKind) {
			refused := invalidValue(at, "expected %s, got %s", wireType(schema.DataType, schema.Wire), jsonText(value))
			return refused
		}
		return nil
	}
	items, ok := value.([]any)
	if !ok {
		refused := invalidValue(at, "expected an array, got %s", jsonText(value))
		return refused
	}
	for i, item := range items {
		refused := elementRefusal(at, item, schema)
		if refused != nil {
			refused.Message = fmt.Sprintf("%s (element %d)", refused.Message, i)
			return refused
		}
	}
	return nil
}

// elementRefusal is the refusal of item as an element of the array schema
// describes.
func elementRefusal(at string, item any, schema *ValueSchema) *Error {
	if schema.Elem == "" || holdsScalar(item, schema.Elem, "", schema.NumberKind) {
		return nil
	}
	refused := invalidValue(at, "expected %s elements, got %s", schema.Elem, jsonText(item))
	return refused
}

// constraintRefusals are the constraints value, of schema's type, breaks:
// its enum and bounds, each element's of an array, and a list's counts.
func constraintRefusals(at string, value any, schema *ValueSchema) []*Error {
	var refusals []*Error
	items, isList := value.([]any)
	switch {
	case schema.DataType == dataTypeArray:
		for _, item := range items {
			refusals = append(refusals, tagRefusals(at, item, schema.Elem, schema)...)
		}
	case schema.Wire == wireString:
		held, _ := quotedValue(value, schema.DataType, schema.NumberKind)
		refusals = tagRefusals(at, held, schema.DataType, schema)
	default:
		refusals = tagRefusals(at, value, schema.DataType, schema)
	}
	if !isList {
		return refusals
	}
	if schema.MinItems != nil && len(items) < *schema.MinItems {
		refusals = append(refusals, brokenConstraint(at, "minitems", strconv.Itoa(*schema.MinItems), "%d elements, at least %d are needed", len(items), *schema.MinItems))
	}
	if schema.MaxItems != nil && len(items) > *schema.MaxItems {
		refusals = append(refusals, brokenConstraint(at, "maxitems", strconv.Itoa(*schema.MaxItems), "%d elements, at most %d are taken", len(items), *schema.MaxItems))
	}
	return refusals
}

// lengthRefusals are the length bounds of schema a value of length units
// breaks.
func lengthRefusals(at string, length int, units string, schema *ValueSchema) []*Error {
	var refusals []*Error
	if schema.MinLength != nil && length < *schema.MinLength {
		refusals = append(refusals, brokenConstraint(at, "minlen", strconv.Itoa(*schema.MinLength), "%d %s, at least %d are needed", length, units, *schema.MinLength))
	}
	if schema.MaxLength != nil && length > *schema.MaxLength {
		refusals = append(refusals, brokenConstraint(at, "maxlen", strconv.Itoa(*schema.MaxLength), "%d %s, at most %d are taken", length, units, *schema.MaxLength))
	}
	return refusals
}

// tagRefusals are the enum and bounds of schema that value, of dataType,
// breaks.
func tagRefusals(at string, value any, dataType string, schema *ValueSchema) []*Error {
	var refusals []*Error
	text, isText := value.(string)
	if isText && len(schema.EnumValues) > 0 && !slices.Contains(schema.EnumValues, text) {
		values := strings.Join(schema.EnumValues, ",")
		refusals = append(refusals, brokenConstraint(at, "enum", values, "%q is not one of %s", text, values))
	}
	if dataType == dataTypeString && isText {
		length := utf8.RuneCountInString(text)
		refusals = append(refusals, lengthRefusals(at, length, "characters", schema)...)
		return refusals
	}
	if dataType == dataTypeBytes && isText {
		raw, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			// The server judges the spelling.
			return refusals
		}
		refusals = append(refusals, lengthRefusals(at, len(raw), "bytes", schema)...)
		return refusals
	}
	if schema.Minimum != "" {
		order := compareBound(value, schema.Minimum, dataType, schema.NumberKind)
		if order < 0 {
			refusals = append(refusals, brokenConstraint(at, "min", schema.Minimum, "%s is less than %s", jsonText(value), schema.Minimum))
		}
	}
	if schema.Maximum != "" {
		order := compareBound(value, schema.Maximum, dataType, schema.NumberKind)
		if order > 0 {
			refusals = append(refusals, brokenConstraint(at, "max", schema.Maximum, "%s is more than %s", jsonText(value), schema.Maximum))
		}
	}
	if schema.Precision != nil && schema.Scale != nil && dataType == dataTypeDecimal {
		number, ok := decimalOf(value)
		if ok && !number.fits(*schema.Precision, *schema.Scale) {
			limit := fmt.Sprintf("%d,%d", *schema.Precision, *schema.Scale)
			refusals = append(refusals, brokenConstraint(at, "numeric", limit, "%s does not fit numeric(%s)", jsonText(value), limit))
		}
	}
	return refusals
}

// compareBound orders value, a number of dataType, against bound as the
// server does: a float at its kind's precision, both rounded alike, an
// integer or a decimal exactly. 0 for a value that is no such number.
func compareBound(value any, bound, dataType, kind string) int {
	if dataType == dataTypeFloat {
		number, ok := value.(json.Number)
		if !ok {
			return 0
		}
		bits := 64
		if kind == "float32" {
			bits = 32
		}
		held, err := strconv.ParseFloat(number.String(), bits)
		if err != nil {
			return 0
		}
		limit, err := strconv.ParseFloat(bound, bits)
		if err != nil {
			return 0
		}
		switch {
		case held < limit:
			return -1
		case held > limit:
			return 1
		}
		return 0
	}
	if dataType != dataTypeInt && dataType != dataTypeDecimal {
		return 0
	}
	held, ok := decimalOf(value)
	if !ok {
		return 0
	}
	limit, ok := parseDecimal(bound)
	if !ok {
		return 0
	}
	order := held.compare(limit)
	return order
}

// membershipRefusals are those of value, a relation's keys: a list of keys
// of schema's element type, or of arrays of a value per key column (E2077),
// none null (E2118), at most most of them once repeats are removed (E2119;
// 0 is unlimited).
func membershipRefusals(at string, value any, schema *ValueSchema, most int) []*Error {
	keys, ok := value.([]any)
	if !ok {
		refused := invalidValue(at, "a relation takes an array of keys, got %s", jsonText(value))
		refusals := []*Error{refused}
		return refusals
	}
	if slices.Contains(keys, nil) {
		refused := []*Error{{Code: CodeRelationValueInvalid, Path: at, Message: fmt.Sprintf("path %q takes keys, which are never null", at)}}
		return refused
	}
	columns := schema.Key
	if len(columns) <= 1 {
		columns = []RelationKeySchema{{DataType: schema.Elem, Wire: schema.Wire, NumberKind: schema.NumberKind}}
	}
	distinct := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		parts := []any{key}
		if len(columns) > 1 {
			parts, _ = key.([]any)
		}
		identity, held := keyIdentity(parts, columns)
		if !held {
			refused := invalidValue(at, "%s is no key of the relation", jsonText(key))
			refusals := []*Error{refused}
			return refusals
		}
		distinct[identity] = struct{}{}
	}
	if most > 0 && len(distinct) > most {
		refused := []*Error{{Code: CodeRelationPatchTooLarge, Path: at, Message: fmt.Sprintf("path %q names %d keys, and one write names at most %d", at, len(distinct), most)}}
		return refused
	}
	return nil
}

// keyIdentity is one text for every spelling of the key parts holds, and
// whether it is a key of columns.
func keyIdentity(parts []any, columns []RelationKeySchema) (string, bool) {
	if len(parts) != len(columns) {
		return "", false
	}
	texts := make([]any, len(parts))
	for i, column := range columns {
		if column.DataType != "" && !holdsScalar(parts[i], column.DataType, column.Wire, column.NumberKind) {
			return "", false
		}
		texts[i] = parts[i]
		if column.DataType == dataTypeInt || column.DataType == dataTypeDecimal {
			number, ok := decimalOf(parts[i])
			if ok {
				texts[i] = number.text()
			}
		}
	}
	data, err := json.Marshal(texts)
	if err != nil {
		return "", false
	}
	identity := string(data)
	return identity, true
}

// holdsScalar reports whether value is one of dataType in wire form wire,
// an integer within kind. A type whose shape or spelling the server alone
// judges holds any value of its JSON type.
func holdsScalar(value any, dataType, wire, kind string) bool {
	if wire == wireString {
		_, ok := quotedValue(value, dataType, kind)
		return ok
	}
	switch dataType {
	case dataTypeDate:
		text, ok := value.(string)
		if !ok {
			return false
		}
		date, err := time.Parse(time.DateOnly, text)
		civil := err == nil && date.Year() >= 1
		return civil
	case dataTypeString, dataTypeTimestamp, dataTypeTime, dataTypeInterval, dataTypeInet, dataTypeCIDR, dataTypeMACAddr, dataTypeUUID, dataTypeBytes:
		_, ok := value.(string)
		return ok
	case dataTypeBool:
		_, ok := value.(bool)
		return ok
	case dataTypeInt:
		number, ok := value.(json.Number)
		if !ok {
			return false
		}
		within := integerWithin(number.String(), kind)
		return within
	case dataTypeFloat:
		number, ok := value.(json.Number)
		if !ok {
			return false
		}
		held := isFinite(number.String())
		return held
	case dataTypeDecimal:
		_, ok := decimalOf(value)
		return ok
	}
	return true
}

// quotedValue is the value a JSON string holds as its JSON text, and
// whether it holds one of dataType: a number, a json.Number, or a bool, which
// also travels bare.
func quotedValue(value any, dataType, kind string) (any, bool) {
	flag, isFlag := value.(bool)
	if isFlag && dataType == dataTypeBool {
		return flag, true
	}
	text, ok := value.(string)
	if !ok {
		return nil, false
	}
	switch dataType {
	case dataTypeBool:
		truth := text == "true"
		held := truth || text == "false"
		return truth, held
	case dataTypeInt:
		number := json.Number(text)
		within := integerWithin(text, kind)
		return number, within
	case dataTypeFloat:
		number := json.Number(text)
		held := numberText.MatchString(text) && isFinite(text)
		return number, held
	}
	return nil, false
}

func isFinite(text string) bool {
	number, err := strconv.ParseFloat(text, 64)
	finite := err == nil && !math.IsInf(number, 0) && !math.IsNaN(number)
	return finite
}

// integerWithin reports whether text, a JSON number however it is spelled,
// is an integer of the Go kind kind; of any 64-bit kind for one this package
// does not know.
func integerWithin(text, kind string) bool {
	number, ok := parseDecimal(text)
	if !ok {
		return false
	}
	integer, ok := number.integer()
	if !ok {
		return false
	}
	name, unsigned := strings.CutPrefix(kind, "uint")
	if !unsigned {
		name = strings.TrimPrefix(kind, "int")
	}
	bits, err := strconv.Atoi(name)
	if err != nil {
		bits = 64
	}
	within := integer.IsInt64() && fitsSigned(integer.Int64(), bits)
	if unsigned {
		within = integer.IsUint64() && integer.BitLen() <= bits
	} else if kind == "" {
		within = integer.IsInt64() || integer.IsUint64()
	}
	return within
}

func fitsSigned(n int64, bits int) bool {
	shift := 64 - bits
	fits := n<<shift>>shift == n
	return fits
}

func wireType(dataType, wire string) string {
	if wire != wireString {
		return dataType
	}
	quoted := fmt.Sprintf("the %s as a JSON string holding it", dataType)
	return quoted
}

// longestShown is the most bytes of a value a message carries.
const longestShown = 64

// jsonText is value as JSON, cut short for a message's sake.
func jsonText(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		text := fmt.Sprintf("%T", value)
		return text
	}
	if len(data) > longestShown {
		cut := strings.ToValidUTF8(string(data[:longestShown]), "") + "…"
		return cut
	}
	text := string(data)
	return text
}

// emptyValue reports a value a type may leave out of its document for being
// empty: "", 0, in either wire form, or a list of no elements.
func emptyValue(value any) bool {
	switch v := value.(type) {
	case []any:
		empty := len(v) == 0
		return empty
	case string:
		number, ok := parseDecimal(v)
		zero := v == "" || ok && number.coefficient.Sign() == 0
		return zero
	case json.Number:
		number, ok := parseDecimal(v.String())
		zero := ok && number.coefficient.Sign() == 0
		return zero
	}
	return false
}

// emptyObject reports an object that holds nothing: each of its members null,
// false, an emptyValue, or such an object.
func emptyObject(object map[string]any) bool {
	for _, value := range object {
		nested, isObject := value.(map[string]any)
		empty := value == nil || value == false || emptyValue(value) || isObject && emptyObject(nested)
		if !empty {
			return false
		}
	}
	return true
}

// decimal is a number held exactly, coefficient × 10^exponent.
type decimal struct {
	coefficient *big.Int
	exponent    int
}

// maxDecimalDigits is the most digits a decimal holds in plain notation, the
// server's bound (quarry's core.MaxDecimalDigits).
const maxDecimalDigits = 1000

// decimalOf is the decimal value holds: a JSON number, or a string in the
// JSON number grammar.
func decimalOf(value any) (decimal, bool) {
	switch v := value.(type) {
	case json.Number:
		number, ok := parseDecimal(v.String())
		return number, ok
	case string:
		number, ok := parseDecimal(v)
		return number, ok
	}
	return decimal{}, false
}

// parseDecimal reads text, a JSON number of at most maxDecimalDigits digits
// in plain notation.
func parseDecimal(text string) (decimal, bool) {
	parts := numberText.FindStringSubmatch(text)
	if parts == nil {
		return decimal{}, false
	}
	whole, fraction := parts[1], parts[2]
	exponent := 0
	if parts[3] != "" {
		written, err := strconv.ParseInt(parts[3], 10, 32)
		if err != nil {
			return decimal{}, false
		}
		exponent = int(written)
	}
	digits := whole + fraction
	width := plainWidth(digits, len(whole)+exponent)
	if width > maxDecimalDigits {
		return decimal{}, false
	}
	coefficient, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return decimal{}, false
	}
	sign := coefficient.Sign()
	if sign == 0 {
		zero := decimal{coefficient: coefficient}
		return zero, true
	}
	if strings.HasPrefix(text, "-") {
		coefficient.Neg(coefficient)
	}
	number := decimal{coefficient: coefficient, exponent: exponent - len(fraction)}
	return number, true
}

// plainWidth is how many digits digits × 10^(point − len(digits)) has in
// plain notation: the "0" of "0.…" and the zeros between the point and the
// first significant digit included.
func plainWidth(digits string, point int) int {
	significant := strings.TrimLeft(digits, "0")
	if significant == "" {
		return 1
	}
	point -= len(digits) - len(significant)
	significant = strings.TrimRight(significant, "0")
	width := max(point, len(significant))
	if point <= 0 {
		width = 1 - point + len(significant)
	}
	return width
}

// compare orders d against other exactly.
func (d decimal) compare(other decimal) int {
	exponent := min(d.exponent, other.exponent)
	order := d.scaled(exponent).Cmp(other.scaled(exponent))
	return order
}

// scaled is d's coefficient at exponent, no more than d's own.
func (d decimal) scaled(exponent int) *big.Int {
	scale := powerOfTen(d.exponent - exponent)
	scaled := new(big.Int).Mul(d.coefficient, scale)
	return scaled
}

func powerOfTen(n int) *big.Int {
	power := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
	return power
}

// integer is the integer d holds, false where it has a fraction.
func (d decimal) integer() (*big.Int, bool) {
	if d.exponent >= 0 {
		integer := d.scaled(0)
		return integer, true
	}
	integer, fraction := new(big.Int).QuoRem(d.coefficient, powerOfTen(-d.exponent), new(big.Int))
	whole := fraction.Sign() == 0
	return integer, whole
}

// fits reports whether a numeric(precision, scale) column holds d as it is.
func (d decimal) fits(precision, scale int) bool {
	digits := new(big.Int).Abs(d.coefficient).String()
	if digits == "0" {
		return true
	}
	significant := strings.TrimRight(digits, "0")
	last := d.exponent + len(digits) - len(significant)
	fits := last >= -scale && len(digits)+d.exponent+scale <= precision
	return fits
}

// text is one spelling of d, the same for every spelling of its value.
func (d decimal) text() string {
	digits := d.coefficient.String()
	significant := strings.TrimRight(digits, "0")
	if significant == "" || significant == "-" {
		return "0"
	}
	text := fmt.Sprintf("%se%d", significant, d.exponent+len(digits)-len(significant))
	return text
}
