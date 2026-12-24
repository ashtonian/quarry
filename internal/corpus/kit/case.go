//go:build integration

// Package kit is what the packages of the corpus share: the engine a
// provider's tests run it on (Engine) and the backend a case opens there
// (SQLBackend), a case and the capabilities it covers (Case, Capability),
// and the fixtures, rows and assertions more than one package's cases use.
// It imports none of those packages, and each of them imports it alone, so
// each compiles on its own.
package kit

import (
	"slices"
	"testing"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
)

// Case is one case of the corpus: a subtest of Run.
type Case struct {
	Name string
	// Only are the kinds of engine the case runs on, for a feature of
	// those engines alone; empty runs it on every engine.
	Only []Kind
	// Covers are the capabilities of the matrix the case executes, or
	// whose refusal it asserts, on every engine it runs on: the case is
	// the test each of their cells links on those engines.
	Covers []Capability
	Run    func(t *testing.T, engine Engine)
}

// RunsOn reports whether the case is a subtest of Run on an engine of
// kind k: every case but one for other engines alone (Only).
func (c Case) RunsOn(k Kind) bool {
	runsOn := len(c.Only) == 0 || slices.Contains(c.Only, k)
	return runsOn
}

// FiltersOn is the capabilities of filtering fields of each type in types.
func FiltersOn(types ...core.FieldType) []Capability {
	out := make([]Capability, len(types))
	for i, ft := range types {
		out[i] = FilterOn(ft)
	}
	return out
}

// PatchOps is the capabilities of updating rows by each operation in ops.
func PatchOps(ops ...patch.PatchOp) []Capability {
	out := make([]Capability, len(ops))
	for i, op := range ops {
		out[i] = PatchOp(op)
	}
	return out
}
