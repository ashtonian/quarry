package violation

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/decimals"
	"github.com/ashtonian/quarry/quarryerr"
)

// A database that refuses a value its column cannot hold (PostgreSQL's
// 22001 and 22003) names neither the column nor the row. The values the
// statement wrote and what the catalog declares of their columns tell both.

// fit is whether a column holds a value.
type fit uint8

const (
	// fitUnknown is a value, or a type, the catalog does not settle.
	fitUnknown fit = iota
	fitHeld
	fitRefused
)

// blameRange completes err, a ConstraintRange violation of a statement that
// wrote rows. It names the first value its column cannot hold: one a body gave
// before one the server filled. Where none is found and the server's all fit, the refused value is
// one the bodies gave, or one the database derives from them (a generated
// column's), so err names every member that may have given it. A counter, and
// a server's value of a type whose range is not known, may be the refused one
// instead: err then names no member, and the failure is the server's.
func blameRange(err *quarryerr.ConstraintError, rows []Row) {
	var filled *Value
	filledIndex := -1
	serverFits := true
	var given, unsettled []string
	for _, row := range rows {
		for _, v := range row.Values {
			verdict := v.fit()
			switch {
			case v.Member != "" && verdict == fitRefused:
				err.Columns, err.Members, err.Index = []string{v.Column}, []string{v.Member}, row.Index
				return
			case v.Member != "":
				given = appendNew(given, v.Member)
				if verdict == fitUnknown {
					unsettled = appendNew(unsettled, v.Member)
				}
			case verdict == fitRefused && filled == nil:
				filled, filledIndex = &v, row.Index
			case verdict != fitHeld:
				serverFits = false
			}
		}
	}
	if filled != nil {
		err.Columns, err.Index = []string{filled.Column}, filledIndex
		return
	}
	if !serverFits {
		return
	}
	err.Members = unsettled
	if len(unsettled) == 0 {
		err.Members = given
	}
	err.Index = soleIndex(rows)
}

const (
	// leastLimit is the least size, in bytes, PostgreSQL refuses a value for
	// whatever its column declares: an entry of a B-tree index is at most 2704
	// bytes, 12 of them its headers. Every other limit is larger.
	leastLimit = 2693
	// storedGrowth bounds how many times its JSON text's size an array or a
	// document takes stored, where each short element has a header.
	storedGrowth = 8
)

// blameLength completes err, the violation of a size limit of the database's by
// a statement that wrote rows. The database says at most which index it was, so
// err names the members that gave a value long enough to pass one alone, and the
// column and the row where that is one. Where none is, several values passed it
// together, and err names every member that gave text, an array or a document.
func blameLength(err *quarryerr.ConstraintError, rows []Row) {
	var long, unbounded []string
	var columns []string
	var holding []Row
	serverLong := false
	for _, row := range rows {
		holds := false
		for _, v := range row.Values {
			if !v.unbounded() {
				continue
			}
			passes := v.mayPass(leastLimit)
			switch {
			case passes && v.Member == "":
				serverLong = true
			case passes:
				long, columns = appendNew(long, v.Member), appendNew(columns, v.Column)
				holds = true
			case v.Member != "":
				unbounded = appendNew(unbounded, v.Member)
			}
		}
		if holds {
			holding = append(holding, row)
		}
	}
	switch {
	case len(long) > 0:
		err.Members, err.Index = long, soleIndex(holding)
		if len(columns) == 1 {
			err.Columns = columns
		}
	case !serverLong:
		err.Members, err.Index = unbounded, soleIndex(rows)
	}
}

// unbounded reports whether v's size is its own rather than its column type's,
// or the column's type is not known.
func (v Value) unbounded() bool {
	if v.composite() {
		return true
	}
	switch v.Declared.Base {
	case "", "text", "citext", "character varying", "character", "bytea", "numeric", "bit", "bit varying":
		return true
	}
	return false
}

// composite reports whether v's column holds an array or a document.
func (v Value) composite() bool {
	base := v.Declared.Base
	composite := strings.HasSuffix(base, "[]") || base == "json" || base == "jsonb"
	return composite
}

