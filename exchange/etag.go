package exchange

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarryerr"
)

// The tag of a get whose body carries related rows is the row's tag,
// relatedMark, and a digest of the related part of the body: SHA-256 cut to
// relatedDigestBytes, in unpadded base64url. entityTag refuses a tagger's
// own tag that ends so, which leaves one reading of every tag a get sends
// (rowTag).
const (
	relatedMark        = ";related="
	relatedDigestBytes = 16
)

// relatedEncoding writes and reads the digest a related tag ends with.
var relatedEncoding = base64.RawURLEncoding.Strict() //nolint:gochecknoglobals // read-only

// entityTag is tag, a tagger's name of a row's state, as the strong
// entity-tag an ETag field sends: in double quotes. A tag an entity-tag
// cannot hold (empty, or holding a quote, a space, a control character or
// DEL; RFC 9110 §8.8.3's etagc) is the tagger's error, as is one that ends
// as a related tag does.
func entityTag(tag string) (string, error) {
	if tag == "" {
		err := errors.New("the tagger named the row's state with no text")
		return "", err
	}
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if c <= ' ' || c == '"' || c == 0x7f {
			err := fmt.Errorf("the tagger's tag %q holds %q, which an entity-tag cannot", tag, c)
			return "", err
		}
	}
	at := relatedAt(tag)
	if at >= 0 {
		err := fmt.Errorf("the tagger's tag %q ends in %q, the form a get adds to the tag of a row it answers with related rows", tag, tag[at:])
		return "", err
	}
	quoted := `"` + tag + `"`
	return quoted, nil
}

// relatedAt is where the related part of tag, an entity-tag without its
// quotes, starts, or -1 for a tag of the row alone.
func relatedAt(tag string) int {
	digest := relatedEncoding.EncodedLen(relatedDigestBytes)
	at := len(tag) - digest - len(relatedMark)
	if at < 0 || !strings.HasPrefix(tag[at:], relatedMark) {
		return -1
	}
	_, err := relatedEncoding.DecodeString(tag[at+len(relatedMark):])
	if err != nil {
		return -1
	}
	return at
}

// relatedPart is what a row's JSON carries beside its item's members.
type relatedPart struct {
	Relations     map[string][]string            `json:"_relations"`
	Truncated     []string                       `json:"_truncated"`
	PathRelations map[string]map[string][]string `json:"_path_relations"`
	PathTruncated map[string][]string            `json:"_path_truncated"`
	Expanded      map[string]map[string]any      `json:"_expanded"`
}

// relatedTag is the entity-tag of a get that answers shown, whose own
// entity-tag is etag: etag itself when shown carries nothing of its
// relations, and otherwise etag with a digest of what it carries, since a
// tagger need not name related rows and a strong validator changes with the
// body (RFC 9110 §8.8.1). "" stays "": a row without a tag has none here.
func relatedTag(etag string, shown quarry.Row[any]) (string, error) {
	carried := len(shown.Relations) + len(shown.Truncated) + len(shown.PathRelations) + len(shown.PathTruncated) + len(shown.Expanded)
	if etag == "" || carried == 0 {
		return etag, nil
	}
	part := relatedPart{
		Relations: shown.Relations, Truncated: shown.Truncated,
		PathRelations: shown.PathRelations, PathTruncated: shown.PathTruncated, Expanded: shown.Expanded,
	}
	data, err := json.Marshal(part)
	if err != nil {
		err = fmt.Errorf("exchange: tagging a row's related rows: %w", err)
		return "", err
	}
	sum := sha256.Sum256(data)
	digest := relatedEncoding.EncodeToString(sum[:relatedDigestBytes])
	tag := strings.TrimSuffix(etag, `"`) + relatedMark + digest + `"`
	return tag, nil
}

// rowTag is the row's own part of etag, an entity-tag with its quotes that
// a get may have sent with related rows (relatedTag).
func rowTag(etag string) string {
	tag := strings.Trim(etag, `"`)
	at := relatedAt(tag)
	if at < 0 {
		return etag
	}
	own := `"` + tag[:at] + `"`
	return own
}

// condition is what an If-Match or If-None-Match field list names: any
// current state ("*"), or entity-tags, each with its quotes, weak ones
// marked.
type condition struct {
	any  bool
	tags []conditionTag
}

type conditionTag struct {
	tag  string
	weak bool
}

// matchesStrong reports whether the condition names etag by the strong
// comparison If-Match uses (RFC 9110 §13.1.1): a weak tag matches nothing.
func (c condition) matchesStrong(etag string) bool {
	if c.any {
		return true
	}
	for _, t := range c.tags {
		if !t.weak && t.tag == etag {
			return true
		}
	}
	return false
}

// matchesWeak reports whether the condition names etag by the weak
// comparison If-None-Match uses (RFC 9110 §13.1.2).
func (c condition) matchesWeak(etag string) bool {
	if c.any {
		return true
	}
	for _, t := range c.tags {
		if t.tag == etag {
			return true
		}
	}
	return false
}

// preconditions are a request's If-Match and If-None-Match fields.
type preconditions struct {
	match, noneMatch       condition
	hasMatch, hasNoneMatch bool
}

