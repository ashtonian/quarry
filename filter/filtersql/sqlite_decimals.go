package filtersql

import "github.com/ashtonian/quarry/internal/decimals"

// The names of the decimal functions a SQLite table's own expressions call:
// generated columns, CHECK constraints and indexes. The provider registers
// them (quarrysql.Register); a program that only writes a schema names them
// here and links no driver.
const (
	SQLiteDecimalFunc      = decimals.SQLiteValueFunc
	SQLiteDecimalKeyFunc   = decimals.SQLiteKeyFunc
	SQLiteDecimalAddFunc   = decimals.SQLiteAddFunc
	SQLiteDecimalSubFunc   = decimals.SQLiteSubFunc
	SQLiteDecimalMulFunc   = decimals.SQLiteMulFunc
	SQLiteDecimalDivFunc   = decimals.SQLiteDivFunc
	SQLiteDecimalAbsFunc   = decimals.SQLiteAbsFunc
	SQLiteDecimalRoundFunc = decimals.SQLiteRoundFunc
	SQLiteDecimalTruncFunc = decimals.SQLiteTruncFunc
	SQLiteDecimalCeilFunc  = decimals.SQLiteCeilFunc
	SQLiteDecimalFloorFunc = decimals.SQLiteFloorFunc
	SQLiteDecimalFloatFunc = decimals.SQLiteFloatFunc
	SQLiteDecimalFitsFunc  = decimals.SQLiteFitsFunc
)

// SQLiteDecimalCollation is the collation of a SQLite TEXT column of
// decimals, which the provider registers beside them.
const SQLiteDecimalCollation = decimals.SQLiteCollation
