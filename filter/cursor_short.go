package filter

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/quarryerr"
)

// maxWholeValue is the longest text, in bytes, a cursor that is too long
// with its values whole keeps so, and the most it keeps of a longer one.
const maxWholeValue = 128

// shortDigestLen is the bytes of a value's SHA-256 a ShortValue keeps.
const shortDigestLen = 16

// ShortValue stands in a PageToken for a sort value too long to carry: its
// start, and a digest that tells the whole value when the row is read back
// (CursorPlan.ReadBack).
type ShortValue struct {
	start  string
	digest string
}

func newShortValue(text string) ShortValue {
	end := min(len(text), maxWholeValue)
	for end > 0 && end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	short := ShortValue{start: text[:end], digest: shortDigest(text)}
	return short
}

func shortDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	digest := string(sum[:shortDigestLen])
	return digest
}

// standsFor reports whether v was made of value.
func (v ShortValue) standsFor(value any) bool {
	text, isText := value.(string)
	if !isText {
		return false
	}
	same := shortDigest(text) == v.digest
	return same
}

// wire is v as a cursor carries it: a list, which a release that predates
// ShortValue refuses as it does any value that is no scalar
// (cursorGeneration).
func (v ShortValue) wire() []any {
	wire := []any{v.start, []byte(v.digest)}
	return wire
}

func readShortValue(wire []any) (ShortValue, bool) {
	if len(wire) != 2 {
		return ShortValue{}, false
	}
	start, startIsText := wire[0].(string)
	digest, digestIsBytes := wire[1].([]byte)
	if !startIsText || !digestIsBytes || len(digest) != shortDigestLen {
		return ShortValue{}, false
	}
	short := ShortValue{start: start, digest: string(digest)}
	return short, true
}

// Short reports whether t carries a value cut short (ShortValue), which its
// row is read back for (CursorPlan.Resume).
func (t *PageToken) Short() bool {
	if t == nil {
		return false
	}
	short := slices.ContainsFunc(t.Fields, func(f CursorField) bool {
		_, isShort := f.Value.(ShortValue)
		return isShort
	})
	return short
}

// shortens reports whether a cursor of p may carry k's value short: p's list
// reads rows back, by columns k is none of, and k's values travel as text
// with no bound on its length.
func (p CursorPlan) shortens(k CursorKey) bool {
	if len(p.ReadBack) == 0 || slices.Contains(p.ReadBack, k.Column) {
		return false
	}
	t := k.valueType()
	unbounded := (t.Type == core.FieldTypeString && t.Enum == nil) || t.Type == core.FieldTypeDecimal || !core.IsKeyType(t.Type)
	return unbounded
}

// shortened is token with each value over maxWholeValue that p shortens cut
// short.
func (p CursorPlan) shortened(token *PageToken) *PageToken {
	short := &PageToken{Fields: slices.Clone(token.Fields), Reverse: token.Reverse}
	for i, k := range p.Keys {
		text, isText := short.Fields[i].Value.(string)
		if isText && len(text) > maxWholeValue && p.shortens(k) {
			short.Fields[i].Value = newShortValue(text)
		}
	}
	return short
}

// keyTooLarge is E2065 for a cursor of size bytes whose sort values are
// already short, so that its row's key is what does not fit.
func (p CursorPlan) keyTooLarge(size int) error {
	names := make([]string, 0, len(p.ReadBack))
	for _, k := range p.Keys {
		if slices.Contains(p.ReadBack, k.Column) {
			names = append(names, k.Name)
		}
	}
	err := quarryerr.NewError(quarryerr.CodeCursorTooLarge, fmt.Sprintf("the key (%s) of the row at this page boundary makes its cursor %d bytes, over the %d-byte limit", strings.Join(names, ", "), size, maxCursorLen))
	return err
}

// Resume is token, which carries values cut short (PageToken.Short), with
// every value whole: the position the next page is read from. row is the
// token (Token) of the row token's key names as it reads now, nil when the
// list's scope holds no such row.
//
// A row that was deleted or given another value no longer tells where the
// page before ended. The position is then the start of the first value the
// row no longer holds: no row the walk has yet to reach is passed over, and
// a row whose value has the same start may be read again. It is nil, the
// first page, where that value is no text that orders by code point, whose
// start places nothing.
func (p CursorPlan) Resume(token, row *PageToken) *PageToken {
	whole := &PageToken{Fields: slices.Clone(token.Fields), Reverse: token.Reverse}
	lost := -1
	held := row != nil
	for i, f := range token.Fields {
		short, isShort := f.Value.(ShortValue)
		if !isShort {
			continue
		}
		held = held && short.standsFor(row.Fields[i].Value)
		if held {
			whole.Fields[i].Value = row.Fields[i].Value
			continue
		}
		if lost < 0 {
			lost = i
		}
		whole.Fields[i].Value = p.Keys[i].startValue(short)
	}
	if lost < 0 {
		return whole
	}
	short, _ := token.Fields[lost].Value.(ShortValue)
	bound, placed := p.Keys[lost].boundBefore(short, token.Reverse)
	if !placed {
		return nil
	}
	whole.Fields[lost].Value = bound
	return whole
}

// boundBefore is a value of k no value with short's start comes before in
// the walk, backwards when reverse is set, and which has not that start
// itself unless it is the start alone. ok is false where there is none.
func (k CursorKey) boundBefore(short ShortValue, reverse bool) (bound string, ok bool) {
	if k.DataType != core.FieldTypeString || k.Enum != nil {
		return "", false
	}
	ascending := (k.Direction == SortDesc) == reverse
	if ascending {
		return short.start, true
	}
	bound, ok = textAfter(short.start)
	return bound, ok
}

// startValue is a value of k's type made of short's start, for a key after
// the one that places a position, whose value then places nothing.
func (k CursorKey) startValue(short ShortValue) string {
	t := k.valueType()
	if t.Type == core.FieldTypeDecimal {
		number := strings.TrimSuffix(short.start, ".")
		return number
	}
	return short.start
}

// textAfter is the least text, by code point, after every text that starts
// with start: start with its last character that has a successor replaced by
// it. ok is false when none has.
func textAfter(start string) (after string, ok bool) {
	for start != "" {
		last, size := utf8.DecodeLastRuneInString(start)
		start = start[:len(start)-size]
		next := last + 1
		if !utf8.ValidRune(next) && next < utf8.MaxRune {
			next = 0xE000 // past the surrogates, which are no characters
		}
		if utf8.ValidRune(next) {
			after = start + string(next)
			return after, true
		}
	}
	return "", false
}
