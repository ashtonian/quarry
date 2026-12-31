//go:build unit

package quarrygen

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
)

// CheckedRow and CheckedOwner are the rows of the catalogs checked, exported
// for the sibling packages to name.
type CheckedRow struct {
	ID      string `json:"id" db:"id" quarry:"filter"`
	OwnerID string `json:"owner_id" db:"owner_id" quarry:"filter"`
}

type CheckedOwner struct {
	ID string `json:"id" db:"id" quarry:"filter"`
}

// checkedModels are a model of three resources and the same without the last.
func checkedModels(t *testing.T) (all, fewer *quarry.Model) {
	t.Helper()
	rows, err := quarry.Define[CheckedRow]("local_rows")
	require.NoError(t, err)
	owners, err := quarry.Define[CheckedOwner]("local_owners")
	require.NoError(t, err)
	keepers, err := quarry.Define[CheckedOwner]("local_keepers")
	require.NoError(t, err)
	owner := quarry.Related(rows, "owner", quarry.BelongsTo(owners, "owner_id"))
	keeper := quarry.Related(owners, "keeper", quarry.HasMany(keepers, "id"))
	all, err = quarry.NewModel(owner, keeper)
	require.NoError(t, err)
	fewer, err = quarry.NewModel(owner)
	require.NoError(t, err)
	return all, fewer
}

// fileState is what a check leaves as it was: a file's contents and its
// modification time.
type fileState struct {
	contents string
	modified time.Time
}

func filesUnder(t *testing.T, dir string) map[string]fileState {
	t.Helper()
	files := map[string]fileState{}
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		state := fileState{modified: info.ModTime()}
		if !entry.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			state.contents = string(data)
		}
		files[path] = state
		return nil
	})
	require.NoError(t, err)
	return files
}

// requireDrift requires err to name exactly want, by path.
func requireDrift(t *testing.T, err error, want ...DriftedFile) {
	t.Helper()
	var drift *DriftError
	require.ErrorAs(t, err, &drift)
	assert.Equal(t, want, drift.Files)
	for _, file := range want {
		assert.ErrorContains(t, err, string(file.Drift)+": "+file.Path)
	}
}

// A check passes over what a write left, names a catalog edited, deleted or
// no longer generated, each by its path, and changes no file.
func TestCheckModel_NamesEveryFileThatDiffers(t *testing.T) {
	all, fewer := checkedModels(t)
	dir := t.TempDir()
	catalogOf := func(resource string) string {
		path := filepath.Join(dir, resource+"q", catalogName)
		return path
	}
	rows, owners, keepers := catalogOf("local_rows"), catalogOf("local_owners"), catalogOf("local_keepers")

	absent := filepath.Join(dir, "absent")
	requireDrift(t, CheckModel(absent, fewer),
		DriftedFile{filepath.Join(absent, "local_ownersq", catalogName), Missing},
		DriftedFile{filepath.Join(absent, "local_rowsq", catalogName), Missing})
	assert.NoDirExists(t, absent)

	require.NoError(t, WriteModel(dir, all))
	require.NoError(t, CheckModel(dir, all))

	edited, err := os.ReadFile(rows)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(rows, append(edited, "// edited\n"...), 0o600))
	require.NoError(t, os.Remove(owners))
	before := filesUnder(t, dir)
	requireDrift(t, CheckModel(dir, fewer), DriftedFile{keepers, Orphaned}, DriftedFile{owners, Missing}, DriftedFile{rows, Stale})
	assert.Equal(t, before, filesUnder(t, dir))

	// A write would refuse a file of the application's own in a catalog's
	// place, and so does the check.
	require.NoError(t, os.WriteFile(owners, []byte("package local_ownersq\n"), 0o600))
	err = CheckModel(dir, fewer)
	require.ErrorContains(t, err, owners+" is not a generated catalog")
	var drift *DriftError
	assert.NotErrorAs(t, err, &drift)
}

// Prune removes a catalog no resource generates and the directory that leaves
// empty, and nothing else: no catalog_gen.go without the generated header, no
// directory that holds another file, and no catalog another run writes in
// dir itself or deeper than the run's own.
func TestPrune_RemovesTheOrphansAlone(t *testing.T) {
	all, fewer := checkedModels(t)
	dir := t.TempDir()
	put := func(contents string, path ...string) string {
		file := filepath.Join(append([]string{dir}, path...)...)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o750))
		require.NoError(t, os.WriteFile(file, []byte(contents), 0o600))
		return file
	}
	require.NoError(t, WriteModel(dir, all))
	orphan := filepath.Join(dir, "local_keepersq", catalogName)
	beside := put(header+"package goneq\n", "goneq", catalogName)
	neighbour := put("package goneq\n", "goneq", "extra.go")
	kept := []string{
		neighbour,
		put("package handq\n", "handq", catalogName),
		put(header+"package model\n", catalogName),
		put(header+"package otherq\n", "nested", "otherq", catalogName),
	}

	require.NoError(t, WriteModel(dir, fewer))
	assert.FileExists(t, orphan, "a write that does not prune")

	pruning := Options{Prune: true}
	requireDrift(t, pruning.CheckModel(dir, fewer), DriftedFile{beside, Orphaned}, DriftedFile{orphan, Orphaned})
	assert.FileExists(t, orphan, "a check under Prune")

	require.NoError(t, pruning.WriteModel(dir, fewer))
	assert.NoDirExists(t, filepath.Dir(orphan))
	assert.NoFileExists(t, beside)
	for _, path := range kept {
		assert.FileExists(t, path)
	}
	require.NoError(t, CheckModel(dir, fewer))
}

// A run whose catalogs do not generate removes nothing.
func TestPrune_FollowsACompleteWrite(t *testing.T) {
	all, _ := checkedModels(t)
	dir := t.TempDir()
	require.NoError(t, WriteModel(dir, all))
	owners, err := quarry.Define[CheckedOwner]("local_owners")
	require.NoError(t, err)
	invalid, err := quarry.Define[CheckedOwner]("local_owners")
	require.NoError(t, err)
	before := filesUnder(t, dir)
	err = Options{Prune: true}.Write(dir, owners.Declaration(), invalid.Declaration())
	require.ErrorContains(t, err, "multiple catalogs would write")
	assert.Equal(t, before, filesUnder(t, dir))
}

// Under OwnPackage a run writes and checks dir's own catalog, and leaves the
// packages below it, which other runs write, out of both.
func TestCheck_OwnPackage(t *testing.T) {
	rows, err := quarry.Define[CheckedRow]("local_rows")
	require.NoError(t, err)
	owners, err := quarry.Define[CheckedOwner]("local_owners")
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, Write(dir, owners.Declaration()))
	own := Options{OwnPackage: true, Prune: true}
	place := filepath.Join(dir, catalogName)
	requireDrift(t, own.Check(dir, rows.Declaration()), DriftedFile{place, Missing})
	require.NoError(t, own.Write(dir, rows.Declaration()))
	require.NoError(t, own.Check(dir, rows.Declaration()))
	require.NoError(t, Check(dir, owners.Declaration()))
	requireDrift(t, own.Check(dir, owners.Declaration()), DriftedFile{place, Stale})
}
