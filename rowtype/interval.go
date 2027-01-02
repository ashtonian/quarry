package rowtype

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode"

	"github.com/ashtonian/pkg/gowalker"
)

// Interval is a SQL INTERVAL, held as PostgreSQL holds one: months, days and
// microseconds, three independent fields, so 1 mon, 30 days and 720:00:00
// are three values a column stores and reads back as written. Filters
// compare intervals as PostgreSQL does, by one total that counts a month
// as 30 days and a day as 24 hours, so those three are equal. Interval's
// own == compares the fields, as stored. No sort, range or key orders
// intervals.
//
// Its canonical text is the ISO 8601 duration PostgreSQL writes under
// IntervalStyle iso_8601. Months are written as years and months, the
// microseconds as hours, minutes and seconds, each field carrying its own
// sign: P1Y2M3DT4H5M6.5S, P1DT-1H, PT0S. JSON, text, SQL parameters and
// cursors use it. The zero value is PT0S.
type Interval struct {
	Months       int32
	Days         int32
	Microseconds int64
}

const (
	microsPerSecond = 1_000_000
	microsPerMinute = 60 * microsPerSecond
	microsPerHour   = 60 * microsPerMinute
)

// ParseInterval reads an ISO 8601 duration in the designator format:
// P[nY][nM][nW][nD][T[nH][nM][nS]], each n an integer with an optional
// leading "-", and the seconds a decimal with up to six fractional digits
// (more only when they are zeros). A week is seven days. Fractions of other
// fields, the alternative format and a leading sign before "P" are refused,
// as is a total outside PostgreSQL's interval range.
func ParseInterval(value string) (Interval, error) {
	invalid := func(reason string) (Interval, error) {
		err := fmt.Errorf("invalid ISO 8601 duration %q: %s", value, reason)
		return Interval{}, err
	}
	rest, ok := strings.CutPrefix(value, "P")
	if !ok {
		interval, err := invalid("expected P[nY][nM][nW][nD][T[nH][nM][nS]]")
		return interval, err
	}
	datePart, timePart, hasTime := strings.Cut(rest, "T")
	if datePart == "" && !hasTime || hasTime && timePart == "" {
		interval, err := invalid("no fields")
		return interval, err
	}
	var months, days, micros fieldSum
	err := readDesignators(datePart, "YMWD", func(unit byte, n int64, frac int64) error {
		if frac != 0 {
			err := errors.New("only seconds may have a fraction")
			return err
		}
		switch unit {
		case 'Y':
			err := months.add(n, 12)
			return err
		case 'M':
			err := months.add(n, 1)
			return err
		case 'W':
			err := days.add(n, 7)
			return err
		}
		err := days.add(n, 1)
		return err
	})
	if err != nil {
		var interval Interval
		interval, err = invalid(err.Error())
		return interval, err
	}
	readDesignatorsErr := readDesignators(timePart, "HMS", func(unit byte, n int64, frac int64) error {
		switch unit {
		case 'H':
			if frac != 0 {
				onlySecondsFractionErr := errors.New("only seconds may have a fraction")
				return onlySecondsFractionErr
			}
			addErr := micros.add(n, microsPerHour)
			return addErr
		case 'M':
			if frac != 0 {
				onlySecondsFractionErr := errors.New("only seconds may have a fraction")
				return onlySecondsFractionErr
			}
			addErr := micros.add(n, microsPerMinute)
			return addErr
		}
		addErr := micros.add(n, microsPerSecond)
		if addErr != nil {
			return addErr
		}
		addErr = micros.add(frac, 1)
		return addErr
	})
	if readDesignatorsErr != nil {
		var interval Interval
		interval, err = invalid(readDesignatorsErr.Error())
		return interval, err
	}
	iv, err := intervalOf(months, days, micros)
	if err != nil {
		var interval Interval
		interval, err = invalid(err.Error())
		return interval, err
	}
	return iv, nil
}

// readDesignators reads a run of [-]n<unit> fields whose units appear in
// order within units, each at most once; only an "S" field may carry a
// fraction, passed to each as signed microseconds.
func readDesignators(s, units string, each func(unit byte, n, frac int64) error) error {
	next := 0
	for s != "" {
		end := strings.IndexAny(s, units)
		if end < 0 {
			err := fmt.Errorf("%q has no unit", s)
			return err
		}
		number, unit := s[:end], s[end]
		at := strings.IndexByte(units[next:], unit)
		if at < 0 {
			err := fmt.Errorf("unit %c out of order or repeated", unit)
			return err
		}
		next += at + 1
		n, frac, err := designatorNumber(number, unit == 'S')
		if err != nil {
			return err
		}
		err = each(unit, n, frac)
		if err != nil {
			return err
		}
		s = s[end+1:]
	}
	return nil
}

