package filtersql

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/filter"
)

// buildRawSQL injects a pre-built SQL expression in parentheses, so it is one
// operand of whatever joins it: a raw `a OR b` ANDed with the tenant floor
// must not bind the floor to `a` alone. Its local `$N` placeholders are
// renumbered to the builder's parameter indices, each bound to the matching
// RawArgs entry; a `$N` in a string literal, a quoted name or a comment is
// text (rawTokens).
//
// Each `$N` occurrence, left to right, gets its own parameter slot and its own
// RawArgs[N-1] append, so the result is correct for numbered (`$K`) and
// positional (`?`) dialects, repeated and out-of-order placeholders included.
func (b *SQLBuilder) buildRawSQL(s *buildState, node *filter.FilterNode) (string, error) {
	trimmed := strings.TrimSpace(node.RawSQL) // an empty predicate would admit every row
	if trimmed == "" {
		err := errors.New("filter: raw SQL node has no SQL")
		return "", err
	}
	bind := s.binder(b.dialect)
	var sb strings.Builder
	sb.WriteByte('(')
	tokens := rawTokens{sql: node.RawSQL}
	for !tokens.done() {
		text, placeholder, err := tokens.next()
		if err != nil {
			return "", err
		}
		if !placeholder {
			sb.WriteString(text)
			continue
		}
		n, err := strconv.Atoi(text[1:])
		if err != nil || n < 1 || n > len(node.RawArgs) {
			err = fmt.Errorf("raw SQL placeholder %s out of range [1,%d]", text, len(node.RawArgs))
			return "", err
		}
		sb.WriteString(bind(node.RawArgs[n-1]))
	}
	sb.WriteByte(')')
	rawSQL := sb.String()
	return rawSQL, nil
}

// rawTokens splits a raw SQL fragment into its `$N` placeholders and the text
// between them, reading quotes and comments as PostgreSQL, CockroachDB and
// SQLite all do. What one of them reads otherwise is no expression there (a
// dollar-quoted string on SQLite, a backquoted name on the other two), with
// two exceptions. A comment that holds the start of another is refused. Square
// brackets are a subscript, so a `$N` between them is a placeholder and a name
// SQLite would quote with them is written in double quotes. A quote or a
// comment the fragment leaves open is refused too, since the SQL after the
// fragment would be read as part of it.
type rawTokens struct {
	sql string
	at  int
}

func (r *rawTokens) done() bool {
	done := r.at >= len(r.sql)
	return done
}

// next returns the token at r and moves past it. placeholder reports a `$N`,
// whole: `$10` is one, never `$1` and a 0.
func (r *rawTokens) next() (text string, placeholder bool, err error) {
	start := r.at
	rest := r.sql[start:]
	c := rest[0]
	switch {
	case c == '\'':
		err = r.quoted("string literal", '\'', false)
	case c == '"' || c == '`':
		err = r.quoted("quoted name", c, false)
	case strings.HasPrefix(rest, "--"):
		err = r.through("comment", "--", "\n")
	case strings.HasPrefix(rest, "/*"):
		err = r.blockComment()
	case c == '$':
		placeholder, err = r.dollar()
	case startsName(c):
		err = r.name()
	default:
		r.at++
	}
	if err != nil {
		return "", false, err
	}
	text = r.sql[start:r.at]
	return text, placeholder, nil
}

// quoted moves past the text quote encloses, in which a doubled quote is one
// of its characters, and with escapes so is whatever follows a backslash.
func (r *rawTokens) quoted(what string, quote byte, escapes bool) error {
	for i := r.at + 1; i < len(r.sql); i++ {
		c := r.sql[i]
		if c == '\\' && escapes {
			i++
			continue
		}
		if c != quote {
			continue
		}
		doubled := i+1 < len(r.sql) && r.sql[i+1] == quote
		if doubled {
			i++
			continue
		}
		r.at = i + 1
		return nil
	}
	err := r.leftOpen(what)
	return err
}

// through moves past text that begins with opening and runs through the next
// closing.
func (r *rawTokens) through(what, opening, closing string) error {
	body := r.sql[r.at+len(opening):]
	n := strings.Index(body, closing)
	if n < 0 {
		err := r.leftOpen(what)
		return err
	}
	r.at += len(opening) + n + len(closing)
	return nil
}

// blockComment moves past a /* comment */. SQLite ends one at the first `*/`,
// and PostgreSQL and CockroachDB at the one that closes the outermost, so a
// comment within it would leave them different predicates.
func (r *rawTokens) blockComment() error {
	start := r.at
	err := r.through("comment", "/*", "*/")
	if err != nil {
		return err
	}
	body := r.sql[start+len("/*") : r.at]
	nested := strings.Contains(body, "/*")
	if nested {
		err = fmt.Errorf("raw SQL has a comment within the comment at byte %d, which not every database reads as one", start)
		return err
	}
	return nil
}

// dollar moves past what a dollar sign begins: a `$N` placeholder, a
// dollar-quoted string, or itself.
func (r *rawTokens) dollar() (placeholder bool, err error) {
	digits := r.at + 1
	end := digits
	for end < len(r.sql) && isDigit(r.sql[end]) {
		end++
	}
	if end > digits {
		r.at = end
		return true, nil
	}
	for end < len(r.sql) && continuesName(r.sql[end]) && r.sql[end] != '$' {
		end++
	}
	if end == len(r.sql) || r.sql[end] != '$' {
		r.at++
		return false, nil
	}
	delimiter := r.sql[r.at : end+1]
	err = r.through("dollar-quoted string", delimiter, delimiter)
	return false, err
}

// name moves past a bare name or keyword, which may hold a dollar sign after
// its first character, and past the string literal one that ends in E or B
// alone begins: a backslash in it escapes a quote (E'it\'s', and
// CockroachDB's b'it\'s').
func (r *rawTokens) name() error {
	start := r.at
	for r.at < len(r.sql) && continuesName(r.sql[r.at]) {
		r.at++
	}
	name := r.sql[start:r.at]
	escapes := strings.EqualFold(name, "e") || strings.EqualFold(name, "b")
	if !escapes || r.done() || r.sql[r.at] != '\'' {
		return nil
	}
	err := r.quoted("string literal", '\'', true)
	return err
}

func (r *rawTokens) leftOpen(what string) error {
	err := fmt.Errorf("raw SQL leaves the %s at byte %d open", what, r.at)
	return err
}

func isDigit(c byte) bool {
	digit := c >= '0' && c <= '9'
	return digit
}

// startsName reports whether c begins a bare SQL name: a letter, an
// underscore or a byte of a character outside ASCII.
func startsName(c byte) bool {
	letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	starts := letter || c == '_' || c >= 0x80
	return starts
}

func continuesName(c byte) bool {
	continues := startsName(c) || isDigit(c) || c == '$'
	return continues
}
