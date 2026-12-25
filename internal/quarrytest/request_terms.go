//go:build unit || integration

package quarrytest

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// goTypeText matches what only the text of a Go type holds: an interface,
// a map or a slice type, and a type named with its package (time.Time,
// json.Number). A sized number kind (int8) is no match: the schema
// document publishes it as a field's number_kind.
var goTypeText = regexp.MustCompile(`interface \{|\bmap\[|\[\][A-Za-z*]|\b[a-z][a-z0-9_]*\.[A-Z][A-Za-z0-9]*\b`) //nolint:gochecknoglobals // read-only

// structTag matches a struct tag's key and the quote that opens its value
// (json:",string", storage:"text").
var structTag = regexp.MustCompile(`\b[a-z_]+:\\?"`) //nolint:gochecknoglobals // read-only

// sqlColumn matches a column named by its quoted name (column "words").
var sqlColumn = regexp.MustCompile(`\bcolumn \\?"`) //nolint:gochecknoglobals // read-only

// RequestTermFaults is what message, a refusal's that whoever sent the
// request reads, holds that is not in the request's terms: a Go type's
// text, the name of one of packages (those whose types a test declares)
// before a type's, a struct tag, a SQL column's name, or a value its format
// did not take. A type's name, a tag and a column are the server author's:
// a client can act on none of them, and the name of an application's
// package would leave the server in an answer.
func RequestTermFaults(message string, packages ...string) []string {
	var faults []string
	typeText := goTypeText.FindString(message)
	if typeText != "" {
		faults = append(faults, "names the Go type "+typeText)
	}
	tag := structTag.FindString(message)
	if tag != "" {
		faults = append(faults, "holds the struct tag "+tag)
	}
	if sqlColumn.MatchString(message) {
		faults = append(faults, "names a SQL column")
	}
	for _, name := range packages {
		if strings.Contains(message, name+".") {
			faults = append(faults, "names the package "+name)
		}
	}
	if strings.Contains(message, "%!") {
		faults = append(faults, "is not formatted whole")
	}
	return faults
}

// AssertRequestTerms holds message to the request's terms
// (RequestTermFaults).
func AssertRequestTerms(t *testing.T, message string, packages ...string) {
	t.Helper()
	faults := RequestTermFaults(message, packages...)
	assert.Empty(t, faults, "a refusal is in the request's terms: %s", message)
}
