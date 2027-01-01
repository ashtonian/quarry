package dialect

import (
	"database/sql"
	"database/sql/driver"
	"strings"
	"uuid"
)

// UUIDs is an array of UUIDs as one parameter of type uuid[], an invalid one
// its NULL. Its Value is the array's literal, which any driver binds in any
// mode; quarry's pgx transport sends the UUIDs in binary, which the database
// reads without parsing a text.
type UUIDs []sql.Null[uuid.UUID]

var _ driver.Valuer = UUIDs(nil)

// Value is the array's literal, NULL for a nil array.
func (ids UUIDs) Value() (driver.Value, error) {
	if ids == nil {
		return nil, nil
	}
	const textLength = 36
	var b strings.Builder
	b.Grow(len("{}") + len(ids)*(textLength+len(",")))
	b.WriteByte('{')
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		if !id.Valid {
			b.WriteString("NULL")
			continue
		}
		b.WriteString(id.V.String())
	}
	b.WriteByte('}')
	literal := b.String()
	return literal, nil
}
