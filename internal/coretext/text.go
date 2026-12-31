package coretext

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ErrInvalidText is the error request text is refused with when it holds
// U+0000 or is not valid UTF-8.
var ErrInvalidText = errors.New("invalid text")

// CheckText refuses s when it holds U+0000 or is not valid UTF-8, wrapping
// ErrInvalidText. PostgreSQL refuses both in text and jsonb parameters, and
// SQLite stores them as sent and ends a LIKE or GLOB pattern at U+0000, so
// a request value holding either would fail at execution on one backend and
// match differently on another. Request values are checked where they are
// read; values the server stored are not.
func CheckText(s string) error {
	if strings.Contains(s, "\x00") {
		err := fmt.Errorf("%w: it holds U+0000, which no backend compares as written", ErrInvalidText)
		return err
	}
	if !utf8.ValidString(s) {
		err := errNotUTF8()
		return err
	}
	return nil
}

func errNotUTF8() error {
	err := fmt.Errorf("%w: it is not valid UTF-8", ErrInvalidText)
	return err
}
