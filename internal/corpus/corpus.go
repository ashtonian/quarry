//go:build integration

// Package corpus is the database-backed suite quarry's providers run: every
// case runs quarry over a fresh database, through resources on a provider
// or through filter's and patch's builders on the database itself, and
// asserts the rows that come back, the rows stored and the statements
// sent. quarrysql's tests run it on SQLite, quarrypgx's on PostgreSQL and
// quarrycrdb's on CockroachDB (Run), so each provider and dialect is held
// to the same cases. Each case names the capabilities it executes, which
// docs/reference/capabilities.md renders against each engine (TestCapabilityMatrix).
//
// The cases live in the packages under this one, by what they exercise,
// each listing its own (Cases), over the harness and the fixtures they
// share (kit). They are packages of their own because the memory a compile
// takes grows with the row types a package declares resources for, and
// make compile-memory holds every compile to a bound: a package that
// outgrows it is split. The fixtures quarry's package tests
// (internal/apitest, exchange, filter and the providers') also use live in
// internal/quarrytest.
package corpus

import (
	"slices"
	"testing"

	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// Run runs every case of the corpus on engine, each a parallel subtest named
// for the case, as many at once as go test's -parallel allows. Each case
// opens its own database (kit.Engine.Open), and most of its time is the server
// running its schema's statements, so the cases share the server rather
// than taking turns on it.
func Run(t *testing.T, engine kit.Engine) {
	t.Helper()
	switch {
	case !slices.Contains(kit.Kinds(), engine.Kind):
		t.Fatalf("corpus: no engine %q", engine.Kind)
	case engine.Open == nil || engine.CallerTx == nil:
		t.Fatalf("corpus: the %s engine has no Open or no CallerTx", engine.Kind)
	}
	for _, c := range allCases() {
		if !c.RunsOn(engine.Kind) {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			c.Run(t, engine)
		})
	}
}
