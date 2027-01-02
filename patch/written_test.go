//go:build unit

package patch_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/rowtype"
)

type (
	// writtenBase and WrittenShared are promoted into writtenShapes, the
	// second through a pointer a document allocates only where it names a
	// member of it, and writtenDeep through two.
	writtenBase struct {
		Base string `json:"base"`
	}
	WrittenDeep struct {
		Deep int `json:"deep"`
	}
	WrittenShared struct {
		*WrittenDeep

		Shared  int    `json:"shared"`
		Blank   string `json:"blank,omitempty"`
		Unnamed int    `json:"-"`
	}
	writtenPrivate struct {
		Hidden int `json:"hidden"`
	}
	// writtenJudge says itself what omitzero leaves out.
	writtenJudge struct {
		N int `json:"n"`
	}
	// writtenShapes has a member of every form, tagged every way.
	writtenShapes struct {
		writtenBase
		*WrittenShared

		Quoted      int64          `json:"quoted,string"`
		QuotedFlag  *bool          `json:"quoted_flag,string,omitempty"`
		QuotedText  string         `json:"quoted_text,string"`
		QuotedFloat float32        `json:"quoted_float,omitzero,string"`
		Judge       writtenJudge   `json:"judge,omitzero"`
		Zero        writtenBase    `json:"zero,omitzero"`
		Pair        [2]writtenBase `json:"pair,omitzero"`
		None        [0]int         `json:"none,omitempty"`
		Wait        time.Duration  `json:"wait"`
		Number      json.Number    `json:"number"`
		Raw         json.RawMessage
		Any         any            `json:"any,omitempty"`
		Next        *writtenShapes `json:"next,omitempty"`
	}
	// writtenByPointer is written by its pointer alone: held by value where
	// encoding/json cannot take its address, it is written as its members.
	writtenByPointer struct {
		N int `json:"n"`
	}
	// writtenDeeper is sent as a number and writes itself as lists of it.
	writtenDeeper int
	// writtenLink is a struct of itself alone.
	writtenLink struct {
		Next *writtenLink `json:"next"`
	}
	// writtenChain is a struct that nests in itself and writes no zero value.
	writtenChain struct {
		Next   *writtenChain  `json:"next,omitempty"`
		Held   *writtenDeeper `json:"held,omitempty"`
		Judged writtenDeeper  `json:"judged,omitzero"`
	}
	// writtenUnreachable promotes a member through a pointer no decode can
	// allocate.
	writtenUnreachable struct {
		*writtenPrivate

		N int `json:"n"`
	}
)

func (j writtenJudge) IsZero() bool {
	zero := j.N == 1
	return zero
}

func (d writtenDeeper) IsZero() bool {
	zero := d == 0
	return zero
}

func (d writtenDeeper) MarshalJSON() ([]byte, error) {
	written := fmt.Appendf(nil, "[[%d]]", int(d))
	return written, nil
}

func (*writtenByPointer) MarshalJSON() ([]byte, error) {
	written := []byte(`{"n":7}`)
	return written, nil
}

