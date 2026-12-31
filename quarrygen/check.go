package quarrygen

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ashtonian/quarry"
)

// Drift is how a catalog's file differs from what a run generates.
type Drift string

const (
	// Stale is a catalog whose file holds other contents.
	Stale Drift = "stale"
	// Missing is a catalog with no file.
	Missing Drift = "missing"
	// Orphaned is a generated file no resource of the run generates
	// (Options.Prune).
	Orphaned Drift = "orphaned"
)

// DriftedFile is one catalog file that differs from what a run generates.
type DriftedFile struct {
	Path  string
	Drift Drift
}

// DriftError is a check's refusal: the catalog files under its directory that
// are not what the same write would leave, by path.
type DriftError struct {
	Files []DriftedFile
}

// Error names each file on a line of its own.
func (e *DriftError) Error() string {
	var b strings.Builder
	b.WriteString("quarrygen: the catalogs are not what their schemas generate:")
	for _, file := range e.Files {
		_, _ = fmt.Fprintf(&b, "\n\t%s: %s", file.Drift, file.Path)
	}
	text := b.String()
	return text
}

// Check compares the catalogs Write would write under dir with the files
// there, and writes nothing: a *DriftError names every file that is stale,
// missing or orphaned. Any other error is one Write returns before it writes.
func Check(dir string, defs ...Definition) error {
	err := (Options{}).Check(dir, defs...)
	return err
}

// Check is Check under o.
func (o Options) Check(dir string, defs ...Definition) error {
	models, err := definitionModels(defs)
	if err != nil {
		return err
	}
	err = o.check(dir, models)
	return err
}

// CheckModel is Check of the catalogs WriteModel would write.
func CheckModel(dir string, graph *quarry.Model) error {
	err := (Options{}).CheckModel(dir, graph)
	return err
}

// CheckModel is CheckModel under o, of the definitions selected as
// Options.WriteModel selects them. A catalog of a definition left out is an
// orphan where the run's catalogs go.
func (o Options) CheckModel(dir string, graph *quarry.Model, selected ...quarry.AnyDefinition) error {
	models, err := graphModels(graph, selected)
	if err != nil {
		return err
	}
	err = o.check(dir, models)
	return err
}

// CheckSchema is Check of the catalogs WriteSchema would write.
func CheckSchema(dir string, data []byte, rows map[string]string) error {
	err := (Options{}).CheckSchema(dir, data, rows)
	return err
}

// CheckSchema is CheckSchema under o.
func (o Options) CheckSchema(dir string, data []byte, rows map[string]string) error {
	models, err := servedModels(data, rows)
	if err != nil {
		return err
	}
	err = o.check(dir, models)
	return err
}

func (o Options) check(dir string, run models) error {
	files, err := o.files(dir, run)
	if err != nil {
		return err
	}
	var drifted []DriftedFile
	for path, want := range files {
		held, err := checkCatalog(path)
		if err != nil {
			err = fmt.Errorf("checking %s: %w", path, err)
			return err
		}
		switch {
		case held == nil:
			drifted = append(drifted, DriftedFile{Path: path, Drift: Missing})
		case !bytes.Equal(held, want):
			drifted = append(drifted, DriftedFile{Path: path, Drift: Stale})
		}
	}
	orphans, err := o.orphans(dir, files)
	if err != nil {
		return err
	}
	for _, path := range orphans {
		drifted = append(drifted, DriftedFile{Path: path, Drift: Orphaned})
	}
	if len(drifted) == 0 {
		return nil
	}
	slices.SortFunc(drifted, func(a, b DriftedFile) int {
		order := strings.Compare(a.Path, b.Path)
		return order
	})
	err = &DriftError{Files: drifted}
	return err
}

// prune removes the orphans under dir, each with its directory when that
// leaves it empty.
func (o Options) prune(dir string, files map[string][]byte) error {
	orphans, err := o.orphans(dir, files)
	if err != nil {
		return err
	}
	for _, path := range orphans {
		err = os.Remove(path)
		if err != nil {
			err = fmt.Errorf("pruning %s: %w", path, err)
			return err
		}
		if o.OwnPackage {
			continue
		}
		pkg := filepath.Dir(path)
		left, err := os.ReadDir(pkg)
		if err == nil && len(left) == 0 {
			err = os.Remove(pkg)
		}
		if err != nil {
			err = fmt.Errorf("pruning %s: %w", pkg, err)
			return err
		}
	}
	return nil
}

// orphans are the generated catalogs in the places o's writes put catalogs
// under dir that files, a run's by path, does not hold, sorted. They are
// looked for nowhere deeper: another run may write under a directory of dir's.
func (o Options) orphans(dir string, files map[string][]byte) ([]string, error) {
	var places []string
	if o.OwnPackage {
		places = append(places, filepath.Join(dir, catalogName))
	} else {
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			err = fmt.Errorf("looking for orphaned catalogs: %w", err)
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() {
				places = append(places, filepath.Join(dir, entry.Name(), catalogName))
			}
		}
	}
	written := slices.Collect(maps.Keys(files))
	var orphans []string
	for _, path := range places {
		generated, err := isGenerated(path)
		if err != nil {
			err = fmt.Errorf("looking for orphaned catalogs: %w", err)
			return nil, err
		}
		if generated && !isOneOf(path, written) {
			orphans = append(orphans, path)
		}
	}
	slices.Sort(orphans)
	return orphans, nil
}

// isGenerated reports whether path is a file quarrygen wrote.
func isGenerated(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	generated := bytes.HasPrefix(data, []byte(header))
	return generated, nil
}

// isOneOf reports whether path is the file of one of paths. A file system
// that folds case holds one file under two spellings of its path.
func isOneOf(path string, paths []string) bool {
	if slices.Contains(paths, path) {
		return true
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	same := slices.ContainsFunc(paths, func(other string) bool {
		otherInfo, err := os.Stat(other)
		sameFile := err == nil && os.SameFile(info, otherInfo)
		return sameFile
	})
	return same
}
