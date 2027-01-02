//go:build unit

package dialect

import (
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/rowtype"
)

func arrayOf[T Element](value T) driver.Valuer {
	array := ArrayParam[T]{{V: value, Valid: true}, sql.Null[T]{}}
	return array
}

// An array is its literal to a driver that knows none of its types, whose
// elements the database reads as the values they are.
func TestArrayParam_IsItsLiteral(t *testing.T) {
	stamp := time.Date(2026, time.January, 2, 3, 4, 5, 60_000, time.UTC)
	for _, tt := range []struct {
		name  string
		array driver.Valuer
		want  driver.Value
	}{
		{"UUIDs", arrayOf(uuid.UUID{15: 0xff}), "{00000000-0000-0000-0000-0000000000ff,NULL}"},
		{"dates", arrayOf(Date(stamp)), "{2026-01-02,NULL}"},
		{"timestamps", arrayOf(Timestamp(stamp)), "{2026-01-02T03:04:05.00006,NULL}"},
		{"times of day", arrayOf(TimeOfDay(24*time.Hour - time.Microsecond)), "{23:59:59.999999,NULL}"},
		{"intervals", arrayOf(rowtype.Interval{Months: 1, Microseconds: -1}), "{P1MT-0.000001S,NULL}"},
		{"no elements", ArrayParam[Date]{}, "{}"},
		{"NULL", ArrayParam[Date](nil), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			literal, err := tt.array.Value()
			require.NoError(t, err)
			assert.Equal(t, tt.want, literal)
		})
	}
}
