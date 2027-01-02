package dialect

import (
	"database/sql"
	"database/sql/driver"
	"strings"
	"time"
	"uuid"

	"github.com/ashtonian/quarry/rowtype"
)

// Element is a value an ArrayParam holds. Its String is the text the database
// reads as the element, and needs no quoting in an array's literal.
type Element interface {
	uuid.UUID | Date | TimeOfDay | Timestamp | rowtype.Interval
	String() string
}

// ArrayParam is an array of one type as one parameter, an invalid element its
// NULL. Its Value is the array's literal, which any driver binds in any mode;
// quarry's pgx transport sends the elements in binary, which the database reads
// without parsing a text. Dates and times have types of their own, since a
// driver takes a time.Time for an instant.
type ArrayParam[T Element] []sql.Null[T]

var _ driver.Valuer = ArrayParam[uuid.UUID](nil)

// Value is the array's literal, NULL for a nil array.
func (a ArrayParam[T]) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	const textLength = 36
	var b strings.Builder
	b.Grow(len("{}") + len(a)*(textLength+len(",")))
	b.WriteByte('{')
	for i, element := range a {
		if i > 0 {
			b.WriteByte(',')
		}
		if !element.Valid {
			b.WriteString("NULL")
			continue
		}
		b.WriteString(element.V.String())
	}
	b.WriteByte('}')
	literal := b.String()
	return literal, nil
}

// Date is a date, midnight UTC of it.
type Date time.Time

func (d Date) String() string {
	text := time.Time(d).Format(time.DateOnly)
	return text
}

// Timestamp is a timestamp without a time zone, read off the clock in UTC, to
// the microsecond.
type Timestamp time.Time

func (t Timestamp) String() string {
	text := time.Time(t).Format("2006-01-02T15:04:05.999999")
	return text
}

// TimeOfDay is a time of day, since midnight, to the microsecond.
type TimeOfDay time.Duration

func (t TimeOfDay) String() string {
	text := time.Time{}.Add(time.Duration(t)).Format("15:04:05.999999")
	return text
}
