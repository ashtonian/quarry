// Package rowtag holds the taggers quarry/exchange names rows' states
// with: Version, from the column that counts a row's writes, and Digest,
// a hash of everything the row's state holds.
package rowtag

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/engine"
)

// VersionTagger tags a row with its version column's value.
type VersionTagger[T any] struct {
	res    *quarry.Resource[T]
	column string
}

// Version is the tagger naming a row's state by its version column
// (quarry.VersionColumn), a field of any integer type, named or not: its
// value in decimal. Every write that changes
// the row, its memberships of Writable relations included, moves it, so
// it reads nothing beside the row's columns. A key deleted and created
// again starts again at 1, so a tag of the row the key held before matches
// the new row's; where keys are reused, tag with Digest. A resource
// without a version column is refused, and quarry.New refuses one whose
// version field is no integer.
func Version[T any](res *quarry.Resource[T]) (*VersionTagger[T], error) {
	if res == nil {
		err := errors.New("rowtag: Version needs a resource")
		return nil, err
	}
	column := res.Table().VersionColumnName()
	if column == "" {
		err := fmt.Errorf("rowtag: %s keeps no version column (quarry.VersionColumn)", res.Table().Name())
		return nil, err
	}
	tagger := &VersionTagger[T]{res: res, column: column}
	return tagger, nil
}

// Reads reads the row's columns alone.
func (v *VersionTagger[T]) Reads() []quarry.GetOption { return nil }

// Tag is row's version in decimal.
func (v *VersionTagger[T]) Tag(row quarry.Row[T]) (string, error) {
	item := reflect.ValueOf(row.Item)
	value, err := engine.Of(v.res.Table()).Core.ColumnValue(item, v.column)
	if err != nil {
		return "", err
	}
	tag, ok := decimal(reflect.ValueOf(value))
	if !ok {
		err = fmt.Errorf("rowtag: %s.%s holds %s, not an integer", v.res.Table().Name(), v.column, gowalker.TypeText(reflect.TypeOf(value)))
		return "", err
	}
	return tag, nil
}

// Expected is the version tag spells, which a write can be held to by its own
// statement (exchange.Expecter): false for text that is no version of the
// column's type in decimal.
func (v *VersionTagger[T]) Expected(tag string) (quarry.Expectation, bool) {
	rowType := reflect.TypeFor[T]()
	for rowType.Kind() == reflect.Pointer {
		rowType = rowType.Elem()
	}
	zero, err := engine.Of(v.res.Table()).Core.ColumnValue(reflect.New(rowType).Elem(), v.column)
	if err != nil {
		return quarry.Expectation{}, false
	}
	version := reflect.New(reflect.TypeOf(zero)).Elem()
	switch {
	case version.CanInt():
		n, parseErr := strconv.ParseInt(tag, 10, version.Type().Bits())
		if parseErr != nil {
			return quarry.Expectation{}, false
		}
		version.SetInt(n)
	case version.CanUint():
		n, parseErr := strconv.ParseUint(tag, 10, version.Type().Bits())
		if parseErr != nil {
			return quarry.Expectation{}, false
		}
		version.SetUint(n)
	default:
		return quarry.Expectation{}, false
	}
	spelled, _ := decimal(version)
	if spelled != tag {
		return quarry.Expectation{}, false
	}
	expectation := quarry.Expect(v.column, version.Interface())
	return expectation, true
}

// decimal is value, of an integer kind, in decimal.
func decimal(value reflect.Value) (string, bool) {
	switch {
	case value.CanInt():
		text := strconv.FormatInt(value.Int(), 10)
		return text, true
	case value.CanUint():
		text := strconv.FormatUint(value.Uint(), 10)
		return text, true
	}
	return "", false
}

// DefaultMaxKeys is how many related keys of one Writable relation Digest
// reads for one row, unless WithMaxKeys sets another cap.
const DefaultMaxKeys = 10_000

// DigestOption configures Digest.
type DigestOption func(*digestConfig)

type digestConfig struct {
	maxKeys       int
	excludeServer bool
}

// WithMaxKeys caps the related keys of each Writable relation Digest
// reads for one row at n, which bounds what tagging one row costs. A row
// that relates more has no tag (exchange.ErrNoTag). Digest refuses n below
// 1.
func WithMaxKeys(n int) DigestOption {
	withMaxKeys := func(c *digestConfig) { c.maxKeys = n }
	return withMaxKeys
}

