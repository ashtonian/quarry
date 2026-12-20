// Package build holds quarry's black-box tests of the module as built: the
// import layout, the stencil bound per row type, the catalog check under
// concurrency, observers, retries, and the benchmarks. Its tests build with
// the unit tag, or the concurrency tag for those that run quarry code on
// several goroutines.
package build