// mayPass reports whether v may take size bytes or more stored. One that is
// only part of what its column holds, a document's member or a value the
// database computes, may.
func (v Value) mayPass(size int) bool {
	if v.Part || v.Evaluated {
		return true
	}
	text, _ := storedText(v.Stored)
	stored := len(text)
	if v.composite() {
		stored *= storedGrowth
	}
	passes := stored >= size
	return passes
}

// errOverflow is why quarry refuses a number the database would take.
var errOverflow = errors.New("the database would store an infinity or zero in its place")

// Overflow is the violation of w, a write of r's table no statement of which
// is sent yet, that gives a real column a number the column cannot hold; nil
// for none. It names a value a body gave before one the server filled, as
// blameRange does. A database that stores such a number as an infinity or as
// zero (sqlwrite.Dialect.StoresOverflow) reports nothing to tell it by.
func Overflow(r *backend.Resource, w Written) *quarryerr.ConstraintError {
	var filled *quarryerr.ConstraintError
	for _, row := range w.Rows {
		for _, v := range row.Values {
			if !isReal(v.Declared) {
				continue
			}
			verdict := v.fit()
			if verdict != fitRefused {
				continue
			}
			err := &quarryerr.ConstraintError{Table: r.Table, Kind: quarryerr.ConstraintRange, Columns: []string{v.Column}, Index: row.Index, Err: errOverflow}
			if v.Member != "" {
				err.Members = []string{v.Member}
				return err
			}
			if filled == nil {
				filled = err
			}
		}
	}
	return filled
}

// HasReal reports whether one of columns, a table's, is a real or a list of
// them.
func HasReal(columns map[string]core.CatalogColumn) bool {
	for _, column := range columns {
		if isReal(column) {
			return true
		}
	}
	return false
}

func isReal(column core.CatalogColumn) bool {
	element := strings.TrimSuffix(column.Base, "[]")
	real32 := element == "real"
	return real32
}

// soleIndex is the batch position every one of rows is of, -1 where they are
// of several.
func soleIndex(rows []Row) int {
	if len(rows) == 0 {
		return -1
	}
	index := rows[0].Index
	for _, row := range rows[1:] {
		if row.Index != index {
			return -1
		}
	}
	return index
}

// fit is whether v's column holds it.
func (v Value) fit() fit {
	base, array := strings.CutSuffix(v.Declared.Base, "[]")
	judge, known := rangeOf(base, v.Declared)
	switch {
	case !known:
		return fitUnknown
	case judge == nil:
		return fitHeld
	case v.Evaluated, v.Part && base != "json" && base != "jsonb":
		return fitUnknown
	case v.Stored == nil:
		return fitHeld
	}
	text, ok := storedText(v.Stored)
	if !ok {
		return fitUnknown
	}
	if !array {
		verdict := judge(text)
		return verdict
	}
	verdict := elementsFit(text, judge)
	return verdict
}

// elementsFit is whether judge holds every element of text, a list's
// storage form.
func elementsFit(text string, judge func(string) fit) fit {
	var elements []json.RawMessage
	err := json.Unmarshal([]byte(text), &elements)
	if err != nil {
		return fitUnknown
	}
	verdict := fitHeld
	for _, element := range elements {
		value := string(element)
		if value[0] == '"' {
			err = json.Unmarshal(element, &value)
			if err != nil {
				return fitUnknown
			}
		}
		held := judge(value)
		switch held {
		case fitRefused:
			return fitRefused
		case fitUnknown:
			verdict = fitUnknown
		}
	}
	return verdict
}

// storedText is stored, a value in its storage form, as text.
func storedText(stored any) (string, bool) {
	switch v := stored.(type) {
	case string:
		return v, true
	case []byte:
		text := string(v)
		return text, true
	case int64:
		text := strconv.FormatInt(v, 10)
		return text, true
	case float64:
		text := strconv.FormatFloat(v, 'g', -1, 64)
		return text, true
	}
	return "", false
}

