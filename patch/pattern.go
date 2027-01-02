package patch

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
)

// Wildcard tokens of a path pattern.
const (
	wildcardOne = "*"  // exactly one token
	wildcardAny = "**" // zero or more tokens
)

// pathPattern is a checked path pattern: a JSON Pointer whose reference
// tokens are each a literal, `*` (exactly one token) or `**` (zero or more
// tokens, wherever it stands). Tokens stay escaped, as paths compare them, so
// an empty key is a token like any other.
type pathPattern struct {
	text   string
	tokens []string
}

// parsePattern checks a path pattern: a JSON Pointer, its leading slash
// included, whose tokens are each a literal, `*` or `**`. A token that only
// contains `*` would be compared literally and match nothing a glob would,
// so it is refused rather than left to match silently.
func parsePattern(text string) (pathPattern, error) {
	if text == "" {
		err := fmt.Errorf("pattern %q names no path", text)
		return pathPattern{}, err
	}
	// Request paths are pointers, looked up by their text: a key without
	// the slash would never match, and a policy would hold two keys for one
	// path.
	if !strings.HasPrefix(text, "/") {
		err := fmt.Errorf("pattern %q is not a JSON Pointer: it must begin with /", text)
		return pathPattern{}, err
	}
	_, err := core.ParsePointer(text)
	if err != nil {
		err = fmt.Errorf("pattern %q: %w", text, err)
		return pathPattern{}, err
	}
	tokens := pointerTokens(text)
	for _, tok := range tokens {
		if strings.Contains(tok, wildcardOne) && !isWildcardToken(tok) {
			err = fmt.Errorf("pattern %q: token %q is neither a literal nor * (one token) nor ** (any number); a token cannot hold * among other characters", text, tok)
			return pathPattern{}, err
		}
	}
	pattern := pathPattern{text: text, tokens: tokens}
	return pattern, nil
}

// matches reports whether the pattern matches path's tokens.
func (p pathPattern) matches(path []string) bool {
	matches := p.after(path).whole()
	return matches
}

// reaches reports whether the pattern matches path or a path below it.
func (p pathPattern) reaches(path []string) bool {
	reaches := p.after(path) != nil
	return reaches
}

// positions are the pattern positions a match can stand at, each by its
// index: the pattern simulated as an automaton, in time proportional to the
// product of its length and the path's however many `**` it holds. The one
// past the last token is the whole pattern matched.
type positions []bool

// whole reports whether the pattern matches the path itself.
func (reached positions) whole() bool {
	whole := len(reached) > 0 && reached[len(reached)-1]
	return whole
}

// below reports whether the pattern can match a path below: any token it has
// left, a literal, * or **, matches at least one more.
func (reached positions) below() bool {
	below := len(reached) > 0 && slices.Contains(reached[:len(reached)-1], true)
	return below
}

// after is where p stands once path's tokens are consumed, nil where p
// matches neither path nor a path below it.
func (p pathPattern) after(path []string) positions {
	reached := make(positions, len(p.tokens)+1)
	reached[0] = true
	p.close(reached)
	for _, token := range path {
		reached = p.step(reached, token)
		if reached == nil {
			return nil
		}
	}
	return reached
}

// step is where p stands once token is consumed from reached, nil where
// nothing of p matches it.
func (p pathPattern) step(reached positions, token string) positions {
	var next positions
	for s, on := range reached {
		if !on || s == len(p.tokens) {
			continue
		}
		to := s + 1
		switch p.tokens[s] {
		case wildcardAny:
			to = s // ** takes this token and may take more
		case wildcardOne, token:
		default:
			continue
		}
		if next == nil {
			next = make(positions, len(reached))
		}
		next[to] = true
	}
	if next != nil {
		p.close(next)
	}
	return next
}

// close adds the positions a `**` reaches by taking no token.
func (p pathPattern) close(reached positions) {
	for s := range p.tokens {
		if reached[s] && p.tokens[s] == wildcardAny {
			reached[s+1] = true
		}
	}
}

