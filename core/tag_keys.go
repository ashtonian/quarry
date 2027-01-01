package core

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
)

// TagKeys are the struct tag keys quarry reads on a row's field, beside the
// generator's field-name and column tags: the quarry tag, the annotations
// (Tags), the constraints (enum and the bounds) and the rules (default,
// default_on, required). A field declared in code (WithFields) is declared
// by the same keys.
func TagKeys() []string {
	var t Tags
	keys := []string{"quarry"}
	for _, b := range boolTags(&t) {
		keys = append(keys, b.key)
	}
	for _, s := range textTags(&t) {
		keys = append(keys, s.key)
	}
	keys = append(keys, constraintTagKeys()...)
	keys = append(keys, TagDefault, TagDefaultOn, TagRequired)
	return keys
}

// retiredTagKeys are the keys quarry read once and reads no more, each with
// what replaced it. Struct tags change only by adding, so a retired key is
// refused rather than ignored: a field that still carries one would
// otherwise lose its meaning without a word. A retired key is never reused.
func retiredTagKeys() map[string]string {
	const layoutHint = "nothing in quarry reads a layout hint; an application that lays out its fields reads a key of its own"
	retired := map[string]string{
		"immutable": `the schema document's writable lists the verbs that write a field; tag a field only a create sets quarry:"create"`,
		"group":     layoutHint,
		"order":     layoutHint,
	}
	return retired
}

// A tagPlace is what a field carrying a tag is to quarry, which decides the
// keys it reads there.
type tagPlace string

const (
	// rowField is a row's field a request names: one the field-name tag
	// names, or a relation, which names itself where that tag hides it.
	rowField tagPlace = "a row's field"
	// hiddenField is any other field of a row the field-name tag hides.
	hiddenField tagPlace = "a hidden field"
	// documentMember is a member of a stored document.
	documentMember tagPlace = "a document's member"
	// hiddenMember is a field of a document's type its json tag hides, which
	// no document holds.
	hiddenMember tagPlace = "a field its document leaves out"
	// embeddedStruct is an embedded struct whose fields stand in its place.
	embeddedStruct tagPlace = "an embedded struct"
	// unexportedField is a field reflection cannot read.
	unexportedField tagPlace = "an unexported field"
)

// keyPlaces are the places quarry reads key in, one of TagKeys. The
// reference's table of them is docs/reference/struct-tags.md's.
func keyPlaces(key string) (places []tagPlace) {
	switch key {
	case ConstraintEnum, ConstraintMinLen, ConstraintMaxLen, ConstraintMin, ConstraintMax, ConstraintMinItems, ConstraintMaxItems, ConstraintNumeric:
		places = []tagPlace{rowField, hiddenField, documentMember}
	case "patch_ops", "storage", "geo", "geo_srid", "geo_lat", "geo_lon":
		places = []tagPlace{rowField, hiddenField}
	case "filter_ops", "facet", "aggregate", "indexed", "label", TagRequired:
		places = []tagPlace{rowField, documentMember}
	case TagDefault, TagDefaultOn:
		places = []tagPlace{documentMember}
	default:
		places = []tagPlace{rowField}
	}
	return places
}

// capabilityPlaces are the places quarry reads a value of the quarry tag in.
func capabilityPlaces(c Capability) (places []tagPlace) {
	switch c {
	case excludedCapability:
		// What it says is so of each: no request names the field.
		places = []tagPlace{rowField, hiddenField, hiddenMember, unexportedField}
	case CapabilityServer:
		places = []tagPlace{rowField, hiddenField}
	case CapabilityFilter, CapabilitySort, CapabilityFacet, CapabilityGroup, CapabilityAggregate:
		places = []tagPlace{rowField, documentMember}
	default:
		places = []tagPlace{rowField}
	}
	return places
}

// refusedTagKey is a key on a walked field's tag that quarry does not read:
// one so close to a key it does that it most likely means that one, one it
// reads no more, or one it reads elsewhere.
type refusedTagKey struct {
	declaring reflect.Type
	field     string
	written   string
	// meant is the key a misspelt key most likely means.
	meant string
	// replacement is what replaced a retired key.
	replacement string
	// place is where a misplaced key is, readOn where quarry reads it, and
	// capability the value of the quarry tag misplaced, empty for another
	// key.
	place      tagPlace
	readOn     []tagPlace
	capability Capability
}

// foreign reports whether m is one of keys, another library's. The quarry
// tag is no other's.
func (m refusedTagKey) foreign(keys []string) bool {
	foreign := m.capability == "" && slices.Contains(keys, m.written)
	return foreign
}

const foreignKeyHint = "Name a key another library reads with core.WithForeignTagKeys"

