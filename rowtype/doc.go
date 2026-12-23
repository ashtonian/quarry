// Package rowtype is the value types a row field is declared with for six
// SQL types: Date (DATE), LocalTime (TIME), Interval (INTERVAL), Inet
// (INET), CIDR (CIDR) and MACAddr (MACADDR).
//
// Each type has one canonical text, which its JSON, its text form, its SQL
// parameter and a cursor all use, so a value reads back as it was written
// on every provider:
//
//	type Booking struct {
//		ID     string            `json:"id" db:"id"`
//		Day    rowtype.Date      `json:"day" db:"day" quarry:"filter,sort"`
//		Opens  rowtype.LocalTime `json:"opens" db:"opens"`
//		Notice *rowtype.Interval `json:"notice" db:"notice"`
//	}
//
// A type's Parse function reads the spellings its type admits and returns
// the canonical one. No type holds NULL: a nullable column takes a pointer,
// and the zero value of every type but Interval, whose zero is PT0S, is
// invalid. DateOf and LocalTimeOf read the time.Time a driver scans a DATE
// or a TIME into.
//
// The package imports no other package of quarry.
package rowtype
