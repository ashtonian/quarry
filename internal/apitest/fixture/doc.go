// Package fixture holds the row types, resources and helpers that more than
// one of quarry's black-box test packages under internal/apitest use. It has
// no tests of its own. Each file carries the build tag of the tests its
// declarations came from: unit, or unit || concurrency for what the
// concurrency tests use as well.
package fixture