// ofRow is p with each tag it names cut to the row's own part, for a write:
// it is held to the row's state, which a client may have read with related
// rows, and those are not what it writes.
func (p preconditions) ofRow() preconditions {
	p.match = p.match.ofRow()
	p.noneMatch = p.noneMatch.ofRow()
	return p
}

func (c condition) ofRow() condition {
	own := condition{any: c.any, tags: make([]conditionTag, len(c.tags))}
	for i, t := range c.tags {
		own.tags[i] = conditionTag{tag: rowTag(t.tag), weak: t.weak}
	}
	return own
}

// conditional reports whether the request sent either field.
func (p preconditions) conditional() bool {
	sent := p.hasMatch || p.hasNoneMatch
	return sent
}

// readPreconditions reads req's If-Match and If-None-Match fields: each
// "*" or a list of entity-tags (RFC 9110 §13.1.1, §13.1.2). A field the
// grammar does not read is E2067, never read as no condition, so a write is
// never made without the precondition its client sent. A read's
// If-None-Match is the exception: it is read tag by tag up to text that is
// no tag, since one that fails only withholds a body the client holds.
func readPreconditions(req Request) (preconditions, error) {
	var p preconditions
	for _, value := range req.header("If-Match") {
		p.hasMatch = true
		trimmed := strings.TrimSpace(value)
		if trimmed == "*" {
			p.match.any = true
			continue
		}
		tags, ok := readEntityTags(value)
		if !ok {
			err := malformedCondition("If-Match", value)
			return preconditions{}, err
		}
		p.match.tags = append(p.match.tags, tags...)
	}
	for _, value := range req.header("If-None-Match") {
		p.hasNoneMatch = true
		trimmed := strings.TrimSpace(value)
		if trimmed == "*" {
			p.noneMatch.any = true
			continue
		}
		tags, ok := readEntityTags(value)
		if !ok && !safe(req.Method) {
			err := malformedCondition("If-None-Match", value)
			return preconditions{}, err
		}
		p.noneMatch.tags = append(p.noneMatch.tags, tags...)
	}
	return p, nil
}

// malformedCondition refuses the precondition field, sent as value, that
// the grammar does not read.
func malformedCondition(field, value string) error {
	err := quarryerr.NewError(quarryerr.CodeInvalidListParam, fmt.Sprintf("%s %q is not * or a list of entity-tags", field, value),
		quarryerr.WithDetail("header", field))
	return err
}

// safe reports whether a request of method reads: an If-None-Match that
// names the target's state answers it 304, and fails any other (RFC 9110
// §13.1.2).
func safe(method string) bool {
	reads := method == "GET" || method == "HEAD" || method == "QUERY"
	return reads
}

// The outcomes of evaluating a request's preconditions.
type outcome int

const (
	// proceed is preconditions that hold, or none.
	proceed outcome = iota
	// notModified is a GET or a HEAD whose If-None-Match names the
	// target's tag: 304.
	notModified
	// failed is a precondition that does not hold: 412, nothing done.
	failed
)

// evaluate holds a target that exists, whose current state is tagged
// etag ("" for a state with no tag), to p, as RFC 9110 §13.2.2 orders
// them: If-Match first, by the strong comparison, "*" holding for any
// state; then If-None-Match, by the weak comparison, "*" naming any state,
// which fails GET, HEAD or QUERY as not modified and any other method as
// failed. A
// target that does not exist is answered without its preconditions
// (§13.2.1): 404, as the request without them would be.
func (p preconditions) evaluate(method, etag string) outcome {
	if p.hasMatch {
		held := p.match.any || (etag != "" && p.match.matchesStrong(etag))
		if !held {
			return failed
		}
	}
	if p.hasNoneMatch {
		named := p.noneMatch.any || (etag != "" && p.noneMatch.matchesWeak(etag))
		if named && safe(method) {
			return notModified
		}
		if named {
			return failed
		}
	}
	return proceed
}

// readEntityTags reads a comma list of entity-tags, each `[W/] DQUOTE
// *etagc DQUOTE`, and reports whether all of list is tags; the tags read
// before text that is no tag come back either way. Empty elements are
// skipped (RFC 9110 §5.6.1).
func readEntityTags(list string) ([]conditionTag, bool) {
	var tags []conditionTag
	rest := list
	for {
		rest = strings.TrimLeft(rest, " \t,")
		if rest == "" {
			return tags, true
		}
		weak := strings.HasPrefix(rest, "W/")
		if weak {
			rest = rest[2:]
		}
		if !strings.HasPrefix(rest, `"`) {
			return tags, false
		}
		end := strings.IndexByte(rest[1:], '"')
		if end < 0 {
			return tags, false
		}
		tag := rest[:end+2]
		for i := 1; i < len(tag)-1; i++ {
			c := tag[i]
			if c <= ' ' || c == 0x7f {
				return tags, false
			}
		}
		tags = append(tags, conditionTag{tag: tag, weak: weak})
		rest = strings.TrimLeft(rest[end+2:], " \t")
		if rest != "" && rest[0] != ',' {
			return tags, false
		}
	}
}