// patternWalk is how far each of a list of patterns has matched a path, in
// the list's order, without those that match neither it nor a path below it.
// A walk of a value carries one down and steps it by each member's token, so
// asking the patterns about a member costs its own name and not its path.
type patternWalk []matching

type matching struct {
	pattern pathPattern
	reached positions
}

// walkPatterns is how far patterns have matched path, its tokens escaped.
func walkPatterns(patterns []pathPattern, path []string) patternWalk {
	var walk patternWalk
	for _, pattern := range patterns {
		reached := pattern.after(path)
		if reached != nil {
			walk = append(walk, matching{pattern: pattern, reached: reached})
		}
	}
	return walk
}

// step is w at the member an escaped token names.
func (w patternWalk) step(token string) patternWalk {
	var next patternWalk
	for _, m := range w {
		reached := m.pattern.step(m.reached, token)
		if reached != nil {
			next = append(next, matching{pattern: m.pattern, reached: reached})
		}
	}
	return next
}

// matched is the first pattern that matches the path itself.
func (w patternWalk) matched() (pathPattern, bool) {
	for _, m := range w {
		if m.reached.whole() {
			return m.pattern, true
		}
	}
	return pathPattern{}, false
}

// below reports whether a pattern can match a path below.
func (w patternWalk) below() bool {
	below := slices.ContainsFunc(w, func(m matching) bool {
		below := m.reached.below()
		return below
	})
	return below
}

// remainders are the patterns a path below must still match, one per way the
// pattern can have matched the path: suffixes of the pattern.
func (m matching) remainders() [][]string {
	var remainders [][]string
	for s := range m.pattern.tokens {
		if m.reached[s] {
			remainders = append(remainders, m.pattern.tokens[s:])
		}
	}
	return remainders
}

// compareSpecificity orders patterns most specific first: more leading
// literal tokens, then fewer `**`, then fewer `*`, then more tokens, then by
// text, so selection among overlapping patterns never depends on map order.
func compareSpecificity(a, b pathPattern) int {
	c := cmp.Compare(b.literalPrefix(), a.literalPrefix())
	if c != 0 {
		return c
	}
	c = cmp.Compare(a.count(wildcardAny), b.count(wildcardAny))
	if c != 0 {
		return c
	}
	c = cmp.Compare(a.count(wildcardOne), b.count(wildcardOne))
	if c != 0 {
		return c
	}
	c = cmp.Compare(len(b.tokens), len(a.tokens))
	if c != 0 {
		return c
	}
	specificity := strings.Compare(a.text, b.text)
	return specificity
}

// literalPrefix is the number of literal tokens before the first wildcard.
func (p pathPattern) literalPrefix() int {
	i := slices.IndexFunc(p.tokens, isWildcardToken)
	if i >= 0 {
		return i
	}
	literalPrefix := len(p.tokens)
	return literalPrefix
}

func (p pathPattern) count(wildcard string) int {
	n := 0
	for _, tok := range p.tokens {
		if tok == wildcard {
			n++
		}
	}
	return n
}

// isWildcard reports a pattern with a wildcard token, which matches by
// pattern rather than by its own text.
func (p pathPattern) isWildcard() bool {
	isWildcard := slices.ContainsFunc(p.tokens, isWildcardToken)
	return isWildcard
}

func isWildcardToken(t string) bool {
	ok := t == wildcardOne || t == wildcardAny
	return ok
}

// pointerTokens are a JSON Pointer's or pattern's reference tokens, still
// escaped: "" (the whole document) has none, "/" one empty token, and "/a//b"
// the three tokens "a", "" and "b". A leading slash is optional.
func pointerTokens(s string) []string {
	if s == "" {
		return nil
	}
	tokens := strings.Split(strings.TrimPrefix(s, "/"), "/")
	return tokens
}

// fieldToken is the first of pointerTokens' tokens, the one that names a field;
// "" for the whole document, whose pointer names none.
func fieldToken(s string) string {
	field, _, _ := strings.Cut(strings.TrimPrefix(s, "/"), "/")
	return field
}

// joinPointer is the JSON Pointer of escaped tokens.
func joinPointer(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	pointer := "/" + strings.Join(tokens, "/")
	return pointer
}
