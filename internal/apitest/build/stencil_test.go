//go:build unit

package build_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/internal/quarrytest"
)

// maxStencilsPerRowType bounds the functions the compiler stencils for each
// row type an application binds and serves: every method in the method set
// of *Resource[T], *Query[T] and the other generic types they return, every
// function of T exchange exports (Routes, WithTagger, WithTransaction,
// Conditional, Created, Updated, Deleted), and every generic function those
// reach, is compiled again for each row type, so their number sets what each
// row type costs to compile. Work that does not need T belongs to the engine (internal/engine) and to exchange's
// route table, which are compiled once. The bound is the count on Go 1.27,
// which CI's unit tests run on, the same on darwin/arm64, linux/amd64 and
// linux/arm64, so a change that adds to it raises it here, deliberately.
// Go 1.28's compiler reuses an instantiation a package the probe imports
// already compiled, so it counts fewer.
const maxStencilsPerRowType = 168

// maxHandleStencilsPerRowType bounds the same count for the catalog an
// application writes by hand for a row type, one handle of every type
// quarry/client has: each handle type's method set is compiled again for
// each row type. A catalog quarrygen writes declares no handle type
// (quarrygen's TestGeneratedCatalog).
const maxHandleStencilsPerRowType = 359

// One more row type costs the functions stenciled for it alone: the
// difference between the archives of a probe's packages that bind one and
// two row types (internal/stencilprobe).
func TestStencilsPerRowType(t *testing.T) {
	probes := []struct {
		name string
		dir  string
		max  int
	}{
		{name: "resource", dir: "../../../internal/stencilprobe", max: maxStencilsPerRowType},
		{name: "handles", dir: "../../../internal/stencilprobe/handles", max: maxHandleStencilsPerRowType},
	}
	for _, probe := range probes {
		t.Run(probe.name, func(t *testing.T) {
			oneDir := filepath.Join(probe.dir, "one")
			twoDir := filepath.Join(probe.dir, "two")
			// The probes reach the test only through the go commands it
			// runs, so it reads their sources: go test caches its result
			// keyed on the files it reads, and quarry's own are in its
			// binary.
			for _, dir := range []string{probe.dir, oneDir, twoDir} {
				sources, err := filepath.Glob(filepath.Join(dir, "*.go"))
				require.NoError(t, err)
				require.NotEmpty(t, sources, dir)
				for _, source := range sources {
					_, err = os.ReadFile(source)
					require.NoError(t, err)
				}
			}
			one := stencilsIn(t, oneDir)
			two := stencilsIn(t, twoDir)
			perType := len(two) - len(one)
			if perType > probe.max {
				t.Logf("functions stenciled for each of two row types:\n%s", strings.Join(two, "\n"))
			}
			assert.LessOrEqual(t, perType, probe.max, "functions stenciled per row type: %d for one row type, %d for two", len(one), len(two))
		})
	}
}

// stencilsIn are the instantiated quarry functions in pkg's compiled
// archive: the text symbols of a quarry package, the probe's own excluded,
// that carry type arguments.
func stencilsIn(t *testing.T, pkg string) []string {
	t.Helper()
	// Built here: the file go list -export names holds the package's export
	// data alone from Go 1.28 on, none of its code.
	archive := filepath.Join(t.TempDir(), "probe.a")
	quarrytest.GoOutput(t, "build", "-o", archive, pkg)
	nm := exec.CommandContext(t.Context(), "go", "tool", "nm", archive)
	symbols, err := nm.Output()
	exitErr, exited := errors.AsType[*exec.ExitError](err)
	if exited {
		t.Fatalf("go tool nm %s: %v: %s", archive, err, exitErr.Stderr)
	}
	require.NoError(t, err, "go tool nm %s", archive)
	const module = "github.com/ashtonian/quarry"
	const probe = module + "/internal/stencilprobe"
	var stencils []string
	for line := range strings.Lines(string(symbols)) {
		// address, kind, name; a name can hold spaces (a struct's shape).
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		kind := fields[1]
		name := strings.Join(fields[2:], " ")
		text := kind == "T" || kind == "t"
		ours := strings.HasPrefix(name, module) && !strings.HasPrefix(name, probe)
		if !text || !ours || !strings.Contains(name, "[") {
			continue
		}
		stencils = append(stencils, name)
	}
	slices.Sort(stencils)
	return stencils
}
