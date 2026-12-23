package core

import "github.com/ashtonian/quarry/internal/coretext"

// ParsePointer splits an RFC 6901 JSON Pointer into its reference tokens,
// unescaping "~1" to "/" and "~0" to "~". The empty pointer (the whole
// document) yields no tokens. A non-empty pointer must start with "/"; a "~"
// not followed by "0" or "1" is malformed.
func ParsePointer(p string) ([]string, error) {
	tokens, err := coretext.ParsePointer(p)
	return tokens, err
}

// FormatPointer joins reference tokens into an RFC 6901 JSON Pointer,
// escaping "~" and "/" inside each token.
func FormatPointer(tokens ...string) string {
	pointer := coretext.FormatPointer(tokens...)
	return pointer
}

// EscapePointerToken escapes one reference token for inclusion in a JSON
// Pointer ("~" → "~0", then "/" → "~1").
func EscapePointerToken(tok string) string {
	escaped := coretext.EscapePointerToken(tok)
	return escaped
}