// ExcludeServerFields leaves the fields tagged quarry:"server" out of the
// digest, so a change confined to them keeps the row's tag. Use it only
// where the responses the tag names leave those fields out: quarry/exchange
// sends them, so behind its routes a client revalidating after such a
// change gets 304 for a body that changed, and a write under that tag's
// If-Match passes.
func ExcludeServerFields() DigestOption {
	exclude := func(c *digestConfig) { c.excludeServer = true }
	return exclude
}

// DigestTagger tags a row with a digest of its state.
type DigestTagger[T any] struct {
	res       *quarry.Resource[T]
	relations []string
	reads     []quarry.GetOption
	state     engine.StateConfig
}

// Digest is the tagger naming a row's state by a digest of it: SHA-256,
// cut to 128 bits and written in unpadded base64url, of every column a get
// answers, server fields included unless ExcludeServerFields, and of the
// related keys of each Writable many-to-many relation the scope may relate,
// sorted. Each column counts as the column holds it, so values it holds
// equal digest alike: a timestamp's instant, a number's value, a document
// whatever its member order and spacing. It reads the related keys beside
// the row (quarry.IncludeKeys), at most WithMaxKeys a relation; a row
// relating more has no tag (exchange.ErrNoTag). Two reads of one state
// name it alike on every provider. The encoding the digest covers may
// change in any release, which changes every tag once. It reads a Writable
// relation clients may not include as well; one IncludeKeys cannot read,
// which it correlates on another column than the key, is refused.
func Digest[T any](res *quarry.Resource[T], opts ...DigestOption) (*DigestTagger[T], error) {
	if res == nil {
		err := errors.New("rowtag: Digest needs a resource")
		return nil, err
	}
	cfg := digestConfig{maxKeys: DefaultMaxKeys}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.maxKeys < 1 {
		err := fmt.Errorf("rowtag: %s: WithMaxKeys(%d) is below 1", res.Table().Name(), cfg.maxKeys)
		return nil, err
	}
	inner := engine.Of(res.Table())
	relations := inner.WritableRelations()
	err := inner.CheckIncludeKeys(relations...)
	if err != nil {
		err = fmt.Errorf("rowtag: Digest: %w", err)
		return nil, err
	}
	state := engine.StateConfig{OmitServer: cfg.excludeServer}
	tagger := &DigestTagger[T]{res: res, relations: relations, state: state}
	if len(relations) > 0 {
		tagger.reads = []quarry.GetOption{quarry.IncludeKeys(cfg.maxKeys, relations...)}
	}
	return tagger, nil
}

// Reads reads the related keys of each Writable relation.
func (d *DigestTagger[T]) Reads() []quarry.GetOption { return d.reads }

// digestBytes is how much of the SHA-256 sum a tag keeps: 128 bits.
const digestBytes = 16

// Tag is the digest of row's state.
func (d *DigestTagger[T]) Tag(row quarry.Row[T]) (string, error) {
	item := reflect.ValueOf(row.Item)
	state, err := engine.Of(d.res.Table()).Core.AppendState(nil, item, d.state)
	if err != nil {
		return "", err
	}
	for _, name := range d.relations {
		if slices.Contains(row.Truncated, name) {
			err = fmt.Errorf("rowtag: %s relates more %s than one tag reads: %w", d.res.Table().Name(), name, exchange.ErrNoTag)
			return "", err
		}
		state = appendRelation(state, name, row.Relations[name])
	}
	sum := sha256.Sum256(state)
	tag := base64.RawURLEncoding.EncodeToString(sum[:digestBytes])
	return tag, nil
}

// appendRelation appends to dst a relation's name and its related keys,
// sorted bytewise, each length-prefixed so no two sets append alike.
func appendRelation(dst []byte, name string, keys []string) []byte {
	sorted := slices.Clone(keys)
	slices.Sort(sorted)
	dst = appendText(dst, name)
	dst = binary.AppendUvarint(dst, uint64(len(sorted)))
	for _, key := range sorted {
		dst = appendText(dst, key)
	}
	return dst
}

func appendText(dst []byte, text string) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(text)))
	dst = append(dst, text...)
	return dst
}
