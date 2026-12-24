//go:build unit

package quarryclient

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// maxStencilsPerRowType bounds the functions the compiler stencils for the
// client of each resource an SDK declares: every method in the method set
// of *Client[T, C, P] and of the answer types its methods return is
// compiled again for each row type, so their number sets what each
// resource costs an SDK to compile. Work that does not need the row type
// belongs to Collection, which is compiled once. The bound is the count on
// Go 1.27, which CI's unit tests run on, so a change that adds to it raises
// it here, deliberately. Go 1.28's compiler reuses an instantiation a package
// the probe imports already compiled, so it counts fewer.
const maxStencilsPerRowType = 74

// One more resource costs the functions stenciled for its client alone: the
// difference between the archives of the probe packages that hold one
// client and two (internal/stencilprobe).
func TestStencilsPerRowType(t *testing.T) {
	workspace := goOutput(t, "env", "GOWORK")
	if workspace == "" || workspace == "off" {
		t.Skip("the probes compile in quarry's workspace, against the quarry/client beside this module")
	}
	// The probes reach the test only through the go commands it runs, so it
	// reads their sources: go test caches its result keyed on the files it
	// reads.
	for _, dir := range []string{"internal/stencilprobe", "internal/stencilprobe/one", "internal/stencilprobe/two"} {
		sources, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(sources) == 0 {
			t.Fatalf("%s holds no Go source", dir)
		}
		for _, source := range sources {
			_, err = os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	one := stencilsIn(t, "./internal/stencilprobe/one")
	two := stencilsIn(t, "./internal/stencilprobe/two")
	perType := len(two) - len(one)
	if perType > maxStencilsPerRowType {
		t.Logf("functions stenciled for each of two row types:\n%s", strings.Join(two, "\n"))
		t.Errorf("%d functions stenciled per row type, %d for one row type and %d for two; the bound is %d", perType, len(one), len(two), maxStencilsPerRowType)
	}
}

// stencilsIn are the instantiated functions of quarry/client and this
// module in pkg's compiled archive: the text symbols of their packages, the
// probe's own excluded, that carry type arguments.
func stencilsIn(t *testing.T, pkg string) []string {
	t.Helper()
	// Built here: the file go list -export names holds the package's export
	// data alone from Go 1.28 on, none of its code.
	archive := filepath.Join(t.TempDir(), "probe.a")
	goOutput(t, "build", "-o", archive, pkg)
	symbols := goOutput(t, "tool", "nm", archive)
	const client = "github.com/ashtonian/quarry/client"
	const probe = client + "/quarryclient/internal/stencilprobe"
	var stencils []string
	for line := range strings.Lines(symbols) {
		// address, kind, name; a name can hold spaces (a struct's shape).
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		kind := fields[1]
		name := strings.Join(fields[2:], " ")
		text := kind == "T" || kind == "t"
		ours := strings.HasPrefix(name, client) && !strings.HasPrefix(name, probe)
		if !text || !ours || !strings.Contains(name, "[") {
			continue
		}
		stencils = append(stencils, name)
	}
	slices.Sort(stencils)
	return stencils
}

// goOutput is what the go command prints for args, trimmed.
func goOutput(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "go", args...).Output()
	exitErr, exited := errors.AsType[*exec.ExitError](err)
	if exited {
		t.Fatalf("go %s: %v: %s", strings.Join(args, " "), err, exitErr.Stderr)
	}
	if err != nil {
		t.Fatalf("go %s: %v", strings.Join(args, " "), err)
	}
	printed := strings.TrimSpace(string(out))
	return printed
}
