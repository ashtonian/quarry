package client

// TimeUnit is the calendar bucket, cut in UTC, of a group term over a
// timestamp or a date field, as a catalog's Bucket takes it. A date takes no
// UnitHour.
type TimeUnit string

// The calendar buckets; UnitWeek is the ISO week, from Monday.
const (
	UnitHour    TimeUnit = "hour"
	UnitDay     TimeUnit = "day"
	UnitWeek    TimeUnit = "week"
	UnitMonth   TimeUnit = "month"
	UnitQuarter TimeUnit = "quarter"
	UnitYear    TimeUnit = "year"
)
