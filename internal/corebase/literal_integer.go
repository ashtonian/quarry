package corebase

// LiteralInteger is how a literal reads as a 64-bit integer.
type LiteralInteger uint8

const (
	// IntegerExact: an integer within int64 or, above it, uint64.
	IntegerExact LiteralInteger = iota
	// IntegerFraction: not an integer.
	IntegerFraction
	// IntegerOverflow: an integer below math.MinInt64 or above
	// math.MaxUint64.
	IntegerOverflow
)
