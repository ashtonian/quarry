package filtersql

// The SQL names of the functions SQLite's group statements call, which
// quarrysql registers: the exact sum, least and greatest of canonical
// decimal texts, the float64 quotient groups order an average by, and a
// number's bucket.
const (
	SQLiteSumFunc     = "quarry_sum"
	SQLiteMinFunc     = "quarry_min"
	SQLiteMaxFunc     = "quarry_max"
	SQLiteAverageFunc = "quarry_average"
	SQLiteBucketFunc  = "quarry_bucket"
)