// writtenTypes are the document types this package's tests declare, and the
// forms of value they do not: every type a write is held to.
func writtenTypes() []reflect.Type {
	types := []reflect.Type{
		reflect.TypeFor[writtenShapes](), reflect.TypeFor[writtenUnreachable](), reflect.TypeFor[writtenByPointer](), reflect.TypeFor[[]writtenByPointer](), reflect.TypeFor[writtenChain](),

		reflect.TypeFor[membershipRow](), reflect.TypeFor[applyDeclaredRow](), reflect.TypeFor[benchSpec](), reflect.TypeFor[benchDevice](),
		reflect.TypeFor[boundedDoc](), reflect.TypeFor[countedDoc](), reflect.TypeFor[clearRow](), reflect.TypeFor[composedAddress](),
		reflect.TypeFor[constrainedPatch](), reflect.TypeFor[constraintLimits](), reflect.TypeFor[invoice](),
		reflect.TypeFor[declaredLabel](), reflect.TypeFor[declaredItems](), reflect.TypeFor[declaredPair](), reflect.TypeFor[declaredObjectLabel](),
		reflect.TypeFor[declaredWords](), reflect.TypeFor[declaredNode](), reflect.TypeFor[map[declaredMapKey]int](), reflect.TypeFor[declaredDecodedInt](),
		reflect.TypeFor[declaredDecodedString](), reflect.TypeFor[declaredPointerMarshal](), reflect.TypeFor[declaredRejectZero](),
		reflect.TypeFor[judgedRow](), reflect.TypeFor[documentRow](), reflect.TypeFor[documentProfile](), reflect.TypeFor[documentAddress](),
		reflect.TypeFor[signedDocument](), reflect.TypeFor[titledDocument](), reflect.TypeFor[requiredLine](), reflect.TypeFor[requiredSpec](),
		reflect.TypeFor[taggedProfile](), reflect.TypeFor[defaultedLine](), reflect.TypeFor[slottedDocument](),
		reflect.TypeFor[answerStep](), reflect.TypeFor[answerMust](), reflect.TypeFor[answerDoc](), reflect.TypeFor[ownedRow](),
		reflect.TypeFor[typedRole](), reflect.TypeFor[typedText](), reflect.TypeFor[presentRow](), reflect.TypeFor[createdRow](),
		reflect.TypeFor[codecDims](), reflect.TypeFor[memberProfile](), reflect.TypeFor[memberAddress](), reflect.TypeFor[strictLabel](),
		reflect.TypeFor[labelledDoc](), reflect.TypeFor[orderDims](), reflect.TypeFor[orderBox](),
		reflect.TypeFor[unfitLine](), reflect.TypeFor[unfitBox](), reflect.TypeFor[unfitDims](), reflect.TypeFor[unfitGrade](),
		reflect.TypeFor[unfitSigned](), reflect.TypeFor[unfitCorner](), reflect.TypeFor[unfitGrid](),
		reflect.TypeFor[annotated](), reflect.TypeFor[amount](), reflect.TypeFor[letter](), reflect.TypeFor[pairs](), reflect.TypeFor[listing](),

		reflect.TypeFor[map[string]any](), reflect.TypeFor[map[string]string](), reflect.TypeFor[map[string]bool](), reflect.TypeFor[map[string]float64](),
		reflect.TypeFor[map[int]string](), reflect.TypeFor[map[string][]string](), reflect.TypeFor[[]byte](), reflect.TypeFor[[3]byte](),
		reflect.TypeFor[[]int](), reflect.TypeFor[fmt.Stringer](), reflect.TypeFor[map[string]declaredPointerMarshal](),
		reflect.TypeFor[uint8](), reflect.TypeFor[int8](), reflect.TypeFor[float32](), reflect.TypeFor[**int](),
		reflect.TypeFor[uuid.UUID](), reflect.TypeFor[decimal.Decimal](), reflect.TypeFor[time.Time](), reflect.TypeFor[netip.Addr](),
		reflect.TypeFor[rowtype.Date](), reflect.TypeFor[rowtype.Interval](), reflect.TypeFor[sql.NullString](), reflect.TypeFor[sql.Null[int]](),
	}
	return types
}

// writtenScalars are values a document gives a member of any type: those some
// type takes, and those close to them that it refuses.
func writtenScalars() []any {
	scalars := []any{
		nil, true, false, "", "x", "true", "false", "null", "7", "-0", "1.0", "AQID", "a<&>\u2028", "\xff",
		"2026-01-02", "2026-01-02T03:04:05.60Z", "P1D", "192.0.2.1", "1b4e28ba-2fa1-41d2-883f-0016d3cca427",
		json.Number("0"), json.Number("-0"), json.Number("1"), json.Number("-1"), json.Number("1.0"), json.Number("-1.50"), json.Number("1e2"),
		json.Number("300"), json.Number("9007199254740993"), json.Number("18446744073709551615"), json.Number("0.1"), json.Number("1e-7"),
		json.Number("1e21"), json.Number("3.4028236e38"), json.Number("1e400"), json.Number("01"), json.Number(""),
		[]any{}, map[string]any{}, 7, 2.5, []string{"x"}, map[string]string{"a": "x"}, map[string]any(nil), []any(nil),
	}
	return scalars
}