// designatorNumber reads [-]digits, and with fraction [-]digits[.digits],
// returning the integer part and the fraction as signed microseconds.
func designatorNumber(s string, fraction bool) (int64, int64, error) {
	negative := strings.HasPrefix(s, "-")
	whole, frac, hasFrac := strings.Cut(strings.TrimPrefix(s, "-"), ".")
	if hasFrac && (!fraction || frac == "") {
		err := fmt.Errorf("%q is not a number of the field", s)
		return 0, 0, err
	}
	n, ok := decimalDigits(whole)
	if !ok {
		err := fmt.Errorf("%q is not a number of the field", s)
		return 0, 0, err
	}
	micros, err := microFraction(frac)
	if err != nil {
		return 0, 0, err
	}
	if negative {
		n = -n
		micros = -micros
		return n, micros, nil
	}
	return n, micros, nil
}

// microFraction reads the digits after a decimal point as microseconds: up
// to nine digits, those past the sixth zeros.
func microFraction(frac string) (int64, error) {
	if frac == "" {
		return 0, nil
	}
	if len(frac) > 9 || !digits(frac) {
		err := fmt.Errorf("fraction %q is not 1 to 9 digits", frac)
		return 0, err
	}
	matched := len(frac) > 6 && strings.TrimRight(frac[6:], "0") != ""
	if matched {
		err := errors.New("precision finer than a microsecond")
		return 0, err
	}
	micros, _ := decimalDigits((frac + "000000")[:6])
	return micros, nil
}

// decimalDigits reads 1 to 18 ASCII digits, which always fit an int64.
func decimalDigits(s string) (int64, bool) {
	if len(s) > 18 || !digits(s) {
		return 0, false
	}
	var n int64
	for i := range len(s) {
		n = n*10 + int64(s[i]-'0')
	}
	return n, true
}

// fieldSum accumulates one interval field, refusing int64 overflow.
type fieldSum struct{ total int64 }

// add adds n×scale, scale positive.
func (f *fieldSum) add(n, scale int64) error {
	if n > math.MaxInt64/scale || n < math.MinInt64/scale {
		err := errors.New("out of range")
		return err
	}
	product := n * scale
	if product > 0 && f.total > math.MaxInt64-product || product < 0 && f.total < math.MinInt64-product {
		err := errors.New("out of range")
		return err
	}
	f.total += product
	return nil
}

// intervalOf checks accumulated fields against PostgreSQL's ranges.
func intervalOf(months, days, micros fieldSum) (Interval, error) {
	if months.total < math.MinInt32 || months.total > math.MaxInt32 || days.total < math.MinInt32 || days.total > math.MaxInt32 {
		err := errors.New("out of range")
		return Interval{}, err
	}
	iv := Interval{Months: int32(months.total), Days: int32(days.total), Microseconds: micros.total}
	err := iv.Check()
	if err != nil {
		return Interval{}, err
	}
	return iv, nil
}

// Check refuses the two field combinations PostgreSQL reserves for
// infinite intervals: written, either would be read back as infinity.
func (iv Interval) Check() error {
	if iv == (Interval{math.MaxInt32, math.MaxInt32, math.MaxInt64}) || iv == (Interval{math.MinInt32, math.MinInt32, math.MinInt64}) {
		err := errors.New("the field values PostgreSQL reserves for an infinite interval")
		return err
	}
	return nil
}

// String is the canonical ISO 8601 text, the form PostgreSQL's iso_8601
// IntervalStyle writes.
func (iv Interval) String() string {
	years, months := iv.Months/12, iv.Months%12
	t := iv.Microseconds
	hours := t / microsPerHour
	t -= hours * microsPerHour
	minutes := t / microsPerMinute
	t -= minutes * microsPerMinute
	seconds, fraction := t/microsPerSecond, t%microsPerSecond
	if years == 0 && months == 0 && iv.Days == 0 && hours == 0 && minutes == 0 && t == 0 {
		return "PT0S"
	}
	var b strings.Builder
	b.WriteByte('P')
	writeDesignator(&b, int64(years), 'Y')
	writeDesignator(&b, int64(months), 'M')
	writeDesignator(&b, int64(iv.Days), 'D')
	if hours == 0 && minutes == 0 && t == 0 {
		bString := b.String()
		return bString
	}
	b.WriteByte('T')
	writeDesignator(&b, hours, 'H')
	writeDesignator(&b, minutes, 'M')
	if t != 0 {
		if t < 0 {
			b.WriteByte('-')
			seconds, fraction = -seconds, -fraction
		}
		b.WriteString(strconv.FormatInt(seconds, 10))
		if fraction != 0 {
			b.WriteByte('.')
			b.WriteString(strings.TrimRight(fmt.Sprintf("%06d", fraction), "0"))
		}
		b.WriteByte('S')
	}
	bString := b.String()
	return bString
}

