package client

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// numberText is the JSON number grammar (RFC 8259 §6): its integer part,
// fraction and exponent.
var numberText = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(?:\.([0-9]+))?(?:[eE]([+-]?[0-9]+))?$`)

// The wildcard tokens of a patch path pattern.
const (
	anyToken  = "*"  // exactly one token
	anyTokens = "**" // zero or more
)

// pathPattern is a key of PatchSchema.Paths that holds a wildcard, its
// tokens escaped as a request path's are compared.
type pathPattern struct {
	key    string
	tokens []string
}

// patternsOf are the patterns of paths, the most specific first, as the
// server resolves them: more leading literals, then fewer "**", fewer "*",
// more tokens, then by key.
func patternsOf(paths map[string]PatchPathSchema) []pathPattern {
	var patterns []pathPattern
	for key := range paths {
		pattern := pathPattern{key: key, tokens: escapedTokens(key)}
		literals := pattern.literals()
		if literals < len(pattern.tokens) {
			patterns = append(patterns, pattern)
		}
	}
	slices.SortFunc(patterns, func(a, b pathPattern) int {
		order := cmp.Or(
			cmp.Compare(b.literals(), a.literals()),
			cmp.Compare(a.count(anyTokens), b.count(anyTokens)),
			cmp.Compare(a.count(anyToken), b.count(anyToken)),
			cmp.Compare(len(b.tokens), len(a.tokens)),
			cmp.Compare(a.key, b.key),
		)
		return order
	})
	return patterns
}

func escapedTokens(pointer string) []string {
	if pointer == "" {
		return nil
	}
	tokens := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	return tokens
}

// literals is how many tokens come before p's first wildcard.
func (p pathPattern) literals() int {
	first := slices.IndexFunc(p.tokens, func(token string) bool {
		wildcard := token == anyToken || token == anyTokens
		return wildcard
	})
	if first < 0 {
		first = len(p.tokens)
	}
	return first
}

func (p pathPattern) count(wildcard string) int {
	n := 0
	for _, token := range p.tokens {
		if token == wildcard {
			n++
		}
	}
	return n
}

// matches reports whether p matches path. reached[i] is whether p's first i
// tokens match the path read so far.
func (p pathPattern) matches(path []string) bool {
	reached := make([]bool, len(p.tokens)+1)
	reached[0] = true
	p.skipAnyTokens(reached)
	for _, token := range path {
		next := make([]bool, len(reached))
		for i, want := range p.tokens {
			switch {
			case !reached[i]:
			case want == anyTokens:
				next[i] = true
			case want == anyToken || want == token:
				next[i+1] = true
			}
		}
		p.skipAnyTokens(next)
		reached = next
	}
	matched := reached[len(p.tokens)]
	return matched
}

// skipAnyTokens marks what a "**" of no token reaches.
func (p pathPattern) skipAnyTokens(reached []bool) {
	for i, token := range p.tokens {
		if reached[i] && token == anyTokens {
			reached[i+1] = true
		}
	}
}

// resolve is the schema of the request path at: its own, else that of the
// most specific pattern that matches it.
func (c *patchCheck) resolve(at string) (*PatchPathSchema, bool) {
	path, ok := c.paths[at]
	if ok {
		own := &path
		return own, true
	}
	tokens := escapedTokens(at)
	for _, pattern := range c.patterns {
		if pattern.matches(tokens) {
			path = c.paths[pattern.key]
			matched := &path
			return matched, true
		}
	}
	return nil, false
}
