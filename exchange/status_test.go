//go:build unit

package exchange

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/quarryerr"
)

// Every code the catalog defines has a status, and the table holds no
// other: a code added to core without one would answer 422 unnoticed.
func TestStatus_CoversTheCatalog(t *testing.T) {
	codes := quarryerr.Codes()
	for _, code := range codes {
		_, ok := statuses[code.String()]
		assert.True(t, ok, "%s has no status", code)
	}
	assert.Len(t, statuses, len(codes), "the status table holds a code the catalog does not define")
}

// A code's class and its status say the same of who is at fault: a request's
// refusal is never a 5xx, and any other failure always is.
func TestStatus_AgreesWithTheClass(t *testing.T) {
	for _, code := range quarryerr.Codes() {
		status := Status(code)
		serverError := status >= 500 && status < 600
		class := code.Class()
		switch class {
		case quarryerr.ClassRequest:
			assert.True(t, status >= 400 && status < 500, "%s is the request's and answers %d", code, status)
		case quarryerr.ClassServer, quarryerr.ClassRetry, quarryerr.ClassUnknownOutcome:
			assert.True(t, serverError, "%s is not the request's and answers %d", code, status)
		default:
			assert.Fail(t, "a code has no class", "%s: %q", code, class)
		}
	}
	assert.Equal(t, quarryerr.ClassRetry, quarryerr.CodeTransactionAborted.Class())
	assert.Equal(t, quarryerr.ClassUnknownOutcome, quarryerr.CodeCommitUnknown.Class())
	assert.Empty(t, quarryerr.Code("E9999").Class())
}