func writeDesignator(b *strings.Builder, n int64, unit byte) {
	if n != 0 {
		b.WriteString(strconv.FormatInt(n, 10))
		b.WriteByte(unit)
	}
}

func (iv Interval) MarshalText() ([]byte, error) {
	err := iv.Check()
	if err != nil {
		err = fmt.Errorf("interval %v: %w", iv, err)
		return nil, err
	}
	data := []byte(iv.String())
	return data, nil
}

func (iv *Interval) UnmarshalText(value []byte) error {
	parsed, err := ParseInterval(string(value))
	if err != nil {
		return err
	}
	*iv = parsed
	return nil
}

func (iv Interval) MarshalJSON() ([]byte, error) {
	text, err := iv.MarshalText()
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(string(text))
	return data, err
}

func (iv *Interval) UnmarshalJSON(value []byte) error {
	text, err := jsonText(value, "an interval", "*Interval")
	if err != nil {
		return err
	}
	err = iv.UnmarshalText([]byte(text))
	return err
}

// Value writes the canonical ISO 8601 text, which PostgreSQL reads under any
// IntervalStyle.
func (iv Interval) Value() (driver.Value, error) {
	text, err := iv.MarshalText()
	if err != nil {
		return nil, err
	}
	s := string(text)
	return s, nil
}

// Scan accepts the canonical text, the text PostgreSQL and CockroachDB write
// an interval as under every other IntervalStyle (postgres, the default:
// "1 year 2 mons -3 days +04:05:06.5"; sql_standard: "+1-2 -3 +4:05:06.5";
// postgres_verbose: "@ 1 year 2 mons -3 days 4 hours 5 mins 6.5 secs"), and
// pgx's ("14 mon -3 day 04:05:06.500000"). An infinite interval is refused:
// it has no ISO 8601 form.
func (iv *Interval) Scan(value any) error {
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		err := fmt.Errorf("scanning %s as an interval: unsupported source type", gowalker.TypeText(reflect.TypeOf(value)))
		return err
	}
	if strings.HasPrefix(text, "P") {
		err := iv.UnmarshalText([]byte(text))
		return err
	}
	parsed, err := parseStyledInterval(text)
	if err != nil {
		return err
	}
	*iv = parsed
	return nil
}

// errNotStyled is a text no IntervalStyle writes.
var errNotStyled = errors.New("no IntervalStyle's text")

// parseStyledInterval reads the text of every IntervalStyle but iso_8601, and
// pgx's. sql_standard alone names no unit; postgres and pgx's text end in a
// clock where postgres_verbose names its hours, minutes and seconds.
func parseStyledInterval(text string) (Interval, error) {
	counts, verbose := strings.CutPrefix(text, "@ ")
	sign := int64(1)
	if verbose {
		var ago bool
		counts, ago = strings.CutSuffix(counts, " ago")
		if ago {
			sign = -1
		}
	}
	var sum intervalSum
	fields := strings.Fields(counts)
	var err error
	if strings.ContainsFunc(counts, unicode.IsLetter) {
		err = sum.addNamed(fields, sign)
	} else {
		err = sum.addStandard(fields)
	}
	var iv Interval
	if err == nil {
		iv, err = intervalOf(sum.months, sum.days, sum.micros)
	}
	if err != nil {
		err = fmt.Errorf("invalid interval %q: expected ISO 8601 or the text of a PostgreSQL IntervalStyle", text)
		return Interval{}, err
	}
	return iv, nil
}

// intervalSum adds up the fields of an interval's text.
type intervalSum struct{ months, days, micros fieldSum }

// addNamed adds counts followed by their units, each unit at most once, and
// the clock that may end them. sign applies to the counts (postgres_verbose's
// "ago").
func (s *intervalSum) addNamed(fields []string, sign int64) error {
	seen := map[string]bool{}
	for len(fields) > 1 {
		unit := strings.TrimSuffix(fields[1], "s")
		if seen[unit] {
			return errNotStyled
		}
		seen[unit] = true
		own, count := cutSign(fields[0])
		err := s.addCount(sign*own, count, unit)
		if err != nil {
			return err
		}
		fields = fields[2:]
	}
	if len(fields) == 0 {
		return nil
	}
	own, clock := cutSign(fields[0])
	err := s.addClock(own, clock)
	return err
}

