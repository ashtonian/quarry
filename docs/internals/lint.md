# Lint and formatting

What `make lint` runs, how its toolchain is pinned, and what to do when gofmt or `go fix` fails. For maintainers changing the lint configuration or fixing a finding.

`make lint` runs, in order: actionlint over every workflow, gofmt over every tracked Go file, then `go vet`, `go fix -diff`, staticcheck and golangci-lint over the workspace's modules and over each [Go program in `tools/`](#go-programs-in-tools).

## The pinned toolchain

`make lint` and CI use the native lint release pinned by version and manifest SHA-256 in `.lint-toolchain.lock.json`. The release includes stmtlint, ruleguard and the shared configuration.

- **Repository options** live in `.lint-overlay.json`. Inspect the composed policy with `tools/lint-toolchain effective-config`.
- **CI installs the same release.** The lint and `quarry-example` jobs install it with the `ashtonian/golangci-lint` action, pinned to the release's tagged commit. An upgrade changes the lock and both pins together: `tools/test_ci_release_checks.py` fails while the pins differ from one another or name another release than the lock.
- **Dependabot leaves that action alone.** It cannot read a `toolchain-v*` tag as a version and would pin the action's default branch.
- **Staticcheck and golangci-lint run on Go 1.27.4**, whatever toolchain vets. Earlier 1.27 releases misorder generic methods in export data, and staticcheck's facts about methods are then misattributed ([golang/go#82106](https://github.com/golang/go/issues/82106)).
- **actionlint's shellcheck and pyflakes passes are off**, so the result does not depend on what a host installed.

## New issues only

golangci-lint reports the findings introduced since the merge base with `origin/main`. That needs main's history: CI fetches it, and a local clone needs `origin/main` up to date. `make lint LINT_ALL=1` includes existing findings.

The overlay exempts three declarations of the filter conformance package from `gochecknoglobals`: its assignable `Now` clock, and its two memoized 100,000-operand test corpora.

## The examples

The examples have no baseline: `make quarry-example-check` holds each to every issue. To reproduce or fix a finding, run the launcher from the example's directory, outside the workspace:

```bash
GOWORK=off GOTOOLCHAIN=go1.27.4 <repository>/tools/lint-toolchain run --new-from-merge-base= ./...
```

- **Server example:** add `--build-tags=unit,integration`.
- **sqlc example:** add `--build-tags=integration`.
- **Apply stmtlint's rewrites:** add `--fix`, and read each rewrite before keeping it. `--fix` names a value it extracts after the call that made it (`getenv`, `uString`), so rename it to say what the value is.

## Go programs in tools/

A Go file in `tools/` is a program a check runs by its path (`go run tools/ci_api_surface.go`), in whatever module the check stands in. It starts with `//go:build ignore`, so it is part of no package and no module's pattern reaches it.

`make lint` hands each one to `go vet`, `go fix -diff`, staticcheck and golangci-lint by its path. `tools/test_ci_release_checks.py` fails on a Go file there without that line, and CI's lint job runs when one changes.

## gofmt and go fix

`make lint` fails on any tracked Go file `gofmt -l` lists, and on any rewrite `go fix -diff` proposes for the packages and tags it vets. Unlike golangci-lint's baseline, both judge all code, not only changed lines. `make fix` applies what they report.

Both tools come from Go 1.27.4, so a newer toolchain's fixers reach the code only when the Makefile's `GOFIX` moves to it. `GOFIX` turns off three fixers:

| Fixer | Why it is off |
|---|---|
| `embedlit` | It flattens composite literals of embedded structs; the tests of promoted fields spell the embedding out on purpose |
| `omitzero` | It deletes `omitempty` from struct-typed fields, where only `encoding/json` ignores it. The patch decoding reads it, and its tests declare it on struct fields to pin that |
| `stditerators` | It turns `reflect.Value.Field` walks into `reflect.Value.Fields`, which also builds each field's `StructField`: about ten times the cost of the walk it replaces |

### When gofmt or go fix fails

| Failure | Cause | Fix |
|---|---|---|
| `gofmt: run make fix` and a list of files | Those files are not gofmt-formatted | `make fix`, or `gofmt -w` the files |
| `make lint` stops on gofmt's `<file>:<line>:<col>: expected …` | gofmt cannot parse a tracked Go file, including one no build tag compiles | Fix the syntax; a deliberately malformed fixture belongs in a file without the `.go` extension |
| `make lint` prints a diff and fails after `go vet` | A `go fix` fixer has a rewrite for that code | `make fix`, review the result, commit it |
| A fixer's rewrite is wrong for the code | The fixer does not know a constraint the code has | Restructure the code so it states the constraint (in place of a loop `slices.Contains` would replace, `slices.ContainsFunc` compares a `[]byte` without copying it), or turn the fixer off in `GOFIX` and add it to the table above |
