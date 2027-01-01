package engine

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/canonical"
	"github.com/ashtonian/quarry/internal/coretext"
)

// Operations are the verbs the resource serves a client.
func (a *Resource) Operations() []Operation {
	r := a.Core
	ops := slices.Clone(r.writes.operations)
	return ops
}

// ListBodyLimit is the most bytes quarry.Table.ParseListBody reads of
// a list body (core.ParserConfig.ListBodyLimit); a longer one is E2136.
func (a *Resource) ListBodyLimit() int {
	r := a.Core
	limit := r.Cfg.ListBodyLimit()
	return limit
}

// WriteBodyLimit is the most bytes a create, replace or patch body is read
// to (core.ParserConfig.PatchBodyLimit); a longer one is E2136. A binding
// that reads a body whole before quarry does, to transcode it from another
// encoding, bounds its read by these.
func (a *Resource) WriteBodyLimit() int {
	r := a.Core
	limit := r.Cfg.PatchBodyLimit()
	return limit
}

// WritableRelations are the names of the many-to-many relations a patch
// changes the memberships of (quarry.Writable), sorted.
func (a *Resource) WritableRelations() []string {
	r := a.Core
	var names []string
	for key, path := range r.PatchSchema.Paths() {
		rel := path.Relation
		if rel == nil || rel.Kind != core.ManyToMany {
			continue
		}
		names = append(names, strings.TrimPrefix(key, "/"))
	}
	slices.Sort(names)
	return names
}

// KeyTexts are key's column texts, one per key column in key order.
func (a *Resource) KeyTexts(key Key) ([]string, error) {
	r := a.Core
	kc := r.keyColumns()
	normalized, err := kc.normalize(key)
	if err != nil {
		err = fmt.Errorf("quarry: %s: key texts: %w", r.Table, err)
		return nil, err
	}
	texts := make([]string, len(normalized))
	for i, v := range normalized {
		texts[i], err = corevalue.CanonicalText(kc.types[i], v)
		if err != nil {
			err = fmt.Errorf("quarry: %s: key column %s: %w: %w", r.Table, kc.names[i], ErrKeyInvalid, err)
			return nil, err
		}
	}
	return texts, nil
}

// StateConfig configures AppendState.
type StateConfig struct {
	// OmitServer leaves the columns of fields tagged quarry:"server" out,
	// for a tag that a change confined to them must not move
	// (rowtag.ExcludeServerFields).
	OmitServer bool
}

// AppendState appends the state of rv, a T, to dst: each column a get
// answers (the columns the resource reads whose field encodes as a JSON
// member), in column order, as its name and its stored text, the text two
// values have in common exactly when the column holds them equal (a
// timestamp's instant, a number's value, a document whatever its member
// order and spacing; Replace compares values so). Two rows a database
// holds alike append the same bytes on every provider, so a digest of them
// names the row's state (rowtag.Digest). Each part is length-prefixed, so
// no two states append the same bytes. The encoding may change in any
// release.
func (r *Core) AppendState(dst []byte, rv reflect.Value, cfg StateConfig) ([]byte, error) {
	for _, column := range r.stateColumns(cfg.OmitServer) {
		v, err := r.ColumnValue(rv, column)
		if err != nil {
			return nil, err
		}
		data, err := coretext.Marshal(v)
		if err != nil {
			err = fmt.Errorf("quarry: %s: column %s: %w", r.Table, column, err)
			return nil, err
		}
		text, err := storedText(r.columnTypeInfo(column), data)
		if err != nil {
			err = fmt.Errorf("quarry: %s: column %s: %w", r.Table, column, err)
			return nil, err
		}
		dst = appendPart(dst, column)
		dst = appendPart(dst, text)
	}
	return dst, nil
}

// stateColumns are the columns AppendState writes: those the resource
// reads whose field encodes as a JSON member, in column order, without the
// columns of quarry:"server" fields when omitServer is set.
func (r *Declared) stateColumns(omitServer bool) []string {
	visible := make(map[string]bool, len(r.maskable))
	for _, f := range r.maskable {
		if f.member != "" && f.column != "" {
			visible[f.column] = true
		}
	}
	columns := make([]string, 0, len(r.read))
	for _, column := range r.read {
		if !visible[column] {
			continue
		}
		tags := r.columnFields[column].Tags()
		if omitServer && tags.Quarry.Server {
			continue
		}
		columns = append(columns, column)
	}
	return columns
}

// appendPart appends s to dst after its length.
func appendPart(dst []byte, s string) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(s)))
	dst = append(dst, s...)
	return dst
}

// storedText is the text data, a value's JSON, has as a column of type t
// holds it: the canonical text of its column's kind (canonical.KindOf), so
// a timestamp at the same instant or a UUID in either case has one text;
// an integer or float column's number by its value, whatever its
// spelling; a byte column's bytes; and otherwise, or for data its kind cannot read, the JSON
// document's canonical text (canonical.Document: whatever the spacing and
// member order, a number by its value). Each form carries its
// own prefix, so no text of one form is another's. Data that is no JSON is
// an error.
func storedText(t core.TypeInfo, data []byte) (string, error) {
	doc, err := canonical.Text(canonical.Document, data)
	if err != nil {
		return "", err
	}
	docText := "d:" + doc
	if t.Type == core.FieldTypeBytes {
		encoded, ok := bytesValueText(data)
		if ok {
			bytesText := "b:" + encoded
			return bytesText, nil
		}
		return docText, nil
	}
	kind, typed := canonical.KindOf(t)
	if !typed {
		number, ok := numberValueText(t.Type, data)
		if ok {
			numberText := "n:" + number
			return numberText, nil
		}
		return docText, nil
	}
	if kind == canonical.Document {
		return docText, nil
	}
	var value any = data
	if !kind.IsArray() {
		scalar, ok := jsonScalar(data)
		if !ok {
			return docText, nil
		}
		value = scalar
	}
	text, err := canonical.Text(kind, value)
	if err != nil {
		return docText, nil
	}
	valueText := "v:" + text
	return valueText, nil
}

// bytesValueText is the bytes data, a JSON string of a byte column's base64
// text, encodes, in one spelling of that text; false for any other data, a
// null among them.
func bytesValueText(data []byte) (string, bool) {
	var sent *string
	err := json.Unmarshal(data, &sent)
	if err != nil || sent == nil {
		return "", false
	}
	raw, err := base64.StdEncoding.DecodeString(*sent)
	if err != nil {
		return "", false
	}
	text := base64.StdEncoding.EncodeToString(raw)
	return text, true
}

// numberValueText is the value of data, a JSON number or a string that
// spells one (`json:",string"`), of an integer or float column of type t:
// an integer's exact value (5, 5.0 and 50e-1 alike), a float's as a
// float64 holds it, -0 as 0. False for any other type or data.
func numberValueText(t core.FieldType, data []byte) (string, bool) {
	if t != core.FieldTypeInt && t != core.FieldTypeFloat {
		return "", false
	}
	text, ok := numberText(data)
	if !ok {
		return "", false
	}
	if t == core.FieldTypeFloat {
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return "", false
		}
		if f == 0 {
			f = 0
		}
		floatText := strconv.FormatFloat(f, 'g', -1, 64)
		return floatText, true
	}
	// The document form spells a number by its value at a cost its literal's
	// length bounds, so 1e999999 is compared without its million digits.
	integer, err := canonical.Text(canonical.Document, []byte(text))
	if err != nil {
		return "", false
	}
	return integer, true
}
