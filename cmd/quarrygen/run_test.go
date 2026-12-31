//go:build unit

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A command line without a schema file to read is refused with the usage
// and exit status 2, before anything is read or written.
func TestRun_RefusesACommandLineWithoutASchema(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"no flags", nil, "-schema is required"},
		{"an empty -schema", []string{"-schema", ""}, "-schema is required"},
		{"the file without its flag", []string{"schemas.json"}, `unexpected argument "schemas.json"`},
		{"an unknown flag", []string{"-schema", "schemas.json", "-rows", "x=y"}, "flag provided but not defined: -rows"},
		{"a check that prunes", []string{"-schema", "schemas.json", "-check", "-prune"}, "-check writes nothing, and -prune removes files"},
		{"a repeated row", []string{"-schema", "schemas.json", "-row", "items=example.org/sdk.Item", "-row", "items=example.org/sdk.Other"}, "expected a unique resource=import/path.Type"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			status := run(tt.args, &stderr)
			assert.Equal(t, exitUsage, status)
			assert.Contains(t, stderr.String(), tt.want)
			assert.Contains(t, stderr.String(), usageMessage)
		})
	}
}

// -h prints the usage and succeeds, as the flag package's commands do.
func TestRun_HelpIsNoFailure(t *testing.T) {
	var stderr bytes.Buffer
	status := run([]string{"-h"}, &stderr)
	assert.Equal(t, exitOK, status)
	assert.Contains(t, stderr.String(), usageMessage)
}

// A schema file that cannot be read, or that generates nothing, fails with
// status 1 and the reason; a valid one writes the resource's catalog.
func TestRun_GeneratesFromTheSchemaFile(t *testing.T) {
	src := t.TempDir()
	schema := filepath.Join(src, "schemas.json")
	require.NoError(t, os.WriteFile(schema, []byte(`{"schemas":[{"version":2,"resource":"items"}]}`), 0o600))
	row := "items=example.org/sdk.Item"

	var stderr bytes.Buffer
	status := run([]string{"-schema", filepath.Join(src, "absent.json"), "-row", row}, &stderr)
	assert.Equal(t, exitFailed, status)
	assert.Contains(t, stderr.String(), "absent.json")

	stderr.Reset()
	status = run([]string{"-schema", schema, "-dir", t.TempDir()}, &stderr)
	assert.Equal(t, exitFailed, status)
	assert.Contains(t, stderr.String(), `missing SDK row for resource "items"`)

	stderr.Reset()
	out := t.TempDir()
	status = run([]string{"-schema", schema, "-dir", out, "-row", row}, &stderr)
	assert.Equal(t, exitOK, status, stderr.String())
	assert.FileExists(t, filepath.Join(out, "itemsq", "catalog_gen.go"))
}

func TestRun_PreflightsEveryCatalog(t *testing.T) {
	dir := t.TempDir()
	schema := filepath.Join(dir, "schemas.json")
	docs := []byte(`{"schemas":[{"version":2,"resource":"items"},{"version":2,"resource":"parts"}]}`)
	require.NoError(t, os.WriteFile(schema, docs, 0o600))
	args := []string{"-schema", schema, "-dir", dir, "-row", "items=example.org/model.Item", "-row", "parts=example.org/model.Part"}
	var stderr bytes.Buffer
	status := run(args, &stderr)
	require.Equal(t, exitOK, status, stderr.String())
	first := filepath.Join(dir, "itemsq", "catalog_gen.go")
	second := filepath.Join(dir, "partsq", "catalog_gen.go")
	generated, err := os.ReadFile(first)
	require.NoError(t, err)
	previous := append(bytes.Clone(generated), []byte("// local generation\n")...)
	owned := []byte("package partsq\n")
	require.NoError(t, os.WriteFile(first, previous, 0o600))
	bad := append([]string{}, args...)
	bad[len(bad)-1] = "parts=example.org/main.Part"
	status = run(bad, &stderr)
	assert.Equal(t, exitFailed, status)
	assert.Contains(t, stderr.String(), "generating parts")
	afterRender, err := os.ReadFile(first)
	require.NoError(t, err)
	assert.Equal(t, previous, afterRender)
	stderr.Reset()

	require.NoError(t, os.WriteFile(second, owned, 0o600))
	status = run(args, &stderr)
	assert.Equal(t, exitFailed, status)
	assert.Contains(t, stderr.String(), second)
	assert.FileExists(t, first)
	actual, err := os.ReadFile(first)
	require.NoError(t, err)
	assert.Equal(t, previous, actual)
	actual, err = os.ReadFile(second)
	require.NoError(t, err)
	assert.Equal(t, owned, actual)
	require.NoError(t, os.Remove(second))
	status = run(args, &stderr)
	require.Equal(t, exitOK, status, stderr.String())
	actual, err = os.ReadFile(first)
	require.NoError(t, err)
	assert.Equal(t, generated, actual)
}

// -check names each catalog that is stale, missing or orphaned and exits 1,
// changing no file; -prune removes the orphan as it writes the rest.
func TestRun_ChecksAndPrunes(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	schema := filepath.Join(src, "schemas.json")
	both := `{"schemas":[{"version":2,"resource":"items"},{"version":2,"resource":"parts"}]}`
	require.NoError(t, os.WriteFile(schema, []byte(both), 0o600))
	args := []string{"-schema", schema, "-dir", out, "-row", "items=example.org/sdk.Item", "-row", "parts=example.org/sdk.Part"}
	invoke := func(mode ...string) (int, string) {
		var stderr bytes.Buffer
		status := run(append(mode, args...), &stderr)
		printed := stderr.String()
		return status, printed
	}
	items := filepath.Join(out, "itemsq", "catalog_gen.go")
	parts := filepath.Join(out, "partsq", "catalog_gen.go")

	status, printed := invoke("-check")
	assert.Equal(t, exitFailed, status)
	assert.Contains(t, printed, "missing: "+items)
	assert.Contains(t, printed, "missing: "+parts)
	assert.NoFileExists(t, items)

	status, printed = invoke()
	require.Equal(t, exitOK, status, printed)
	status, printed = invoke("-check")
	assert.Equal(t, exitOK, status)
	assert.Empty(t, printed)

	require.NoError(t, os.WriteFile(schema, []byte(`{"version":2,"resource":"items"}`), 0o600))
	status, printed = invoke()
	require.Equal(t, exitOK, status, printed)
	assert.FileExists(t, parts, "a write without -prune")
	status, printed = invoke("-check")
	assert.Equal(t, exitFailed, status)
	assert.Contains(t, printed, "orphaned: "+parts)
	assert.NotContains(t, printed, items)

	status, printed = invoke("-prune")
	require.Equal(t, exitOK, status, printed)
	assert.NoDirExists(t, filepath.Dir(parts))
	status, printed = invoke("-check")
	assert.Equal(t, exitOK, status, printed)
}
