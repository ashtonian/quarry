//go:build unit

package exchange

import (
	"errors"
	"net/textproto"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarryerr"
)

// A tagger's tag is sent as a strong entity-tag, and a tag no entity-tag
// holds is the tagger's error.
func TestEntityTag(t *testing.T) {
	etag, err := entityTag("AbC-_09")
	require.NoError(t, err)
	assert.Equal(t, `"AbC-_09"`, etag)
	for _, tag := range []string{"", `a"b`, "a b", "a\tb", "a\x7fb"} {
		_, err = entityTag(tag)
		assert.Error(t, err, "%q", tag)
	}
}

// The tag of a get that answers related rows is the row's own with a
// digest of them, which rowTag takes off again; text that only looks like
// one is the row's own tag.
func TestRelatedTag(t *testing.T) {
	const own = `"v7"`
	plain, err := relatedTag(own, quarry.Row[any]{})
	require.NoError(t, err)
	assert.Equal(t, own, plain, "a body with no related rows is the row's")
	red := quarry.Row[any]{Relations: map[string][]string{"tags": {"red"}}}
	untagged, err := relatedTag("", red)
	require.NoError(t, err)
	assert.Empty(t, untagged, "a row without a tag has none with its related rows")

	seen := map[string]string{own: "no related rows"}
	for name, shown := range map[string]quarry.Row[any]{
		"keys":           red,
		"none":           {Relations: map[string][]string{"tags": {}}},
		"keys cut":       {Relations: map[string][]string{"tags": {"red"}}, Truncated: []string{"tags"}},
		"path keys":      {PathRelations: map[string]map[string][]string{"tags.owners": {"red": {"o1"}}}},
		"path keys cut":  {PathRelations: map[string]map[string][]string{"tags.owners": {"red": {"o1"}}}, PathTruncated: map[string][]string{"tags.owners": {"red"}}},
		"a row":          {Relations: map[string][]string{"tags": {"red"}}, Expanded: map[string]map[string]any{"tags": {"red": map[string]string{"label": "red"}}}},
		"a row's change": {Relations: map[string][]string{"tags": {"red"}}, Expanded: map[string]map[string]any{"tags": {"red": map[string]string{"label": "crimson"}}}},
	} {
		tag, err := relatedTag(own, shown)
		require.NoError(t, err)
		again, err := relatedTag(own, shown)
		require.NoError(t, err)
		assert.Equal(t, tag, again, name)
		assert.Equal(t, own, rowTag(tag), name)
		assert.NotContains(t, seen, tag, "%s and %s share a tag", name, seen[tag])
		seen[tag] = name
	}

	const digest = "AAAAAAAAAAAAAAAAAAAAAA"
	for _, tag := range []string{
		`""`, `"v7;related="`, `"v7;related=` + digest[1:] + `"`, `"v7;related=A` + digest + `"`, `"v7;related=` + digest[1:] + `!"`,
		`"v7;related=` + digest + `-gzip"`, `"v7;Related=` + digest + `"`,
	} {
		assert.Equal(t, tag, rowTag(tag))
	}
	assert.Equal(t, `"v;related=`+digest+`"`, rowTag(`"v;related=`+digest+`;related=`+digest+`"`), "one get adds one digest")
	_, err = entityTag("v7;related=" + digest)
	require.ErrorContains(t, err, ";related="+digest)
}

// Preconditions are evaluated in RFC 9110 §13.2.2's order: If-Match by the
// strong comparison, then If-None-Match by the weak one, which a GET or a
// HEAD fails as not modified and any other method as failed. A state with
// no tag matches only "*".
func TestPreconditions_Evaluate(t *testing.T) {
	const current = `"v2"`
	for _, tt := range []struct {
		name      string
		match     []string
		noneMatch []string
		method    string
		etag      string
		want      outcome
	}{
		{"none", nil, nil, "PATCH", current, proceed},
		{"If-Match names the state", []string{current}, nil, "PATCH", current, proceed},
		{"If-Match in a list", []string{`"v1", "v2"`}, nil, "PATCH", current, proceed},
		{"If-Match across fields", []string{`"v1"`, current}, nil, "PATCH", current, proceed},
		{"If-Match names another", []string{`"v1"`}, nil, "PATCH", current, failed},
		{"If-Match weak never matches", []string{`W/"v2"`}, nil, "PATCH", current, failed},
		{"If-Match *", []string{"*"}, nil, "PATCH", current, proceed},
		{"If-Match * with no tag", []string{"*"}, nil, "PATCH", "", proceed},
		{"If-Match a tag, no tag", []string{current}, nil, "PATCH", "", failed},
		{"If-None-Match names it on a GET", nil, []string{current}, "GET", current, notModified},
		{"If-None-Match weakly on a HEAD", nil, []string{`W/"v2"`}, "HEAD", current, notModified},
		{"If-None-Match names it on a write", nil, []string{current}, "PUT", current, failed},
		{"If-None-Match another", nil, []string{`"v1"`}, "GET", current, proceed},
		{"If-None-Match * on a GET", nil, []string{"*"}, "GET", "", notModified},
		{"If-None-Match * on a write", nil, []string{"*"}, "POST", "", failed},
		{"If-None-Match a tag, no tag", nil, []string{current}, "GET", "", proceed},
		{"If-Match fails before If-None-Match", []string{`"v1"`}, []string{current}, "GET", current, failed},
		{"If-Match holds, If-None-Match decides", []string{current}, []string{current}, "GET", current, notModified},
		{"If-None-Match past text that is no tag", nil, []string{`"v1", junk, "v2"`}, "GET", current, proceed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			header := textproto.MIMEHeader{}
			if tt.match != nil {
				header["If-Match"] = tt.match
			}
			if tt.noneMatch != nil {
				header["If-None-Match"] = tt.noneMatch
			}
			p, err := readPreconditions(Request{Method: tt.method, Header: header})
			require.NoError(t, err)
			got := p.evaluate(tt.method, tt.etag)
			assert.Equal(t, tt.want, got)
		})
	}
}

// A precondition the grammar does not read is refused, never read as no
// precondition, but for a read's If-None-Match, whose tags count up to the
// text that is none.
func TestPreconditions_RefuseWhatDoesNotRead(t *testing.T) {
	for _, value := range []string{"v1", `"v1`, `"v1" "v2"`, `W/v1`, "\"a\x01b\""} {
		for _, tt := range []struct{ method, field string }{
			{"GET", "If-Match"}, {"QUERY", "If-Match"}, {"PATCH", "If-Match"},
			{"PATCH", "If-None-Match"}, {"PUT", "If-None-Match"}, {"DELETE", "If-None-Match"}, {"POST", "If-None-Match"},
		} {
			_, err := readPreconditions(Request{Method: tt.method, Header: textproto.MIMEHeader{tt.field: {value}}})
			pe, ok := errors.AsType[*quarryerr.Error](err)
			require.True(t, ok, "%s %s: %q: %v", tt.method, tt.field, value, err)
			assert.Equal(t, string(quarryerr.CodeInvalidListParam), pe.Code, value)
			assert.Equal(t, tt.field, pe.Details["header"], value)
		}
		for _, method := range []string{"GET", "HEAD", "QUERY"} {
			p, err := readPreconditions(Request{Method: method, Header: textproto.MIMEHeader{"If-None-Match": {`"v0", ` + value}}})
			require.NoError(t, err, "%s: %q", method, value)
			assert.Equal(t, notModified, p.evaluate(method, `"v0"`), value)
		}
	}
}
