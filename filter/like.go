package filter

import "github.com/ashtonian/quarry/internal/filterbase"

// EscapeLike returns s as a `$like` pattern matching s literally; append `%`
// for a prefix match.
func EscapeLike(s string) string {
	pattern := filterbase.EscapeLike(s)
	return pattern
}

// MatchLike reports whether s matches the LIKE pattern, comparing each
// character lower-cased when fold is set: PostgreSQL's ILIKE under
// pg_c_utf8, not Unicode case folding. It is the reference semantics of
// `$like` / `$ilike`; a malformed pattern matches nothing (the parser
// rejects it first). It reads the pattern in place, since an evaluator
// matches one pattern against every row it reads.
func MatchLike(s, pattern string, fold bool) bool {
	matched := filterbase.MatchLike(s, pattern, fold)
	return matched
}
