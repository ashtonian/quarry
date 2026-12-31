package client

import (
	"math"
	"strconv"
	"time"
)

// retryAfter is the wait header's Retry-After asks for (RFC 9110, section
// 10.2.3): its seconds, or the time from the answer to its date, which is
// from header's Date and otherwise from received. ok is false for a field
// that is missing, repeated or neither form, and for a date with nothing to
// measure it from.
func retryAfter(header map[string][]string, received time.Time) (wait time.Duration, ok bool) {
	text := onlyValue(header, "Retry-After")
	if isDigits(text) {
		wait = secondsDuration(text)
		return wait, true
	}
	until, ok := parseHTTPDate(text)
	if !ok {
		return 0, false
	}
	date := onlyValue(header, "Date")
	answered, ok := parseHTTPDate(date)
	if !ok {
		answered = received
	}
	if answered.IsZero() {
		return 0, false
	}
	wait = max(until.Sub(answered), 0)
	return wait, true
}

// onlyValue is the value of header's field name, a canonical field name, and
// "" when header holds none or several.
func onlyValue(header map[string][]string, name string) string {
	values := header[name]
	if len(values) != 1 {
		return ""
	}
	value := values[0]
	return value
}

func isDigits(text string) bool {
	if text == "" {
		return false
	}
	for i := range len(text) {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	return true
}

// secondsDuration is digits in seconds, the longest Duration for more
// than one holds.
func secondsDuration(digits string) time.Duration {
	seconds, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || seconds > int64(math.MaxInt64/time.Second) {
		return math.MaxInt64
	}
	wait := time.Duration(seconds) * time.Second
	return wait
}

// parseHTTPDate reads the three forms of an HTTP date a recipient takes (RFC
// 9110, section 5.6.7), all in GMT: the one senders write, then the obsolete
// RFC 850 and asctime forms.
func parseHTTPDate(text string) (time.Time, bool) {
	layouts := [...]string{"Mon, 02 Jan 2006 15:04:05 GMT", "Monday, 02-Jan-06 15:04:05 GMT", time.ANSIC}
	for _, layout := range layouts {
		at, err := time.Parse(layout, text)
		if err == nil {
			return at, true
		}
	}
	return time.Time{}, false
}
