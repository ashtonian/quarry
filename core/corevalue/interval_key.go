package corevalue

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"time"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/rowtype"
)

// intervalKeyLen is the length of an IntervalKey: the whole days, then the
// microseconds within the last day.
const intervalKeyLen = 16

// microsPerDay is a day of an interval's comparison value: 24 hours,
// whatever the day it falls on.
const microsPerDay = int64(24 * time.Hour / time.Microsecond)

// IntervalKey is the comparison key of an interval written as its ISO 8601
// text, in any spelling ParseInterval reads: 16 bytes that order bytewise as
// PostgreSQL orders intervals and are equal exactly where it holds them
// equal. PostgreSQL compares an interval by one value (interval_cmp_value),
// a month counted as 30 days and a day as 24 hours:
//
//	months·30·86400e6 + days·86400e6 + microseconds
//
// so P1M, P30D and PT720H are one value and P1DT1H and PT25H another. The
// key holds that total as whole days, months·30 + days + ⌊µs/86400e6⌋, and
// the microseconds left within the day, µs mod 86400e6, floored so they are
// never negative: each total has one pair, P1DT-0.000001S and
// PT23H59M59.999999S both (0, 86399999999), and pairs order as their totals
// do. Both fit 64 bits for every Interval, so the key needs no 128-bit
// arithmetic. The days are written big-endian with the sign bit flipped,
// the microseconds big-endian.
//
// It is the one equality and order of interval values: CompareCanonical
// compares them by it, SQLite compares an interval
// column through it (parse_interval_key, which quarrysql registers),
// PostgreSQL compares the column itself and CockroachDB its DECIMAL cast,
// the same total in seconds, and quarry's corpus holds every provider to
// it. No sort, range, facet or key orders intervals (core.ErrIntervalKey).
//
// The key is a persisted format: an SQLite index on parse_interval_key
// holds these bytes, so a change to the encoding needs such an index
// rebuilt.
func IntervalKey(text string) ([]byte, error) {
	iv, err := rowtype.ParseInterval(text)
	if err != nil {
		return nil, err
	}
	key := appendIntervalKey(make([]byte, 0, intervalKeyLen), iv)
	return key, nil
}

// appendIntervalKey appends iv's IntervalKey to dst.
func appendIntervalKey(dst []byte, iv rowtype.Interval) []byte {
	days, micros := comparisonDays(iv)
	dst = binary.BigEndian.AppendUint64(dst, uint64(days)^(1<<63))
	dst = binary.BigEndian.AppendUint64(dst, uint64(micros))
	return dst
}

// comparisonDays is iv's comparison value (IntervalKey) as whole days and
// the microseconds within the last day, 0 ≤ micros < 86400e6. The days are
// at most 2³¹·31 + 2⁶³/86400e6 from zero, far inside int64.
func comparisonDays(iv rowtype.Interval) (days, micros int64) {
	whole := iv.Microseconds / microsPerDay
	micros = iv.Microseconds % microsPerDay
	if micros < 0 {
		whole--
		micros += microsPerDay
	}
	days = int64(iv.Months)*30 + int64(iv.Days) + whole
	return days, micros
}

// intervalScalar is v, an Interval or its ISO 8601 text, as the Scalar that
// compares it: its IntervalKey. An Interval of the fields PostgreSQL 17
// reserves for an infinite interval is refused, as its text is.
func intervalScalar(v any) (Scalar, error) {
	var iv rowtype.Interval
	switch x := v.(type) {
	case rowtype.Interval:
		err := x.Check()
		if err != nil {
			err = fmt.Errorf("interval %v: %w", x, err)
			return Scalar{}, err
		}
		iv = x
	case string:
		parsed, err := rowtype.ParseInterval(x)
		if err != nil {
			return Scalar{}, err
		}
		iv = parsed
	default:
		err := fmt.Errorf("expected ISO 8601 duration string, got %s", gowalker.TypeText(reflect.TypeOf(v)))
		return Scalar{}, err
	}
	var key [intervalKeyLen]byte
	s := Scalar{text: string(appendIntervalKey(key[:0], iv)), kind: scalarInterval}
	return s, nil
}
