package filter

import "github.com/ashtonian/quarry/internal/filterbase"

// EscapeLike returns s as a `$like` pattern matching s literally; append `%`
// for a prefix match.
func EscapeLike(s string) string {
	pattern := filterbase.EscapeLike(s)
	return pattern
}