// writtenDocuments are documents for t, depth levels of its members deep:
// every scalar, and for a type of members each value of each alone, a whole
// one, and ones with a member it does not have.
func writtenDocuments(t reflect.Type, depth int) []any {
	documents := writtenScalars()
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if depth == 0 {
		return documents
	}
	kind := t.Kind()
	switch kind {
	case reflect.Map:
		for _, value := range writtenDocuments(t.Elem(), depth-1) {
			documents = append(documents, map[string]any{"a": value}, map[string]any{"1": value, "B": value}, map[string]any{"\xff": value})
		}
	case reflect.Slice, reflect.Array:
		for _, value := range writtenDocuments(t.Elem(), depth-1) {
			documents = append(documents, []any{value}, []any{value, value})
		}
	case reflect.Struct:
		whole := map[string]any{}
		for name, held := range writtenMembers(t) {
			documents = append(documents, map[string]any{name: nil, "absent": nil})
			for _, value := range writtenDocuments(held, depth-1) {
				documents = append(documents, map[string]any{name: value})
				_, err := patch.CodedAs(t, map[string]any{name: value})
				if err == nil {
					whole[name] = value
				}
			}
		}
		documents = append(documents, whole)
	}
	return documents
}

// writtenMembers are the types of struct t's members, promoted ones among
// them, by name.
func writtenMembers(t reflect.Type) map[string]reflect.Type {
	members := map[string]reflect.Type{}
	for _, field := range reflect.VisibleFields(t) {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" || field.Anonymous || !field.IsExported() {
			continue
		}
		if name == "" {
			name = field.Name
		}
		members[name] = field.Type
	}
	return members
}

// leftToTheDecode are the types whose value the rules may leave to the decode
// though their documents take it: those a pointer alone encodes, and those of a
// zero value no document holds, where a document leaves the member out.
func leftToTheDecode(t reflect.Type) bool {
	switch t {
	case reflect.TypeFor[writtenByPointer](), reflect.TypeFor[[]writtenByPointer](), reflect.TypeFor[declaredPointerMarshal](), reflect.TypeFor[map[string]declaredPointerMarshal](), reflect.TypeFor[declaredRejectZero](), reflect.TypeFor[unfitGrade](), reflect.TypeFor[letter]():
		return true
	}
	return false
}

// A document written by its type's rules is the one decoding it into the type
// and encoding that again leaves, and the rules tell of every document the
// type takes, for every type these tests declare: as a member, tagged each
// way encoding/json reads, as an entry, and as an element.
func TestWrittenByRules_IsWhatItsTypeWrites(t *testing.T) {
	text := reflect.TypeFor[string]()
	for _, held := range writtenTypes() {
		t.Run(held.String(), func(t *testing.T) {
			documents := writtenDocuments(held, 1)
			left := leftToTheDecode(held)
			taken := 0
			member := func(v any) any {
				document := map[string]any{"value": v, "after": "x"}
				return document
			}
			absent := func(any) any { return map[string]any{} }
			entry := func(v any) any {
				document := map[string]any{"a": v}
				return document
			}
			element := func(v any) any {
				document := map[string]any{"a": []any{v}}
				return document
			}
			for _, options := range []string{"", ",omitempty", ",omitzero", ",omitempty,omitzero", ",string", ",format:sec"} {
				holder := reflect.StructOf([]reflect.StructField{
					{Name: "Value", Type: held, Tag: reflect.StructTag(fmt.Sprintf(`json:"value%s"`, options))},
					{Name: "After", Type: text, Tag: `json:"after"`},
				})
				taken += compareWritten(t, left, holder, documents, member)
				taken += compareWritten(t, left, holder, []any{nil}, absent)
				compareMember(t, holder, documents)
			}
			holds := held.Kind() == reflect.Struct || held.Kind() == reflect.Map
			if holds {
				// A type that codes itself is the decode's whole.
				compareWritten(t, true, held, documents, func(v any) any { return v })
			}
			taken += compareWritten(t, left, reflect.MapOf(text, held), writtenDocuments(held, 2), entry)
			taken += compareWritten(t, left, reflect.MapOf(text, reflect.SliceOf(held)), documents, element)
			assert.True(t, left || taken > 0)
		})
	}
}

// A member named in another case is one encoding/json reads and a write
// refuses by name, so the rules leave it to the decode.
func TestWrittenByRules_LeavesANameInAnotherCase(t *testing.T) {
	_, ok := patch.WrittenByRules(reflect.TypeFor[composedAddress](), map[string]any{"City": "Oslo"})
	assert.False(t, ok)
}