func (s *intervalSum) addCount(sign int64, count, unit string) error {
	if unit == "sec" {
		err := s.addSeconds(sign, count)
		return err
	}
	n, ok := decimalDigits(count)
	if !ok {
		return errNotStyled
	}
	var err error
	switch unit {
	case "year":
		err = s.months.add(sign*n, 12)
	case "mon":
		err = s.months.add(sign*n, 1)
	case "day":
		err = s.days.add(sign*n, 1)
	case "hour":
		err = s.micros.add(sign*n, microsPerHour)
	case "min":
		err = s.micros.add(sign*n, microsPerMinute)
	default:
		err = errNotStyled
	}
	return err
}

// addStandard adds sql_standard's forms: 0, years-months, a clock, days and a
// clock under one sign, and all three with a sign each where the signs differ
// or months go with days or a clock. Where days and a clock alone differ,
// CockroachDB writes those two with a sign each. A clock alone is postgres's
// form too.
func (s *intervalSum) addStandard(fields []string) error {
	switch len(fields) {
	case 1:
		if fields[0] == "0" {
			return nil
		}
		sign, field := cutSign(fields[0])
		if strings.Contains(field, ":") {
			err := s.addClock(sign, field)
			return err
		}
		err := s.addYearMonth(sign, field)
		return err
	case 2:
		daySign, days := cutSign(fields[0])
		clockSign, clock := cutSign(fields[1])
		if clock == fields[1] {
			clockSign = daySign
		}
		err := s.addCount(daySign, days, "day")
		if err != nil {
			return err
		}
		err = s.addClock(clockSign, clock)
		return err
	case 3:
		monthSign, yearMonth := cutSign(fields[0])
		daySign, days := cutSign(fields[1])
		clockSign, clock := cutSign(fields[2])
		if yearMonth == fields[0] || days == fields[1] || clock == fields[2] {
			return errNotStyled
		}
		err := s.addYearMonth(monthSign, yearMonth)
		if err != nil {
			return err
		}
		err = s.addCount(daySign, days, "day")
		if err != nil {
			return err
		}
		err = s.addClock(clockSign, clock)
		return err
	}
	return errNotStyled
}

// addYearMonth adds Y-M.
func (s *intervalSum) addYearMonth(sign int64, field string) error {
	years, months, _ := strings.Cut(field, "-")
	err := s.addCount(sign, years, "year")
	if err != nil {
		return err
	}
	err = s.addCount(sign, months, "mon")
	return err
}

// addClock adds H:MM:SS[.ffffff], any number of hours.
func (s *intervalSum) addClock(sign int64, clock string) error {
	parts := strings.Split(clock, ":")
	if len(parts) != 3 {
		return errNotStyled
	}
	whole, _, _ := strings.Cut(parts[2], ".")
	if !isSexagesimal(parts[1]) || !isSexagesimal(whole) {
		return errNotStyled
	}
	err := s.addCount(sign, parts[0], "hour")
	if err != nil {
		return err
	}
	err = s.addCount(sign, parts[1], "min")
	if err != nil {
		return err
	}
	err = s.addSeconds(sign, parts[2])
	return err
}

// isSexagesimal reports two digits from 00 to 59.
func isSexagesimal(text string) bool {
	sexagesimal := len(text) == 2 && text[0] <= '5' && digits(text)
	return sexagesimal
}

// addSeconds adds S[.ffffff].
func (s *intervalSum) addSeconds(sign int64, text string) error {
	whole, frac, hasFrac := strings.Cut(text, ".")
	seconds, ok := decimalDigits(whole)
	if !ok || hasFrac && (frac == "" || len(frac) > 6) {
		return errNotStyled
	}
	fraction, err := microFraction(frac)
	if err != nil {
		return err
	}
	err = s.micros.add(sign*seconds, microsPerSecond)
	if err != nil {
		return err
	}
	err = s.micros.add(sign*fraction, 1)
	return err
}

// cutSign is the sign text begins with, 1 where it has none, and the rest.
func cutSign(text string) (int64, string) {
	rest, negative := strings.CutPrefix(text, "-")
	if negative {
		return -1, rest
	}
	rest = strings.TrimPrefix(text, "+")
	return 1, rest
}
