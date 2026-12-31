# Make targets and variables

Every make target, grouped by what it checks, and the variables that change what a target runs. Run every target from the repository root. [CONTRIBUTING](../../CONTRIBUTING.md#run-the-checks) names the few to run before pushing.

## Everything

| Command | What it runs |
|---|---|
| `make test` | Every module's tests from the working tree, race detector on, SQLite alone unless a server's DSN is set, and the TypeScript SDK's: `test-quarry-race-all`, `test-quarry-integration`, `test-quarry-client` and `test-quarry-sdk` |
| `make ci` | `test-ci`, `lint`, `test`, `release-check`, `release-config-check`, `api-check`, `compile-memory`, the SDK's release and registry checks, `quarry-example-check`, `quarry-sqlc-generate-check`, `docs-check` and `vulncheck`. With both database servers up it covers what CI runs but `test-quarry-cockroach` and `test-quarry-cross-server` |

## Go tests

| Command | What it runs |
|---|---|
| `make test-quarry-unit` | Quarry's unit tests (`-tags=unit`) over quarry and its provider and observer modules, without the race detector. It replays unchanged packages' passing results ([test cache](test-cache.md)) |
| `make test-quarry-race` | The same under the race detector, only the tests that run quarry code on several goroutines (files tagged `concurrency`). It replays too |
| `make test-quarry-race-all` | Every unit test under the race detector. It replays too |
| `make test-quarry-integration` | Quarry's integration race tests (`-tags=integration`) over every module but `quarrycrdb`; SQLite always runs, PostgreSQL, PostGIS and PgBouncer through explicit DSNs ([the SQL test matrix](sql-matrix.md)) |
| `make test-quarry-cockroach` | The CockroachDB provider's integration race tests, its corpus and workload among them, on the server `QUARRY_COCKROACH_DSN` names (`make quarry-cockroach-up` starts one) |
| `make test-quarry-cross-server` | The pgx providers' tests that need both servers, each provider's `New` refusing the other's, on `QUARRY_POSTGRES_DSN` and `QUARRY_COCKROACH_DSN` |
| `make test-quarry-client` | `client` and `client/quarryclient` race tests against quarry's recorded wire and corpora (`testdata`) |

## Database servers

| Command | What it runs |
|---|---|
| `make quarry-postgres-up` / `make quarry-postgres-down` | Start PostGIS on PostgreSQL 19 and a PgBouncer in transaction and one in statement pool mode in front of it, and print their exports / remove them ([the SQL test matrix](sql-matrix.md#postgresql-and-pgbouncer)) |
| `make quarry-cockroach-up` / `make quarry-cockroach-down` | Start a single CockroachDB node and print its export / remove it ([the SQL test matrix](sql-matrix.md#cockroachdb)) |

## The TypeScript SDK

| Command | What it runs |
|---|---|
| `make test-quarry-sdk` | The repository's pnpm contract, then the TypeScript SDK's type checks, lint, shared corpora and production build |
| `make quarry-sdk-release-check` | Packed SDK consumer, TypeScript declarations, runtime subpaths, sourcemaps and the packed README's links; run `make test-quarry-sdk` first, which builds the SDK |
| `make quarry-sdk-registry-check` | Registry readiness and retries: a version that appears late, never appears, or fails otherwise, through scripted pnpm and through the real pnpm against a loopback registry; integrity checks and the bounds' configuration |

## The examples

| Command | What it runs |
|---|---|
| `make quarry-example-check` | Both examples against the quarry working tree, on SQLite and on the servers `QUARRY_POSTGRES_DSN` and `QUARRY_COCKROACH_DSN` name: `make quarry-server-example-check` and `make quarry-sqlc-example-check` |
| `make quarry-server-example-check` | The [server example](../../examples/server/README.md): its generated query catalogs checked against its model (`make quarry-catalog-check`), its OpenAPI client regenerated from its `openapi.json` and compared (`make quarry-openapi-client-check`), then `go mod tidy -diff`, `go vet`, `go fix -diff`, staticcheck, golangci-lint ([every issue](lint.md#the-examples)) and its tagged tests under race, the README's walkthrough among them, on SQLite, and on PostgreSQL and CockroachDB |
| `make quarry-sqlc-example-check` | The [sqlc example](../../examples/sqlc/README.md): `go mod tidy -diff`, `go vet`, `go fix -diff`, staticcheck, golangci-lint ([every issue](lint.md#the-examples)) and its integration tests under race, quarry and sqlc in one transaction on SQLite and on PostgreSQL |
| `make quarry-sqlc-generate` | Regenerates the sqlc example's committed query code from its `sqlc.yaml` and SQL with the pinned sqlc (`SQLC`) |
| `make quarry-sqlc-generate-check` | Fails when the sqlc example's committed code differs from what the pinned sqlc generates (`sqlc diff`); `make quarry-sqlc-generate` fixes it |

## Documentation, lint and CI configuration

| Command | What it runs |
|---|---|
| `make docs-check` | Every module's Markdown, in the workspace or kept out of it, held to its code ([documentation checks](documentation-checks.md)) |
| `make lint` | actionlint over every workflow (`make lint-workflows` alone), gofmt over every tracked Go file, then `go vet`, [`go fix -diff`](lint.md#gofmt-and-go-fix), staticcheck and golangci-lint ([new issues only](lint.md#new-issues-only)) over the workspace's modules, with both build tags in one pass, and over each [Go program in `tools/`](lint.md#go-programs-in-tools) |
| `make fix` | Applies what `make lint`'s gofmt and `go fix -diff` report |
| `make vulncheck` | [govulncheck](https://go.dev/doc/security/vuln/) over every workspace module, and over each example on its own `go.mod`, against the vulnerability database as it stands: it fails on a vulnerability the code calls, in a dependency or in the standard library of the Go that runs it, not on one in a package the code never reaches |
| `make test-ci` | The CI configuration's self-tests (`tools/test_ci_*.py`): the change scope against the Makefile and the tracked tree, the workflows' gates, the Dependabot directories and `tools/db-up.sh`. The tests read the workflows and evaluate their gates with go-ci-actions' modules, from the install `make release-tools` prints |
| `make compile-memory` | The peak memory of every compile and link of the published modules' packages and tests, each compiled afresh: it lists the largest and fails when one takes more than `COMPILE_MEMORY_LIMIT_MIB` ([compile memory](compile-memory.md#compile-memory)) |

## Releases

| Command | What it runs |
|---|---|
| `make release-check` | Every module as a consumer gets it: the three module archive checks below. `RELEASE_CHECKS='quarry-release-check'` runs a subset |
| `make quarry-release-check` | Fresh module-archive consumer of quarry and its providers against `client` archived beside them at their shared version: tagged tests, the README program and a dependency audit |
| `make quarry-client-release-check` | Fresh module-archive consumer of `client` whose module graph holds the client alone, standard-library imports and no `net/http`, and the README program |
| `make quarryclient-release-check` | Fresh module-archive consumer of `client/quarryclient` against `client` archived beside it at their shared version, and the released httpx it requires: tests, no module beyond those and httpx's dependencies linked, no quarry server module in the graph, and the README program |
| `make release-tools` | Installs go-ci-actions at the commit `release-please.yml` pins, once per commit, and prints the install's directory. `make test-ci` and the release targets below run from it ([local tools](https://github.com/ashtonian/go-ci-actions/blob/main/docs/local-tools.md)) |
| `make release-config-check` | The release-please configuration against what a release needs of it: the tags, the linked group, and every version a release moves ([release configuration](releases.md#release-configuration)) |
| `make api-check` | Each published module's API, with the types of internal packages it exports, against its last release, read from the release's tag: it lists a `v0` module's incompatible changes and fails on any in a module at `v1` or above ([compatibility](releases.md#compatibility)). It needs the repository's history and tags |
| `make release-pr-check` | The open release PR's merge into main, as `origin` has both now. It changes nothing ([merging a release](releases.md#merging-a-release)) |
| `make release-merge` | Merges the open release PR, after the same check ([merging a release](releases.md#merging-a-release)) |

## Variables

| Make variable | Default | Description |
|---|---|---|
| `PACKAGES` | `all` | The packages the `test-*` and `lint` targets cover: `all`, or space-separated import paths, as CI passes the packages a change reaches. `make test-quarry-unit PACKAGES='github.com/ashtonian/quarry github.com/ashtonian/quarry/filter'` tests those two packages; each target takes its own modules' paths, and one with none runs nothing |
| `UNIT_TEST_COUNT` | empty | `go test`'s count flag for the unit targets: `test-quarry-unit`, `test-quarry-race` and `test-quarry-race-all`. Empty: a package replays its last passing result, shown `(cached)`, while its test binary and what its tests read are unchanged ([test cache](test-cache.md)). `-count=1` reruns every test, as the nightly run does. Every other target passes `-count=1` itself |
| `MODARCHIVE` | `github.com/ashtonian/ci/modarchive@v0.2.1` | The [modarchive](https://github.com/ashtonian/ci/tree/main/modarchive) release the module archive checks run, as `module@version`; make exports it to their scripts, which refuse to run without it. It versions each module by `.release-please-manifest.json` |
| `DOCCHECK` | `github.com/ashtonian/ci/doccheck@v0.2.0` | The [doccheck](https://github.com/ashtonian/ci/tree/main/doccheck) release `make docs-check` runs, as `module@version` |
| `APIDIFF` | `golang.org/x/exp/cmd/apidiff@v0.0.0-20261221221335-b60be12c2001` | The [apidiff](https://pkg.go.dev/golang.org/x/exp/cmd/apidiff) `make api-check` runs, as `module@version`; `golang.org/x/exp` tags no release, so the version is a commit's pseudo-version. make exports it to the check |
| `COMPILE_MEMORY_LIMIT_MIB` | `2048` | The most resident memory, in MiB, one compile or link may take under `make compile-memory` ([compile memory](compile-memory.md#compile-memory)) |
| `SQLC` | `go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.32.0` | The sqlc release the generate targets run |
| `LINT_ALL` | empty | Empty: golangci-lint in `make lint` reports only the issues on lines changed since the merge base with `origin/main`. `1`: every issue. The examples are held to every issue either way |
| `LINT_TOOLCHAIN` | `$(CURDIR)/tools/lint-toolchain` | The launcher that verifies the pinned lint release and composes the lint configuration |
| `RELEASE_CHECKS` | every module's release check | The checks `make release-check` runs |
| `RELEASE_MERGE_DRY_RUN` | empty | Empty: `make release-merge` stages the merge of the release PR its check passes and lands it once CI passes on it. `1`: it prints the `git commit-tree` and `git push` commands instead, and what CI shows on a merge already staged |

The database servers' variables are with [the SQL test matrix](sql-matrix.md), and the SDK registry's with [SDK publication](sdk-publication.md#variables).

## Why every package builds with the race detector

Every package builds with the race detector, modernc's SQLite included, though instrumenting it makes the SQLite-backed suites about five times slower. A package built without it leaves the linker uninstrumented copies of the generic code all packages share, `sync.Map`'s among them, and the detector then reports a correct publish through any `sync.Map` in the binary as a race ([golang/go#83598](https://github.com/golang/go/issues/83598)).

Quarry's one goroutine of its own is the catalog check's read, whose tests carry the `concurrency` tag. Another test that starts a read waits for it as one caller does, so it can fail under race only for a race in the read, which the tagged tests exercise.

A unit test file that starts goroutines or calls `t.Parallel` carries the tag; `tools/test_ci_quarry_race.py` fails when one does not.