// compareWritten holds both ways of writing each of documents, held as hold
// holds it, as holder to one answer, and is how many the rules write. left
// reports that they may leave one holder takes to the decode.
func compareWritten(t *testing.T, left bool, holder reflect.Type, documents []any, hold func(any) any) int {
	t.Helper()
	taken := 0
	for _, document := range documents {
		value := hold(document)
		coded, err := patch.CodedAs(holder, value)
		written, ok := patch.WrittenByRules(holder, value)
		if !ok {
			require.True(t, left || err != nil, "the rules of %s do not write %#v, which it takes as %#v", holder, value, coded)
			continue
		}
		require.NoError(t, err, "the rules of %s write %#v as %#v", holder, value, written)
		require.Equal(t, coded, written, "%s: %#v", holder, value)
		taken++
	}
	return taken
}

// compareMember holds both ways of writing holder's member value alone, left
// out and as each of documents, to one answer.
func compareMember(t *testing.T, holder reflect.Type, documents []any) {
	t.Helper()
	compare := func(document any, present bool) {
		written, kept, ok := patch.MemberByRules(holder, "value", document, present)
		if !ok {
			return
		}
		coded, codedKept, err := patch.MemberCodedAs(holder, "value", document, present)
		require.NoError(t, err, "the rules of %s write member %#v, sent: %t", holder, document, present)
		require.Equal(t, codedKept, kept, "%s: member %#v, sent: %t", holder, document, present)
		if kept {
			require.Equal(t, coded, written, "%s: member %#v, sent: %t", holder, document, present)
		}
	}
	compare(nil, false)
	for _, document := range documents {
		compare(document, true)
	}
}

// A document holds its own copy of a zero value its type's rules give it: a
// patch writes to the one it applies.
func TestWrittenByRules_SharesNoZeroValue(t *testing.T) {
	holder := reflect.TypeFor[unfitDims]()
	first, ok := patch.WrittenByRules(holder, map[string]any{})
	require.True(t, ok)
	document, _ := first.(map[string]any)
	box, _ := document["box"].(map[string]any)
	require.Equal(t, map[string]any{"depth": json.Number("0")}, box)
	box["depth"] = json.Number("7")

	second, ok := patch.WrittenByRules(holder, map[string]any{})
	require.True(t, ok)
	coded, err := patch.CodedAs(holder, map[string]any{})
	require.NoError(t, err)
	assert.Equal(t, coded, second)
}

// The rules write a document nested as deep as JSON holds, and leave one past
// it to the decode: one sent that deep, and one its type writes deeper than it
// was sent, by a zero value or by its own encoding.
func TestWrittenByRules_NestsAsDeepAsJSON(t *testing.T) {
	const deepest = 10000
	entry := func(v any) any {
		document := map[string]any{"next": v}
		return document
	}
	element := func(v any) any {
		document := []any{v}
		return document
	}
	tests := []struct {
		name, member string
		innermost    any
		nest         func(any) any
	}{
		{"maps", "any", map[string]any{}, entry},
		{"lists", "any", []any{}, element},
		{"structs", "chain", map[string]any{}, entry},
		{"structs sent every member", "link", map[string]any{"next": nil}, entry},
		{"structs whose zero values nest", "shapes", map[string]any{}, entry},
		{"a type that writes itself deeper", "chain", map[string]any{"held": json.Number("1")}, entry},
		{"a tagged type that writes itself deeper", "chain", map[string]any{"judged": json.Number("1")}, entry},
	}
	holder := reflect.TypeFor[struct {
		Any    any            `json:"any,omitempty"`
		Link   *writtenLink   `json:"link,omitempty"`
		Chain  *writtenChain  `json:"chain,omitempty"`
		Shapes *writtenShapes `json:"shapes,omitempty"`
	}]()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nested := tt.innermost
			for range deepest - 6 {
				nested = tt.nest(nested)
			}
			taken := 0
			const around = 6
			for range around {
				value := map[string]any{tt.member: nested}
				written, ok := patch.WrittenByRules(holder, value)
				coded, err := patch.CodedAs(holder, value)
				require.Equal(t, err == nil, ok)
				if ok {
					same := reflect.DeepEqual(coded, written)
					require.True(t, same)
					taken++
				}
				nested = tt.nest(nested)
			}
			assert.Positive(t, taken)
			assert.Less(t, taken, around)
		})
	}
}
