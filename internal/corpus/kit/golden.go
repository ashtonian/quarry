//go:build integration

package kit

import (
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// RepositoryFixture is the path of one of quarry's testdata files, which in
// the repository lie beside the provider package whose tests run the
// corpus. A downloaded module has none beside it, and the case skips; in
// the repository, a missing fixture fails.
func RepositoryFixture(t testing.TB, name string) string {
	t.Helper()
	const dir = "../testdata"
	_, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		t.Skipf("%s is quarry's testdata, in the repository beside the provider; a module archive does not carry it", dir)
	}
	require.NoError(t, err)
	fixture := filepath.Join(dir, name)
	return fixture
}

// Updating reports whether the test binary runs with -update, which
// rewrites the fixtures a case records instead of comparing them. The
// corpus's cases register no flag: the provider test binary that runs them
// does, in its TestMain, as the corpus's own does for TestCapabilityMatrix.
func Updating() bool {
	f := flag.Lookup("update")
	ok := f != nil && f.Value.String() == "true"
	return ok
}
