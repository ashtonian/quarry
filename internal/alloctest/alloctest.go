// Package alloctest measures what code allocates, for tests that hold work on
// a request to a budget its length sets.
package alloctest

import "runtime"

// Bytes is what run allocates, freed or not. It counts the whole process, so
// the caller runs nothing beside it: no parallel test.
func Bytes(run func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	allocated := after.TotalAlloc - before.TotalAlloc
	return allocated
}