func (m refusedTagKey) err() error {
	declaring := gowalker.TypeText(m.declaring)
	if m.place != "" {
		err := m.misplacedErr(declaring)
		return err
	}
	if m.replacement != "" {
		err := fmt.Errorf("field %s of %s has tag key %q, which quarry no longer reads: %s. %s", m.field, declaring, m.written, m.replacement, foreignKeyHint)
		return err
	}
	err := fmt.Errorf("field %s of %s has tag key %q; did you mean %q? %s", m.field, declaring, m.written, m.meant, foreignKeyHint)
	return err
}

// misplacedErr refuses a key quarry does not read where it is, naming where
// it does, and, for one written to keep a client from a document's member,
// what does that.
func (m refusedTagKey) misplacedErr(declaring string) error {
	tag := fmt.Sprintf("tag key %q", m.written)
	hint := ". " + foreignKeyHint
	if m.capability != "" {
		tag = fmt.Sprintf("%s:%q", m.written, string(m.capability))
		hint = ""
	}
	remedy := "it reads it on " + joinPlaces(m.readOn)
	if m.place == embeddedStruct {
		remedy = "tag the fields it promotes"
	}
	narrows := m.written == "patch_ops" || m.capability == CapabilityServer || m.capability == CapabilityCreate || m.capability == excludedCapability
	if m.place == documentMember && narrows {
		hint = ". A client writes a member with its document: keep one from it with patch.ForbidPaths" + hint
	}
	err := fmt.Errorf("field %s of %s has %s, which quarry does not read on %s: %s%s", m.field, declaring, tag, m.place, remedy, hint)
	return err
}

func joinPlaces(places []tagPlace) string {
	names := make([]string, len(places))
	for i, place := range places {
		names[i] = string(place)
	}
	joined := strings.Join(names, " or ")
	return joined
}

// refusedTagKeys lists the misspelt and retired keys of a walked field's
// tag. The field-name and column tags are not compared: other libraries'
// keys sit one character from them, bson beside json.
func refusedTagKeys(d gowalker.Declaration, k fieldsKey) []refusedTagKey {
	var found []refusedTagKey
	known := TagKeys()
	retired := retiredTagKeys()
	for key := range d.TagKeys() {
		if key == k.name || key == k.column {
			continue
		}
		replacement, isRetired := retired[key]
		if isRetired {
			found = append(found, refusedTagKey{declaring: d.DeclaringType, field: d.GoField.Name, written: key, replacement: replacement})
			continue
		}
		meant, ok := gowalker.MisspeltTagKey(key, known)
		if ok {
			found = append(found, refusedTagKey{declaring: d.DeclaringType, field: d.GoField.Name, written: key, meant: meant})
		}
	}
	return found
}

// unreadTagKeys lists the keys on a declaration a row's walk reads no tag
// of. A field another shadows, or ties with, has none: a type that embeds
// another and names one of its fields again means its tags to go unread.
func unreadTagKeys(d gowalker.Declaration, k fieldsKey) []refusedTagKey {
	var place tagPlace
	switch d.State {
	case gowalker.InlineOwner:
		place = embeddedStruct
	case gowalker.Skipped:
		place = unexportedField
	default:
		return nil
	}
	found := refusedTagKeys(d, k)
	found = append(found, misplacedTagKeys(d, d.GoField.Name, d.GoField.Tag, k, place)...)
	return found
}

// misplacedTagKeys lists the keys of set, the settings of the field label
// names at d, that quarry does not read at place, and the values of its
// quarry tag that it does not.
func misplacedTagKeys(d gowalker.Declaration, label string, set settings, k fieldsKey, place tagPlace) []refusedTagKey {
	var found []refusedTagKey
	for _, key := range TagKeys() {
		text, tagged := set.Lookup(key)
		if !tagged || key == k.name || key == k.column {
			continue
		}
		if key != capabilitySetting {
			defaults := key == TagDefault || key == TagDefaultOn
			if defaults && place == rowField {
				// StructFields walks a document's type too, for its paths. A
				// row's own refusal of these names the resource's options
				// (Field.CheckMemberRules).
				continue
			}
			readOn := keyPlaces(key)
			if !slices.Contains(readOn, place) {
				found = append(found, refusedTagKey{declaring: d.DeclaringType, field: label, written: key, place: place, readOn: readOn})
			}
			continue
		}
		for part := range strings.SplitSeq(text, ",") {
			capability := Capability(strings.TrimSpace(part))
			readOn := capabilityPlaces(capability)
			if capability != "" && !slices.Contains(readOn, place) {
				found = append(found, refusedTagKey{declaring: d.DeclaringType, field: label, written: key, place: place, readOn: readOn, capability: capability})
			}
		}
	}
	return found
}
