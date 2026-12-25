//go:build unit

package exchange

import (
	"errors"
	"net/http"
	"net/textproto"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/quarryerr"
)

// Prefer reads as RFC 7240 §2 writes it: several fields and comma lists,
// a name compared without case, a value and parameters, quoted strings
// whose commas and semicolons are text; what the grammar does not read is
// malformed, never dropped.
func TestPreferences_ReadsTheGrammar(t *testing.T) {
	for _, tt := range []struct {
		name   string
		values []string
		want   []preference
	}{
		{"none", nil, nil},
		{"a token", []string{"respond-async"}, []preference{{Name: "respond-async", Raw: "respond-async"}}},
		{"a value, its name lower-cased", []string{"Return=minimal"}, []preference{{Name: "return", Value: "minimal", Raw: "Return=minimal"}}},
		{"spaces around the value", []string{"wait = 10"}, []preference{{Name: "wait", Value: "10", Raw: "wait = 10"}}},
		{"a list and fields", []string{"return=minimal, handling=strict", " ,respond-async"}, []preference{
			{Name: "return", Value: "minimal", Raw: "return=minimal"},
			{Name: "handling", Value: "strict", Raw: "handling=strict"},
			{Name: "respond-async", Raw: "respond-async"},
		}},
		{"a quoted value holding a comma and a semicolon", []string{`foo="a,b;c", bar`}, []preference{
			{Name: "foo", Value: "a,b;c", Raw: `foo="a,b;c"`},
			{Name: "bar", Raw: "bar"},
		}},
		{"an escaped quote", []string{`foo="a\"b"`}, []preference{{Name: "foo", Value: `a"b`, Raw: `foo="a\"b"`}}},
		{"parameters", []string{`foo; a=1; B="x y"`}, []preference{
			{Name: "foo", Params: []preferenceParam{{Name: "a", Value: "1"}, {Name: "b", Value: "x y"}}, Raw: `foo; a=1; B="x y"`},
		}},
		{"an unterminated quote", []string{`foo="a`}, []preference{{Raw: `foo="a`, Malformed: true}}},
		{"a name that is no token", []string{`fo o=1`}, []preference{{Raw: `fo o=1`, Malformed: true}}},
		{"a value that is no token", []string{`foo=a b`}, []preference{{Raw: `foo=a b`, Malformed: true}}},
		{"text after a quoted value", []string{`foo="a"b`}, []preference{{Raw: `foo="a"b`, Malformed: true}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := parsePreferences(tt.values)
			assert.Equal(t, tt.want, got)
		})
	}
}

// A route reads return= only where it writes, honours handling=strict by
// refusing what it does not apply, and reports on every answer that a
// preference may change it, naming what it applied.
func TestPreferences_OfARoute(t *testing.T) {
	for _, tt := range []struct {
		name    string
		prefer  []string
		write   bool
		refused []string
		applied string
	}{
		{"none", nil, true, nil, ""},
		{"minimal on a write", []string{"return=minimal"}, true, nil, "return=minimal"},
		{"representation on a write", []string{"return=representation"}, true, nil, "return=representation"},
		{"return on a read", []string{"handling=strict, return=minimal"}, false, []string{"return=minimal"}, "handling=strict"},
		{"both returns", []string{"return=minimal, return=representation, handling=strict"}, true,
			[]string{"return=minimal", "return=representation"}, "handling=strict"},
		{"an unknown preference, lenient", []string{"respond-async"}, true, nil, ""},
		{"an unknown preference, strict", []string{"handling=strict, respond-async, wait=5"}, true, []string{"respond-async", "wait=5"}, "handling=strict"},
		{"a malformed one, strict", []string{`handling=strict, x="`}, true, []string{`x="`}, "handling=strict"},
		{"strict and lenient, neither", []string{"handling=strict, handling=lenient, respond-async"}, true, nil, ""},
		{"lenient", []string{"handling=lenient, return=minimal"}, true, nil, "return=minimal, handling=lenient"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := Request{Header: textproto.MIMEHeader{"Prefer": tt.prefer}}
			p := readPreferences(req, tt.write)
			err := p.check()
			if tt.refused == nil {
				require.NoError(t, err)
			} else {
				pe, ok := errors.AsType[*quarryerr.Error](err)
				require.True(t, ok, "%v", err)
				assert.Equal(t, string(quarryerr.CodePreferenceRefused), pe.Code)
				assert.Equal(t, tt.refused, pe.Details["tokens"])
			}
			var h ResponseHeader
			p.apply(&h)
			assert.Equal(t, []string{"Prefer"}, h.Vary)
			assert.Equal(t, tt.applied, h.PreferenceApplied)
		})
	}
}

// Found holds a request's preferences as a get does: it names what it
// applied on every answer, ignores a preference a read does not apply, and
// under handling=strict refuses it before the preconditions are read.
func TestFound_HoldsTheRequestsPreferences(t *testing.T) {
	const etag = `"v1"`
	row := map[string]any{"id": 1}
	for _, tt := range []struct {
		name    string
		header  textproto.MIMEHeader
		status  int
		refused []string
		applied string
	}{
		{"no preference", nil, statusOK, nil, ""},
		{"strict alone", textproto.MIMEHeader{"Prefer": {"handling=strict"}}, statusOK, nil, "handling=strict"},
		{"an unknown preference", textproto.MIMEHeader{"Prefer": {"respond-async"}}, statusOK, nil, ""},
		{"an unknown preference, lenient", textproto.MIMEHeader{"Prefer": {"handling=lenient, respond-async"}}, statusOK, nil, "handling=lenient"},
		{"an unknown preference, strict", textproto.MIMEHeader{"Prefer": {"handling=strict, respond-async"}}, http.StatusBadRequest,
			[]string{"respond-async"}, "handling=strict"},
		{"return on a read, strict", textproto.MIMEHeader{"Prefer": {"handling=strict, return=minimal"}}, http.StatusBadRequest,
			[]string{"return=minimal"}, "handling=strict"},
		{"refused before a precondition that holds", textproto.MIMEHeader{"Prefer": {"handling=strict, wait=5"}, "If-None-Match": {etag}},
			http.StatusBadRequest, []string{"wait=5"}, "handling=strict"},
		{"refused before a precondition that fails", textproto.MIMEHeader{"Prefer": {"handling=strict, wait=5"}, "If-Match": {`"v0"`}},
			http.StatusBadRequest, []string{"wait=5"}, "handling=strict"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := Found(Request{Method: "GET", Header: tt.header}, row, etag)
			assert.Equal(t, tt.status, res.Status)
			assert.Equal(t, []string{"Prefer"}, res.Header.Vary)
			assert.Equal(t, tt.applied, res.Header.PreferenceApplied)
			if tt.refused == nil {
				assert.Equal(t, etag, res.Header.ETag)
				assert.Equal(t, row, res.Body)
				return
			}
			problem, ok := res.Body.(client.Error)
			require.True(t, ok, "%T", res.Body)
			assert.Equal(t, client.Code(quarryerr.CodePreferenceRefused), problem.Code)
			assert.Equal(t, tt.refused, problem.Details["tokens"])
			assert.Empty(t, res.Header.ETag, "a refused request reads no row to tag")
		})
	}
}