// rangeOf is how a column's values of type base, which column declares, are
// judged by their text, and whether base is a type whose range is known. A
// nil judge is a type no value of its own is out of the range of.
func rangeOf(base string, column core.CatalogColumn) (judge func(string) fit, known bool) {
	switch base {
	case "text", "citext", "boolean", "uuid", "date", "bytea", "inet", "cidr", "macaddr", "interval",
		"timestamp without time zone", "timestamp with time zone", "time without time zone", "time with time zone":
		return nil, true
	case "character varying", "character":
		if column.Length == 0 {
			return nil, true
		}
		judge = func(text string) fit {
			// Spaces past the limit are cut, as the SQL standard has it.
			held := utf8.RuneCountInString(strings.TrimRight(text, " ")) <= column.Length
			verdict := fitWhere(held)
			return verdict
		}
		return judge, true
	case "bit varying", "bit":
		judge = func(text string) fit {
			held := column.Length == 0 || len(text) == column.Length || len(text) < column.Length && base == "bit varying"
			verdict := fitWhere(held)
			return verdict
		}
		return judge, true
	case "smallint", "integer", "bigint":
		least, greatest, _ := corebase.IntegerRange(base)
		judge = integerRange(least, greatest)
		return judge, true
	case "numeric":
		judge = numericRange(column.Numeric)
		return judge, true
	case "real":
		judge = floatRange(32)
		return judge, true
	case "double precision":
		judge = floatRange(64)
		return judge, true
	case "json", "jsonb":
		return documentFit, true
	}
	return nil, column.Enum
}

func fitWhere(held bool) fit {
	if held {
		return fitHeld
	}
	return fitRefused
}

// integerRange judges a whole number of a column that holds least to
// greatest.
func integerRange(least, greatest int64) func(string) fit {
	lo, hi := strconv.FormatInt(least, 10), strconv.FormatInt(greatest, 10)
	judge := func(text string) fit {
		number, err := core.DecimalText(text)
		if err != nil || strings.Contains(number, ".") {
			return fitUnknown
		}
		held := core.CompareDecimalText(number, lo) >= 0 && core.CompareDecimalText(number, hi) <= 0
		verdict := fitWhere(held)
		return verdict
	}
	return judge
}

// numericRange judges a number of a numeric column that declares digits, nil
// for none: the database rounds it to the scale before it counts them.
func numericRange(digits *core.Numeric) func(string) fit {
	judge := func(text string) fit {
		number, err := core.DecimalText(text)
		if err != nil {
			return fitUnknown
		}
		if digits == nil {
			return fitHeld
		}
		rounded, err := decimals.Round(number, int64(digits.Scale))
		if err != nil {
			return fitUnknown
		}
		held := decimals.Fits(rounded, int64(digits.Precision), int64(digits.Scale))
		verdict := fitWhere(held)
		return verdict
	}
	return judge
}

// floatRange judges a number of a float column of bits bits: one it holds is
// neither an infinity nor zero there unless it is one.
func floatRange(bits int) func(string) fit {
	judge := func(text string) fit {
		number, err := core.DecimalText(text)
		if err != nil {
			return fitUnknown
		}
		nearest, err := strconv.ParseFloat(number, bits)
		vanishes := nearest == 0 && number != "0"
		held := err == nil && !vanishes
		verdict := fitWhere(held)
		return verdict
	}
	return judge
}

// The digits a number of a document may have on either side of its point,
// PostgreSQL's limits for a numeric.
const (
	maxDocumentWhole    = 131072
	maxDocumentFraction = 16383
)

// documentFit is whether a jsonb column holds text, a JSON document: it
// keeps every number as a numeric. A json one keeps any, but a write that
// merges into it or compares it reads it as jsonb.
func documentFit(text string) fit {
	decoder := jsontext.NewDecoder(strings.NewReader(text), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	for {
		token, err := decoder.ReadToken()
		if err != nil {
			// The end, or text that is no JSON, which is no range's to refuse.
			return fitHeld
		}
		kind := token.Kind()
		if kind != '0' {
			continue
		}
		literal, ok := corebase.ScanNumber(token.String())
		if ok && !numberHeld(literal) {
			return fitRefused
		}
	}
}

// numberHeld reports whether a numeric holds number.
func numberHeld(number corebase.NumberLiteral) bool {
	whole := strings.TrimLeft(number.IntDigits, "0")
	significant := strings.TrimLeft(number.IntDigits+number.FracDigits, "0")
	if significant == "" {
		return true
	}
	exponent := number.Exponent()
	before := int64(len(whole)) + exponent
	after := int64(len(number.FracDigits)) - exponent
	held := before <= maxDocumentWhole && after <= maxDocumentFraction
	return held
}
