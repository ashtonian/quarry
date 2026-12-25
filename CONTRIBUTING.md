# Contributing

[README](README.md) · [Operations and verification](docs/operations.md#verification) · [TypeScript SDK](sdk/ts/README.md) · [Server example](examples/server/README.md) · [sqlc example](examples/sqlc/README.md)

## Development

The repository's `go.work` ties quarry's seven modules together: quarry at the root, its providers (`quarrysql`, `quarrypgx`, `quarrycrdb`), the pgx transport the PostgreSQL and CockroachDB providers share (`internal/pgxconn`), and the Go client modules (`client`, `client/quarryclient`). A change to one is tested against the others' working trees. The modules release together at one version, and each requires the others it uses at that version; until that version is tagged the go command cannot read its `go.mod` from the module proxy, so `go.work`'s `replace` pins answer for them with the workspace's own copies. The examples (`examples/server`, `examples/sqlc`) are modules kept out of the workspace, each with a dependency graph of its own, that replace quarry's modules with this working tree.

Development requires:

- Go 1.27 or later.
- For the TypeScript SDK's targets, Node.js 22.13 or later (the SDK's `engines` floor) and the pnpm release `sdk/ts/package.json` pins in `packageManager` (pnpm 12). `make test-quarry-sdk` starts with `tools/check-pnpm.mjs`, which refuses any other pnpm on `PATH` and names the command that installs the pinned one (`npm install --global pnpm@X.Y.Z`).
- Docker, for the PostgreSQL, PgBouncer and CockroachDB servers the integration targets run against ([Quarry SQL matrix](#quarry-sql-matrix)).
- A C compiler for `make quarry-sqlc-generate` and `make quarry-sqlc-generate-check`: sqlc's PostgreSQL parser is cgo.
- Python 3, for `make lint` (the lint toolchain's launcher) and `make test-ci`.
- For the release targets, npm, and the GitHub CLI signed in (`gh auth login`) or a `GITHUB_TOKEN`.

Run every target from the repository root.

| Command | What it runs |
|---|---|
| `make test` | Every module's tests from the working tree, race detector on, SQLite alone unless a server's DSN is set, and the TypeScript SDK's: `test-quarry-race-all`, `test-quarry-integration`, `test-quarry-client` and `test-quarry-sdk` |
| `make test-quarry-unit` / `make test-quarry-race` / `make test-quarry-race-all` | Quarry's unit tests (`-tags=unit`) over quarry and its provider modules without the race detector / under it, only the tests that run quarry code on several goroutines (files tagged `concurrency`) / every unit test under it. They replay unchanged packages' passing results ([test cache](#test-cache)) |
| `make test-quarry-integration` | Quarry's integration race tests (`-tags=integration`) over every module but `quarrycrdb`; SQLite always runs, PostgreSQL, PostGIS and PgBouncer through explicit DSNs ([Quarry SQL matrix](#quarry-sql-matrix)) |
| `make test-quarry-cockroach` | The CockroachDB provider's integration race tests, its corpus and workload among them, on the server `QUARRY_COCKROACH_DSN` names (`make quarry-cockroach-up` starts one) |
| `make test-quarry-cross-server` | The pgx providers' tests that need both servers, each provider's `New` refusing the other's, on `QUARRY_POSTGRES_DSN` and `QUARRY_COCKROACH_DSN` |
| `make quarry-postgres-up` / `make quarry-postgres-down` | Start PostGIS on PostgreSQL 18 and a PgBouncer in transaction and one in statement pool mode in front of it, and print their exports / remove them ([Quarry SQL matrix](#quarry-sql-matrix)) |
| `make quarry-cockroach-up` / `make quarry-cockroach-down` | Start a single CockroachDB node and print its export / remove it |
| `make test-quarry-client` | `client` and `client/quarryclient` race tests against quarry's recorded wire and corpora (`testdata`) |
| `make quarry-release-check` | Fresh module-archive consumer of quarry and its providers against `client` archived beside them at their shared version: tagged tests, the README program and a dependency audit |
| `make quarry-client-release-check` | Fresh module-archive consumer of `client` whose module graph holds the client alone, standard-library imports and no `net/http`, and the README program |
| `make quarryclient-release-check` | Fresh module-archive consumer of `client/quarryclient` against `client` archived beside it at their shared version, and the released httpx it requires: tests, no module beyond those and httpx's dependencies linked, no quarry server module in the graph, and the README program |
| `make test-quarry-sdk` | The repository's pnpm contract, then the TypeScript SDK's type checks, lint, shared corpora and production build |
| `make quarry-sdk-release-check` | Packed SDK consumer, TypeScript declarations, runtime subpaths and sourcemaps; run `make test-quarry-sdk` first, which builds the SDK |
| `make quarry-sdk-registry-check` | Registry readiness and retries: a version that appears late, never appears, or fails otherwise, through scripted pnpm and through the real pnpm against a loopback registry; integrity checks and the bounds' configuration |
| `make quarry-example-check` | Both examples against the quarry working tree, on SQLite and on the servers `QUARRY_POSTGRES_DSN` and `QUARRY_COCKROACH_DSN` name: `make quarry-server-example-check` and `make quarry-sqlc-example-check` |
| `make quarry-server-example-check` | The [server example](examples/server/README.md): its generated query catalogs regenerated and compared (`make quarry-catalog-check`), its OpenAPI client regenerated from its `openapi.json` and compared (`make quarry-openapi-client-check`), then `go mod tidy -diff`, `go vet`, `go fix -diff`, staticcheck, golangci-lint ([every issue](#lint)) and its tagged tests under race, the README's walkthrough among them, on SQLite, and on PostgreSQL and CockroachDB |
| `make quarry-sqlc-example-check` | The [sqlc example](examples/sqlc/README.md): `go mod tidy -diff`, `go vet`, `go fix -diff`, staticcheck, golangci-lint ([every issue](#lint)) and its integration tests under race, quarry and sqlc in one transaction on SQLite and on PostgreSQL |
| `make quarry-sqlc-generate` | Regenerates the sqlc example's committed query code from its `sqlc.yaml` and SQL with the pinned sqlc (`SQLC`) |
| `make quarry-sqlc-generate-check` | Fails when the sqlc example's committed code differs from what the pinned sqlc generates (`sqlc diff`); `make quarry-sqlc-generate` fixes it |
| `make docs-check` | Every module's Markdown, in the workspace or kept out of it, held to its code ([Documentation checks](#documentation-checks)) |
| `make lint` | actionlint over every workflow (`make lint-workflows` alone), gofmt over every tracked Go file, then `go vet`, [`go fix -diff`](#gofmt-and-go-fix), staticcheck and golangci-lint ([new issues only](#lint)) over the workspace's modules, with both build tags in one pass, and over each [Go program in `tools/`](#lint) |
| `make fix` | Applies what `make lint`'s gofmt and `go fix -diff` report |
| `make vulncheck` | [govulncheck](https://go.dev/doc/security/vuln/) over every workspace module, and over each example on its own `go.mod`, against the vulnerability database as it stands: it fails on a vulnerability the code calls, in a dependency or in the standard library of the Go that runs it, not on one in a package the code never reaches |
| `make test-ci` | The CI configuration's self-tests (`tools/test_ci_*.py`): the change scope against the Makefile and the tracked tree, the workflows' gates, the Dependabot directories and `tools/db-up.sh` |
| `make release-check` | Every module as a consumer gets it: the three module archive checks above. `RELEASE_CHECKS='quarry-release-check'` runs a subset |
| `make release-config-check` | The release-please configuration against what a release needs of it: the tags, the linked group, and every version a release moves ([Releases](#releases)) |
| `make api-check` | Each published module's API, with the types of internal packages it exports, against its last release, read from the release's tag: it lists a `v0` module's incompatible changes and fails on any in a module at `v1` or above ([Compatibility](#compatibility)). It needs the repository's history and tags |
| `make compile-memory` | The peak memory of every compile and link of the published modules' packages and tests, each compiled afresh: it lists the largest and fails when one takes more than `COMPILE_MEMORY_LIMIT_MIB` ([Compile memory](#compile-memory)) |
| `make release-pr-check` | The open release PR's merge into main, as `origin` has both now. It changes nothing ([Merging a release](#merging-a-release)) |
| `make release-merge` | Merges the open release PR, after the same check ([Merging a release](#merging-a-release)) |
| `make ci` | `test-ci`, `lint`, `test`, `release-check`, `release-config-check`, `api-check`, `compile-memory`, the SDK's release and registry checks, `quarry-example-check`, `quarry-sqlc-generate-check`, `docs-check` and `vulncheck`. With both database servers up it covers what CI runs but `test-quarry-cockroach`, `test-quarry-cross-server` and PostgreSQL 17 |

| Make variable | Default | Description |
|---|---|---|
| `PACKAGES` | `all` | The packages the `test-*` and `lint` targets cover: `all`, or space-separated import paths, as CI passes the packages a change reaches. `make test-quarry-unit PACKAGES='github.com/ashtonian/quarry github.com/ashtonian/quarry/filter'` tests those two packages; each target takes its own modules' paths, and one with none runs nothing |
| `UNIT_TEST_COUNT` | empty | `go test`'s count flag for the unit targets: `test-quarry-unit`, `test-quarry-race` and `test-quarry-race-all`. Empty: a package replays its last passing result, shown `(cached)`, while its test binary and what its tests read are unchanged ([test cache](#test-cache)). `-count=1` reruns every test, as the nightly run does. Every other target passes `-count=1` itself |
| `MODARCHIVE` | `github.com/ashtonian/ci/modarchive@v0.2.1` | The [modarchive](https://github.com/ashtonian/ci/tree/main/modarchive) release the module archive checks run, as `module@version`; make exports it to their scripts, which refuse to run without it. It versions each module by `.release-please-manifest.json` |
| `DOCCHECK` | `github.com/ashtonian/ci/doccheck@v0.2.0` | The [doccheck](https://github.com/ashtonian/ci/tree/main/doccheck) release `make docs-check` runs, as `module@version` |
| `APIDIFF` | `golang.org/x/exp/cmd/apidiff@v0.0.0-20261221221335-b60be12c2001` | The [apidiff](https://pkg.go.dev/golang.org/x/exp/cmd/apidiff) `make api-check` runs, as `module@version`; `golang.org/x/exp` tags no release, so the version is a commit's pseudo-version. make exports it to the check |
| `COMPILE_MEMORY_LIMIT_MIB` | `2048` | The most resident memory, in MiB, one compile or link may take under `make compile-memory` ([Compile memory](#compile-memory)) |
| `SQLC` | `go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1` | The sqlc release the generate targets run |
| `LINT_ALL` | empty | Empty: golangci-lint in `make lint` reports only the issues on lines changed since the merge base with `origin/main`. `1`: every issue. The examples are held to every issue either way |
| `LINT_TOOLCHAIN` | `$(CURDIR)/tools/lint-toolchain` | The launcher that verifies the pinned lint release and composes the lint configuration |
| `RELEASE_CHECKS` | every module's release check | The checks `make release-check` runs |
| `RELEASE_TOOLS` | `~/.cache/go-ci-actions` | The checkout of [go-ci-actions](https://github.com/ashtonian/go-ci-actions) the release targets run, at the commit `release-please.yml` pins. `make release-tools` fetches that one commit and installs its locked dependencies, so the directory holds one revision |
| `RELEASE_MERGE_DRY_RUN` | empty | Empty: `make release-merge` stages the merge of the release PR its check passes and lands it once CI passes on it. `1`: it prints the `git commit-tree` and `git push` commands instead, and what CI shows on a merge already staged |

Every package builds with the race detector, modernc's SQLite included, though instrumenting it makes the SQLite-backed suites about five times slower: a package built without it leaves the linker uninstrumented copies of the generic code all packages share, `sync.Map`'s among them, and the detector then reports a correct publish through any `sync.Map` in the binary as a race ([golang/go#83598](https://github.com/golang/go/issues/83598)). Quarry's one goroutine of its own is the catalog check's read, whose tests carry the `concurrency` tag; another test that starts a read waits for it as one caller does, so it can fail under race only for a race in the read, which the tagged tests exercise. A unit test file that starts goroutines or calls `t.Parallel` carries the tag; `tools/test_ci_quarry_race.py` fails when one does not.

Public modules contain source, tests, licenses and user documentation; project plans, reviews and audits stay outside the repository. The module archive checks refuse an archive that would publish one.

### Test cache

`go test` replays a package's last passing result, shown `(cached)`, when its test binary and its tests' inputs are unchanged. The binary's key covers the package, every package it links across the workspace, the build flags and tags (`-race` included) and the toolchain. The inputs are what the test process itself read: the environment variables it looked up, and the files and directories it opened or stat'ed inside its module, keyed by path, size and modification time (a directory by every entry's name and stat). Nothing else is seen: not files outside the module, not what a subprocess such as `go list` or `git` reads, not the network, a database or the clock.

The unit targets take `UNIT_TEST_COUNT` and replay; every other `go test` passes `-count=1`: the integration targets (servers, PostgreSQL, CockroachDB), `test-quarry-client` (the corpora in `testdata`, outside its modules), the release checks (archives and the dependency versions their `go.mod` requires), and the example checks. `tools/test_ci_test_cache.py` fails when a `go test` in the Makefile passes neither, when a release check or a workflow step's `go test` omits `-count=1`, and when the nightly run would not rerun the unit targets.

A unit test therefore depends only on what it reads itself, inside its module. A test that needs more reads those inputs in-process or moves to an integration target. Quarry's type-text check is the example: it type-checks every package `go list ./...` finds, so it walks the module's directories itself (`readModuleTree`), and a package added where no test imports it reruns the check instead of replaying its last pass. `TestTransportFreePackages_ImportNoNetHTTP` links every package it lists for `go list -deps`, so a change to what they import changes the test binary.

Across checkouts the key matches because CI's setup step (go-ci-actions, `test-input-mtimes: content`) gives every tracked file an mtime derived from its bytes and every directory holding one a fixed mtime. Without it, each checkout stamps files with the checkout time, and a test that reads a file misses; it never replays a stale result. The self-hosted runners keep results in a shared remote build cache, where a pull request reads `main`'s results and writes its own; the macOS job keeps them in the GitHub cache. A local working tree replays from the local `GOCACHE`.

| Symptom | Cause | Fix |
|---|---|---|
| A `(cached)` pass you suspect is stale | The test reads something the key does not cover | Rerun: `make <target> UNIT_TEST_COUNT=-count=1`. If it now fails, move what the test reads inside its module and the test process, or the test to an integration target |
| A package reruns on every run | Its tests read a file written during the run, or one newer than two seconds (untracked files keep their times), or an environment variable that differs per run. `t.TempDir` reads `GOTMPDIR`, so a wrapper that sets a fresh `GOTMPDIR` per run defeats replay for every test that uses it | Read the fixture from the tracked tree; leave `GOTMPDIR` unset or fixed; `GODEBUG=gocachetest=1 go test …` prints why each result missed |
| `go clean -testcache` in a job did not rerun a package | `go clean -testcache` expires results older than its stamp by the time the cache reports for each; the remote cache reports when it copied the result into the job | Pass `UNIT_TEST_COUNT=-count=1` |

## Continuous integration

`ci.yml` runs on pull requests, on dispatch, for every push to `main`, where the `release-please` workflow calls it once the push's releases are tagged ([CI on main](#ci-on-main)), and for a push to a `release-merge/<number>` branch, where `make release-merge` stages a release's merge commit ([Merging a release](#merging-a-release)). `release-notes.yml` checks a pull request's commit messages ([Commits](#commits)), `release-pr.yml` keeps the release pull request current, `nightly.yml` runs everything once a day, and `go-next.yml` runs the Go jobs on [Go's next release candidate](#gos-next-release) while there is one. `artifacts.yml`, on dispatch alone, stores and reads back an artifact from a runner, which checks the artifact storage by itself.

GitHub Actions runs workflows here only for the repository owner: the repository's Actions policy refuses a run anyone else starts, and every workflow's jobs check the actor, themselves or through a job they need. Such a run ends in `startup_failure` with `Actor is not allowed to trigger Actions workflows`. A pull request a bot opens, such as Dependabot's or the release PR, therefore runs nothing by itself. The owner runs a Dependabot pull request's checks by pushing to it ([Dependency updates](#dependency-updates)), and `make release-merge` runs CI on the release PR's merge commit by pushing it to a staging branch ([Merging a release](#merging-a-release)). A dispatched run's checks never count toward a pull request's required check: GitHub counts only the checks of runs certain events start, such as `pull_request` and `push`, and `workflow_dispatch` is not one of them. A workflow that adds an event adds it to the policy first, or its runs end in `startup_failure` with `Event '<event>' is not allowed to trigger Actions workflows`.

CI runs what a change reaches. The change-scope job runs go-ci-actions' [`scope`](https://github.com/ashtonian/go-ci-actions), configured in `ci.yml`. A pull request is measured from the base its merge commit merges into, and a push from the newest `release-please` run on `main` whose `ci` job passed (`history-jobs: ci`: every job it shows succeeded or was skipped, and one succeeded), so a failed, cancelled or superseded CI leaves no change unvalidated while a publication that fails behind a green CI keeps its commit a base. The scope selects:

- **The packages a change reaches**: each package holding a changed file (its directory, its `testdata` tree, or an embedded file), and every workspace package whose build or tests depend on one. A file a test reads from outside its package, such as a corpus in `testdata`, is declared in the scope's `go-owners`; `tools/test_ci_release_checks.py` fails when a test reads a tracked file outside its directory that `go-owners` does not name. The test and lint targets cover only the reached packages (`PACKAGES`).
- **The jobs whose packages or paths the change reaches**, below.
- **The release checks of the module trees it touches**, through `tools/ci_release_checks.py`. The modules job runs only when one is selected.

`go-ignore` lists what no workspace Go code reads: this file, the changelogs, the release configuration, the lint toolchain's inputs, `tools/`, the SDK and the examples, whose own jobs read them. A module manifest, `go.work` or any other file no package owns reaches every package. Workflows, the Makefile and the CI scripts run every job, as do a dispatch, a staged release merge, whose branch has no green run to measure from, the `full-ci` label on a pull request (it applies from the next push or run) and a change the scope cannot measure. When a job you expected is skipped, or ran unexpectedly, read the scope step's log: each job's line names the file or package that selected it, and `reason` and `go-reason` say what the change was measured from and why the Go scope widened.

| Job | Runs on a change to | Does |
|---|---|---|
| `scope` | anything | The self-tests (`make test-ci`), the runner labels, the [private references](#private-references) check and the change scope |
| `test` | any package | `make test-quarry-unit`, `make test-quarry-race` and `make test-quarry-client` on the newest Go 1.27 patch; nightly, `make test-quarry-race-all` in place of the first two |
| `test-darwin` | any package | The unit, SQLite integration and client tests on macOS, since modernc's SQLite is generated per platform. The repository variable `MACOS_CI=off` leaves the job out; `make test-quarry-unit test-quarry-integration test-quarry-client` on a Mac covers it then |
| `quarry-postgres` | any package but the CockroachDB provider's and the client modules' | `make test-quarry-integration` beside PostgreSQL 17 and 18, each with both PgBouncer modes |
| `quarry-cockroach` | a package the CockroachDB provider depends on | `make test-quarry-cockroach` on the node `make quarry-cockroach-up` starts |
| `quarry-example` | either example, or any file of quarry's they build against | `make quarry-example-check` and `make test-quarry-cross-server`, with both servers up |
| `quarry-sqlc` | the sqlc example's `sqlc.yaml`, SQL or generated code | `make quarry-sqlc-generate-check` |
| `quarry-sdk` | the SDK, the corpora or the SDK's check scripts | The SDK's checks on its Node.js floor, then its runtime tests and packed consumer on the newest LTS |
| `modules` | a module's tree, documentation or the release configuration | `make docs-check`, the module archive checks of the modules touched, `make api-check` when a published module's Go source or requirements change, `make compile-memory` when the run is of every job, and go-ci-actions' `check-config` (`make release-config-check`) |
| `lint` | any package, or the lint configuration | `make lint` on Go 1.27.0, the declared floor, so vet is also the floor's build check |
| `quarry-benchmarks` | nightly | `tools/bench-quarry.sh`; the artifact `quarry-benchmarks-<commit>` holds each package's `benchmarks.txt`, `cpu.pprof` and `allocs.pprof` |
| `vulncheck` | nightly | `make vulncheck`, whether main moved or not, since a vulnerability is published against code that has not changed |
| `accepted` | every pull request, dispatch and staged release merge | `Preserve complete validation coverage`, the required check: it fails unless the scope passed and no other job failed or was cancelled, and records the run for the merge. A job the scope left out counts as passed, and so does `test-darwin` under `MACOS_CI=off` |

`accepted` runs whatever the other jobs did, because GitHub counts a required check whose job was skipped as passed. `tools/test_ci_job_gates.py` evaluates every job's `if` as Actions does and lists each job that runs after one that failed or was skipped, with the results it runs after.

A merge onto `main` reuses the passing jobs of the run that checked it (go-ci-actions' `acceptance`). `accepted` records a receipt naming the run, the commit it checked out, the workflow and a digest of the repository variables. The push uses one only on its first attempt, and only when that run's newest attempt passed within seven days: for a release, the run of its staged push, on the very commit `main` takes; otherwise the pull request's run, on GitHub's merge of the head into the push's base with the push's tree, or a dispatched run on the head itself. It then skips each selected job GitHub shows passed there on a selection that covers the push's; a staged or dispatched run's jobs cover it whole. When another merge landed first, so the pull request's run checked the head merged into an older `main`, the scope rebuilds that merge and a job is reused only when what differs between the two trees reaches none of the packages or release checks the push needs of it. Anything else, including a squash or rebase merge, a direct push or a rerun, runs the push's scoped jobs.

A newer run of the same pull request cancels the older one. A run on `main` is never cancelled once it has started, since the next push is measured from the last green one.

The nightly runs every suite and release check at full scope, every unit test rerun rather than replayed and every quarry unit test under the race detector. It is the [test cache](#test-cache)'s backstop. A scheduled run selects nothing when the last green one was on the same commit; `gh workflow run nightly.yml -R ashtonian/quarry` always runs everything. Its failure is a regression that scoping or the targeted race run let through, or a new toolchain release breaking a floating Go or Node.js version: reproduce it with the failing step's make target and fix it on a branch. A `govulncheck` failure names the advisory and the call path to it. The fix is the module bump its "Fixed in" line gives; a standard-library advisory clears once the Go release that fixes it is out. GitHub turns off a public repository's schedules after 60 days without activity; turn the workflow back on from the Actions tab.

### Go's next release

`go-next.yml` runs `ci.yml` once a day on the newest release candidate of Go's next release, while go.dev lists one (`tools/ci_go_next.py`); from a release until the next one's first candidate it runs nothing. Every Go job runs on the candidate in place of the release the job names. Four jobs are left out: `lint`, whose Go and tools are pinned; `quarry-sdk`, which runs no Go; the nightly's `quarry-benchmarks` and `vulncheck`; and `accepted`, since a merge reuses no job that ran on another Go. A scheduled run selects nothing when the last green one was on the same commit, so a later candidate is checked once `main` moves; `gh workflow run go-next.yml -R ashtonian/quarry` always runs everything.

Its failure is something the candidate changed: a check `go vet` gained, a change to the compiler or the standard library that a test depends on, or a pinned tool that cannot read what the candidate writes. The jobs on the stable release fail the same way the day that release is out, so fix it before then. Reproduce it with `GOTOOLCHAIN=<candidate> make <target>`, the failing step's target on the candidate as go.dev names it (`go1.28rc1`), and check the fix's branch with `gh workflow run ci.yml -R ashtonian/quarry --ref <branch> -f go-version=<candidate>`, which runs the same jobs and records nothing for a merge. A defect in a dependency is fixed there, and the job stays red until quarry requires the fixed release.

Every `ci.yml` run sets `GOPRIVATE` to `github.com/ashtonian/quarry`, so its jobs fetch quarry's own modules straight from their tags on GitHub, with `git` over anonymous HTTPS. A version requested before its tag existed stays not found in proxy.golang.org and sum.golang.org until their negative cache expires, and a push can require versions tagged moments before. `go.sum` and `go.work.sum` still hold their checksums, and every other module goes through the proxy and the checksum database. The release checks set `GOPRIVATE` empty and serve the candidates they build from a file proxy.

### Repository settings

On a new repository, set the Actions policy, the fork approval and the action pinning before attaching a runner. The repository is public, and an attached runner takes whatever job the settings of that moment let through. Create the `npm` environment before the first push that brings the workflows to `main`.

| Setting | Value | Without it |
|---|---|---|
| Runners labelled `arc-quarry` | Linux amd64 with Docker, Go's build cache and the artifact storage | Every job but `test-darwin` and `publish` waits for a runner. `.github/actionlint.yaml` lists the label: a job on one neither listed there nor hosted by GitHub fails `make lint` with `label "…" is unknown` |
| Secret `CI_ARTIFACT_ENDPOINT` | The artifact storage's origin | `accepted`, the benchmarks and the SDK's retained package fail to store their artifacts |
| Secret `PRIVATE_REFERENCE_PATTERNS` | The patterns ([Private references](#private-references)) | `scope` fails, and every job after it is skipped |
| Secret `RELEASE_PLEASE_TOKEN`, variable `RELEASE_PLEASE_AUTHOR` | Optional ([Merging a release](#merging-a-release)) | release-please uses the job's `GITHUB_TOKEN`, as `github-actions[bot]` |
| Variable `MACOS_CI` | `off` leaves `test-darwin` out | `test-darwin` runs |
| Actions policy | Only the owner as an actor; events `push`, `pull_request`, `workflow_dispatch`, `schedule`, `workflow_call` and `workflow_run` | Anyone's pull request starts a workflow on the self-hosted runners. Without `workflow_run` in it, every `release-pr` run ends in `startup_failure` and the release PR stays as it was last built |
| Fork pull request approval | "Require approval for all external contributors" (Settings → Actions → General) | GitHub asks for approval only on a first contribution by default, so the Actions policy alone keeps a returning contributor's workflow changes off the self-hosted runners |
| Action pinning | "Require actions to be pinned to a full-length commit SHA" (Settings → Actions → General) | A workflow can name an action by a tag or branch, which its owner can move to other code |
| Actions permissions | Actions may create pull requests | `release-pr` fails to open the release PR with `GITHUB_TOKEN` |
| Merge settings | Merge commits, titled by the pull request's title, with an empty message | A merge's subject is not the conventional summary its release note comes from ([Commits](#commits)) |
| Ruleset on `main` | Requires `Preserve complete validation coverage`, with no bypass actors | A pull request whose jobs failed can merge. A bypass lets any push land on `main` unchecked; `make release-merge` needs none, since CI checks its merge commit on the staging branch first |
| Private vulnerability reporting | Enabled (Settings → Advanced Security) | The link in [SECURITY.md](SECURITY.md) takes no report, and a reporter has only public issues |
| Environment `npm` | Deployment branches and tags limited to the branch `main` and the tag pattern `v*`; no required reviewers and no wait timer | The first `publish` job creates it with no rules, and npm then accepts a `publish` job run from any branch. A reviewer or a timer holds the push's run open, and the release PR is neither rebuilt nor merged until it finishes |
| npm trusted publisher | [Quarry SDK publication](#quarry-sdk-publication) | `publish` fails to authenticate |

### Dependency updates

Dependabot (`.github/dependabot.yml`) opens one grouped pull request a week per ecosystem, for releases at least seven days old:

| Ecosystem | Directories | Commit prefix |
|---|---|---|
| Go modules | Every module in the repository, the examples included. quarry's own modules are left out: a release raises them together | `chore(deps)` |
| npm | The TypeScript SDK. A `package.json` range is raised, never widened | `chore(deps)`, or `chore(deps-dev)` for development dependencies |
| GitHub Actions | The workflows, and the composite action under `.github/actions`. The owner's own actions skip the cooldown | `ci` |

The configuration names every directory, and `tools/test_ci_dependabot.py` derives each list from the tracked tree: it fails when a module, pnpm project or composite action is missing, or when a listed directory holds none.

Dependabot does not update the database images, which the Makefile and `ci.yml` pin by digest. To move one, read its tag's current digest from the registry, write it wherever the image is named, and run CI; `make test-ci` fails when two places name the same image at different digests.

```bash
docker buildx imagetools inspect postgis/postgis:18-3.6 --format '{{.Manifest.Digest}}'
```

A Dependabot pull request runs nothing by itself: the Actions policy refuses every run Dependabot starts. That is deliberate: CI runs on self-hosted runners with the repository's secrets, and a dependency update is code from outside the repository. The owner's push to its branch is what runs CI, since `ci.yml` and `release-notes.yml` admit a pull request Dependabot opened once the owner is the actor. A dispatched run on the branch is no substitute: its checks can pass on the head commit while the pull request stays blocked. For each one:

1. Review the diff: the requirement and lockfile or `go.sum` changes, and the linked release notes. A new dependency, or a module path that changed, needs more care than a version bump.
2. Merge `main` into the branch with a signed merge commit and push it. The push runs CI and the commit check on the pull request, as on any of the owner's.

   ```bash
   gh pr checkout <number> -R ashtonian/quarry
   git fetch origin main
   git merge -S --no-edit origin/main
   git push
   ```

   When the branch already contains `main`, the merge makes no commit and there is nothing to push: wait for `main` to move, or push an empty signed commit, `git commit --allow-empty -S -m "chore: run CI on the dependency update"`.
3. Once `Preserve complete validation coverage` passes, merge with a signed merge commit: `gh pr merge <number> --merge --subject "<title> (#<number>)" --body ""`. The push reuses the pull request run's passing jobs unless `main` has moved since that run ([Continuous integration](#continuous-integration)). Dependabot's `chore(deps): …` releases nothing.

Dependabot stops rebasing a pull request once someone else has pushed to it, so keeping the branch current is the owner's from then on. A push of Dependabot's, such as the one `@dependabot recreate` makes, runs nothing: repeat step 2. An update to go-ci-actions moves every pin of one of its actions together; the release targets then fetch the release tools at the new pin.

### Lint

`make lint` and CI use the native lint release pinned by version and manifest SHA-256 in `.lint-toolchain.lock.json`. The release includes stmtlint, ruleguard and the shared configuration. Repository options live in `.lint-overlay.json`; inspect the composed policy with `tools/lint-toolchain effective-config`. The lint and `quarry-example` jobs install it with the `ashtonian/golangci-lint` action pinned to the same release's tagged commit, so an upgrade changes the lock and both pins together; `tools/test_ci_release_checks.py` fails while the pins differ from one another or name another release than the lock. Dependabot leaves that action alone: it cannot read a `toolchain-v*` tag as a version and would pin the action's default branch.

golangci-lint reports findings introduced since the merge base with `origin/main`, which needs main's history: CI fetches it, and a local clone needs `origin/main` up to date. `make lint LINT_ALL=1` includes existing findings. The filter conformance package keeps its assignable `Now` clock and memoizes its two 100,000-operand test corpora; the overlay exempts those three declarations from `gochecknoglobals`.

The examples have no baseline: `make quarry-example-check` holds each to every issue. To reproduce or fix one of their findings, run the launcher from the example's directory outside the workspace: `GOWORK=off GOTOOLCHAIN=go1.27.4 <repository>/tools/lint-toolchain run --new-from-merge-base= ./...`, adding `--build-tags=unit,integration` for the server example, `--build-tags=integration` for the sqlc example, and `--fix` to apply stmtlint's rewrites. Read each rewrite before keeping it: `--fix` names a value it extracts after the call that made it (`getenv`, `uString`), so rename it to say what the value is.

Staticcheck and golangci-lint run on Go 1.27.4 whatever toolchain vets: earlier 1.27 releases misorder generic methods in export data, and staticcheck's facts about methods are then misattributed ([golang/go#82106](https://github.com/golang/go/issues/82106)). actionlint's shellcheck and pyflakes passes are off, so the result does not depend on what a host installed.

A Go file in `tools/` is a program a check runs by its path (`go run tools/ci_api_surface.go`), in whatever module the check stands in. It starts with `//go:build ignore`, so it is part of no package and no module's pattern reaches it; `make lint` hands each to `go vet`, `go fix -diff`, staticcheck and golangci-lint by its path. `tools/test_ci_release_checks.py` fails on a Go file there without that line, and CI's lint job runs when one changes.

### gofmt and go fix

`make lint` fails on any tracked Go file `gofmt -l` lists, and on any rewrite `go fix -diff` proposes for the packages and tags it vets. Unlike golangci-lint's baseline, both judge all code, not only changed lines. Both tools come from Go 1.27.4, so a newer toolchain's fixers reach the code only when the Makefile's `GOFIX` moves to it.

`GOFIX` turns off three fixers:

| Fixer | Why it is off |
|---|---|
| `embedlit` | It flattens composite literals of embedded structs; the tests of promoted fields spell the embedding out on purpose |
| `omitzero` | It deletes `omitempty` from struct-typed fields, where only `encoding/json` ignores it. The patch decoding reads it, and its tests declare it on struct fields to pin that |
| `stditerators` | It turns `reflect.Value.Field` walks into `reflect.Value.Fields`, which also builds each field's `StructField`: about ten times the cost of the walk it replaces |

| Failure | Cause | Fix |
|---|---|---|
| `gofmt: run make fix` and a list of files | Those files are not gofmt-formatted | `make fix`, or `gofmt -w` the files |
| `make lint` stops on gofmt's `<file>:<line>:<col>: expected …` | gofmt cannot parse a tracked Go file, including one no build tag compiles | Fix the syntax; a deliberately malformed fixture belongs in a file without the `.go` extension |
| `make lint` prints a diff and fails after `go vet` | A `go fix` fixer has a rewrite for that code | `make fix`, review the result, commit it |
| A fixer's rewrite is wrong for the code | The fixer does not know a constraint the code has | Restructure the code so it states the constraint (in place of a loop `slices.Contains` would replace, `slices.ContainsFunc` compares a `[]byte` without copying it), or turn the fixer off in `GOFIX` and add it to the table above |

### Compile memory

`make compile-memory` builds the test binary of every package of the published modules under both build tags, each package compiled afresh, with `tools/ci_compile_memory.py` as the build's `-toolexec`: it runs each tool the go command starts and records the tool's peak resident memory. It prints the ten largest and fails when one takes more than `COMPILE_MEMORY_LIMIT_MIB`, 2048 MiB by default. It keeps nothing: the measurements live in a temporary directory for the length of the run.

The bound exists because a compile's memory follows what a package instantiates of quarry's generic API, not its size. The compiler writes a generic function once for each shape of type argument and a method of a generic type twice: 154 functions for each row type a package binds and serves routes for (`TestStencilsPerRowType` holds the count, and [generic code](#generic-code) the rules that keep it there). That costs the compile about 10 MiB for a row type of four fields, more for a larger one: a package that binds and serves 80 of them compiles in about 800 MiB. A catalog written by hand with one handle of every type adds 13 MiB for its row type, and an SDK's client of a resource costs about 5 MiB. A package declaring several hundred row types takes several GiB, and the go command compiles as many packages at once as the host has CPUs, so a build can hold that many of the largest at once. So tests that declare many row types are spread over packages: the database corpus is a package for each topic under `internal/corpus`, and the root package's black-box tests a package for each under `internal/apitest`.

CI's `modules` job runs the check when the run is of [every job](#continuous-integration): the nightly, and whatever else the change scope runs whole, such as a change to the workflows, the Makefile or the CI scripts. A change to the source alone does not select it. The forced build takes about five minutes of a runner, one more row type moves a compile's peak a little, and the bound leaves room, so a package that passes the bound fails the next nightly, not its pull request. `make ci` runs the check; run `make compile-memory` before a pull request that adds row types to a package near the bound.

| Failure | Cause | Fix |
|---|---|---|
| `compile <package>` over the limit | The package declares resources of too many row types | Move one topic's cases, with the row types only they use, into a package of their own. In the corpus that is a package beside the others exporting `Cases`, added to `allCases` in `internal/corpus/cases.go`; what two packages share goes in `internal/corpus/kit` |
| `compile <package>_test` over the limit | The package's external tests do | Move one topic's tests into a package of their own, as the packages of `internal/apitest` are; what two share goes in `internal/apitest/fixture` |
| `link <name>.test` over the limit | The test binary links every package its tests import, each resource's functions among them | Move the tests that import part of those packages into a test package of their own, so that each binary links a part |
| `the build compiled nothing under the wrapper` | The go command ran no compile through `-toolexec` | Read the build's output above it; a go release that changes `-a` or `-toolexec` needs the tool changed |

### Generic code

A row type is a type argument to most of quarry's API, so what a generic declaration compiles to is paid again by every row type an application has. These rules keep that cost down, and keep it from being paid for at run time.

What the compiler does, as the probes of `TestStencilsPerRowType` measure it:

- **A generic type's whole method set is compiled for each set of type arguments**, in every package that names the instantiation, whether a method is called or not: two functions for a method with a pointer receiver, four for one with a value receiver.
- **Embedding instantiates.** A generic type that embeds another instantiates the embedded type as well and compiles its methods a second time as its own, and a type that is not generic gives a generic type that embeds it a wrapper per promoted method.
- **A generic function is compiled only where it is called**, and so is a generic method, one with type parameters of its own (`Client.ListInto[U]`).
- **Each compiled function costs the compiler about 50 KB of peak memory**, from 35 KB for a handle's method to 60 KB for a resource's, which is what [`make compile-memory`](#compile-memory) bounds.

The rules:

1. **A method belongs on a generic type only when its signature names the type parameter.** The rest belong to a type that is not generic, which the generic type holds and one accessor returns: `Resource.Table`, `Definition.Declaration`, `Client.Collection`, `ListParams.Untyped`. `Table`'s methods compile once; the same methods on `Resource[T]` would compile for every row type.
2. **A method that names the type parameter is a shell.** It converts between `T` and what the untyped code takes, and calls it: `Query[T]`'s refining methods copy a `queryExpr` and call a function on it, and `Client[T, C, P]`'s call `Collection`'s. The work is written once, in the code of no row type.
3. **Receivers are pointers.** A value receiver doubles a method's functions. Use one only where the language asks for it: a `MarshalJSON` of a type that is held by value, which `encoding/json` calls on a value it cannot address, and a method called on a map's element (`Partial.Has`).
4. **A generic type embeds nothing that has methods.** A type that extends another declares every method it has, and a test holds the two to each other: the handle types of `quarry/client` embed none of the types they extend (`TestHandles_ExtendTheirBases`), and `Resource[T]` holds its `Table` in a field.
5. **What only some row types need is a function.** `quarry.Matching`, `quarry.ExpandedRows`, `filter.SetInclude` and `Client.ListInto` cost the row types that call them and no others; as methods they would cost every row type.
6. **A value that differs between row types in nothing but its type is a defined type over an untyped one**: `type Cond[T any] Filter`, `type Order[T any] Ordering`. The conversion is free in both directions, so the functions of no row type build the value (`client.Compare`, `client.AllOf`) and the row type is named once, where it is converted.
7. **Generated code names no generic type that has a method set.** A catalog `quarrygen` writes declares field types of its own, which are not generic, and builds through the functions of rule 6 (`TestGeneratedCatalog`). An application with many row types generates its catalogs; a catalog written by hand pays for each handle type it uses.
8. **A wrapper of the row type is a second row type.** `Row[Partial[T]]` and `Page[Partial[T]]` are instantiations of their own beside `Row[T]` and `Page[T]`, so each row type pays twice for a method on a type that wraps a row: `filter.Page` has none, and `Row` and `Partial` have what their encoding needs and `Partial`'s `Has` and `Fields`.
9. **Run time comes first.** A compile saving is never paid for with an allocation or an indirect call on a request's path. A shell that must not allocate stays small enough for the compiler to inline, which `go build -gcflags=-m` shows, and a test holds it: `TestQuery_RefiningAllocatesNoQuery`, `TestHandles_BuiltInPlaceAreNotAllocated`, and the allocation budgets of `TestWorkload`.
10. **The root does not reuse an engine struct's name** for a type that is not that struct's counterpart: `TestSurface_DeclaresWhatACallerReads` holds a root struct to the engine's of the same name.

`TestStencilsPerRowType` holds the result. Each bound is the count itself on Go 1.27, which CI's unit tests run on, so a change that adds a method to a generic type fails it, and raises the bound in the same commit when the method is worth its cost to every row type:

| What one more row type adds | Probe | Functions |
|---|---|---|
| A resource bound and served | `internal/stencilprobe` | 154 |
| A catalog written by hand, one handle of every type | `internal/stencilprobe/handles` | 359 |
| An SDK's client of a resource | `client/quarryclient/internal/stencilprobe` | 74 |

When a count rises, the test logs the functions compiled for the probe's two row types; the methods that appear once for each are what the change added. Go 1.28's compiler reuses an instantiation a package the probe imports already compiled, so it counts fewer than each bound and the test passes there with room.

## Releases

quarry's seven modules and the TypeScript SDK release together at one version. quarry itself is tagged `vX.Y.Z`; every module below the root is tagged with its directory as the prefix, as Go expects: `quarrypgx/vX.Y.Z`, `client/quarryclient/vX.Y.Z`. Versions follow [semantic versioning](https://semver.org); while the modules are at `v0`, a minor version may change their API. Each module's `CHANGELOG.md` lists what changed.

[release-please](https://github.com/googleapis/release-please) cuts the releases from [Conventional Commits](https://www.conventionalcommits.org) on main. It keeps one release pull request, which raises every version the release moves; merging it tags the modules, writes their changelogs, publishes a GitHub release per module and, through the SDK's publication, the npm package. `feat` raises the minor version and `fix` the patch; a breaking change (`feat(quarrypgx)!: …`) raises the minor version while the modules are at `v0`. The workflows run release-please through go-ci-actions' `release-please` action, whose [guide](https://github.com/ashtonian/go-ci-actions/blob/main/docs/release-please.md) is the reference for how it reads history, every check it makes and every error it prints. The stock `release-please-action` cannot load its plugins and refuses this configuration.

### Compatibility

`make api-check` compares the API of every module an application can import with the module's last release. Those are the modules `.release-please-manifest.json` lists outside an `internal` directory. The last release is the highest release tag `HEAD` holds for the module, at a major version its module path can carry. The module is compared in the release's tree and in the working tree, each in its own workspace: a provider is compared as built on the quarry it released with and on the quarry of the change.

- **At `v0`** a module promises no compatibility. The check lists its incompatible changes and passes: the list is what the next release breaks, which the commits that make those changes mark as breaking ([Commits](#commits)).
- **From `v1`** the check fails on any incompatible change. Go gives a module one import path per major version, so the change is restored, or released as a new major version at a `/vN` module path.

The comparison is [apidiff](https://pkg.go.dev/golang.org/x/exp/cmd/apidiff)'s, at the commit the Makefile pins (`APIDIFF`), of two sets of packages:

- **Each package of the module an application can import**, one at a time: not a package under an `internal` directory, a command, or a package of a module nested in the module's directory. A package the working tree no longer has is an incompatible change.
- **Each internal package with a type those packages export**, for the changes to those types alone. An application cannot import `internal/engine`, but it holds the package's types: `quarry.Target` is an alias of one. apidiff compares a type of another package by its name, so on its own it passes a change to such a type. `tools/ci_api_surface.go` lists the types the release's packages reach through an alias, a signature, a field, an embedded type, a method, a type argument or a type parameter's constraint, a type with no exported name among them. It stops at a type of a module outside this repository, which is that module's API.

It reads declarations only. A change of behaviour, of an error's text, of the SQL a builder renders, of the HTTP contract or of the TypeScript SDK passes it. A type's identity is its package and name, so moving a type the API exports from one internal package to another is an incompatible change to the check.

The check exits 1 when a module breaks the rule above and 2 when it cannot compare:

- **`the checkout is shallow`**: the clone has no history to find the release tags in. CI's `modules` job checks out with `fetch-depth: 0`.
- **`no release tag is reachable from HEAD`**: the clone has no tags, though the manifest records releases. Run `git fetch --tags origin`.
- **`this check no longer reads its tools' output`**: apidiff exits 0 whatever it finds, so before comparing a module the check compares two trees of a module of its own, and requires exactly the changes between them: a removed package, function and internal package, and a change to each internal type the first tree exports, with none to a type of a module it requires. The message lists what it found beside what it expected. A pin of apidiff, or a Go release, whose output reads otherwise fails here; fix `tools/ci_api_check.py` with it.

A clone whose tags are older than the manifest compares with an older release than the last, and the check says so in a line naming both versions. That line is expected on the release pull request, whose manifest names the release it makes; anywhere else, fetch the tags and run it again.

### Commits

Land a pull request as a signed merge commit with main as its first parent, titled as the conventional summary of the whole change: `gh pr merge N --merge --subject "<title> (#N)" --body ""`, which the repository's merge settings default to. Release notes come from main's first-parent history, so each pull request is one entry, its merge's subject. Put `!` in it when the change breaks anything.

The conventional commits on the branch decide what the merge releases: the highest type among them, `BREAKING CHANGE` notes, `Release-As` and closed issues, counted per module by the files each commit touched. Mark the breaking branch commit itself (`feat(client)!: …` or a `BREAKING CHANGE:` footer). Because the modules are linked, a release of one is a release of all; a module with no change of its own gets a changelog section that says so.

release-please drops a commit its parser cannot read, and with it the commit's type, notes and closed issues, and nothing fails. So every commit a pull request brings follows two rules:

- The subject is a conventional header (`type: description`, with an optional `(scope)` and `!`), and no body line starts with a word running straight into `(` with a second `(` or a line break before its `)`, such as `parse_decimal(CAST('10.50' AS BLOB))`: it reads as a footer and can fail the parser.
- A commit carries at most one `BREAKING CHANGE` footer or paragraph, since release-please keeps only the last. State every break in one.

The `release notes` workflow checks both on every pull request, and again when its description changes, naming each commit whose type, notes or references would be lost. A `BEGIN_COMMIT_OVERRIDE … END_COMMIT_OVERRIDE` block in the description replaces each of the pull request's commits, follows the same rules, and is the fix once the commits cannot be reworded. Run the check before pushing, after `make release-tools`:

```bash
node ~/.cache/go-ci-actions/release-please/check-commits.mjs --base origin/main
```

### Release configuration

`release-please-config.json` lists every module under `packages`, keyed by its directory, and `.release-please-manifest.json` holds their released versions. `linked-versions` releases the seven together. A release writes the version into each place that names it: the modules' requirements on one another, the `replace` pins in `go.work`, the version constants in the providers, the examples' requirements and the SDK's `package.json`. Each such line carries an `x-release-please-version` marker, or sits between `x-release-please-start-version` and `x-release-please-end`, and its file is an `extra-files` entry. `make release-config-check` simulates a release and fails on a pin of quarry's version no release would move, an entry that holds no version, group members at different versions, and a configuration that would open more than one release PR. CI runs it whenever one of those files changes.

`bootstrap-sha` is the last commit whose changes 0.33.0 holds. release-please reads no further back than it while a module has no GitHub release, so the first release's notes hold what came after 0.33.0 and not the whole history. Once every module has a release, their own release commits are the boundaries and the setting does nothing.

`make-latest` marks quarry's own release, the root module's `vX.Y.Z`, as the repository's latest GitHub release. A release publishes the seven modules' releases in the same second, and GitHub would otherwise mark whichever came last.

To see the release pull request the current main would produce, after `make release-tools`:

```bash
GITHUB_TOKEN="$(gh auth token)" node ~/.cache/go-ci-actions/release-please/run.mjs --repo ashtonian/quarry --dry-run
```

When editing a release PR's description, preserve the standalone `---` lines around the component `<details>` blocks: release-please reads the versions to publish from them after the merge. To correct a released changelog, edit its section in a `docs` commit, which releases nothing, and the GitHub release's notes to match.

### Merging a release

Merge the release PR with `make release-merge`, never by hand. No CI runs on the release PR by itself, since release-please's token opened it, so the target runs CI on the merge commit it makes before `main` takes it:

1. It checks the release PR, as `make release-pr-check` does alone.
2. It makes and signs the merge of the head it checked onto the `main` it read, and pushes it to `release-merge/<number>`, the release PR's number.
3. That push runs `ci.yml`, in full, since the branch has no green run to measure from. The target waits up to an hour for the run, and for `Preserve complete validation coverage`, the check `main` requires, to pass on that very commit, printing what it waits for as that changes.
4. It pushes the same commit to `main` and deletes the staging branch, in one push. The ruleset takes it because the commit carries its passing check, and the push's CI reuses the staged run's jobs ([Continuous integration](#continuous-integration)).

A full run takes about 15 to 25 minutes. Run the target again to keep waiting, or once a failed job's rerun has passed: it lands the merge it staged while that is still the one to release, and stages a new one otherwise. When `release-pr` rebuilds the release PR, its head moves, and the next run stages the new merge. A run deletes the staging branch of a merge `main` or the release branch has moved past, and that of any release PR no longer open. The ruleset has no bypass, so no release lands without CI passing on its merge commit; go-ci-actions' `--skip-ci-check` would be refused here.

`make release-merge` merges only a head its own check passed. The check fetches main and `release-please--branches--main` as `origin` has them, and fails unless the branch is release-please's own build on main's current head, its commits made and signed by GitHub for release-please's account, changing a version in the manifest, with the `go.work.sum` lines its release requires.

Staging and landing are each one atomic push under a lease on `main`, the release branch and the staging branch: GitHub refuses the whole push if any has moved, so a release never merges with commits its notes do not name. The target needs push access, a git identity with a commit-signing key, and a `GITHUB_TOKEN` (`gh auth token`'s through make) that can read Actions runs, check runs, commit statuses and `main`'s rules, and open pull requests. `RELEASE_MERGE_DRY_RUN=1` prints the commands instead, and what CI shows on a merge already staged.

- **`release PR built from <X>, main is at <Y>; wait for release-pr to rebuild it`**: the `release-pr` workflow rebuilds it once the `release-please` run of main's newest push has finished, CI included. Run the target again then.
- **`release PR is not release-please's build: …`**: someone merged into, pushed to or edited the branch. Rerun the latest `release-pr` run, which rebuilds the branch, or push to main. Never merge such a branch.
- **`release PR's merge does not hold in go.work.sum …`**: main changed a released module's `go.mod` after the release PR was built, or someone edited it. Wait for the next `release-pr` run, or rerun the last one, which writes the lines; never edit the release PR's `go.work.sum`.
- **`CI failed on <commit>: …`**: a job of the staged run failed; the message links the run. Rerun the failed jobs if the code was not at fault, or fix it on `main` in a pull request, which rebuilds the release PR. Run the target again then.
- **`CI has not passed on <commit>, staged on release-merge/<number>, after 3600 s: …`**: the run is queued or still running. Run the target again to keep waiting. `no run of ci.yml on <commit> says anything yet` well after the push means the push started no run: check the Actions policy allows `push` and that `ci.yml`'s `push` trigger names `release-merge/**`.
- **`<commit>, staged on release-merge/<number>, is not the merge to release any more: …`**: `main` or the release branch moved while CI ran, and the target deleted the staging branch. Wait for `release-pr` to rebuild the release PR on main's head, then run the target again.

go-ci-actions' guide covers [the staged merge](https://github.com/ashtonian/go-ci-actions/blob/main/docs/release-please.md#ci-on-the-staged-merge), [every other refusal](https://github.com/ashtonian/go-ci-actions/blob/main/docs/release-please.md#release-pr-check-and-merge) and a release PR GitHub [leaves unmerged](https://github.com/ashtonian/go-ci-actions/blob/main/docs/release-please.md#release-pr-left-unmerged).

release-please runs with the job's `GITHUB_TOKEN`, as `github-actions[bot]`. To run it as another account, set the `RELEASE_PLEASE_TOKEN` secret and, in the same change, name the account in the `RELEASE_PLEASE_AUTHOR` repository variable, which the checks compare the release PR's commits with. Use a GitHub App's account (`<app-slug>[bot]`), which no one signs in as, rather than a user's. An installation token lasts an hour, so the `release-please` and `release-pr` jobs would mint it from the App's key in place of the secret.

### CI on main

Every push to `main` runs one pipeline, the `release-please` workflow. A release commit raises the modules' requirements on one another to the version it releases, which exists only once the workflow has tagged it, so CI on main follows the tagging:

| Job | Needs | Does |
|---|---|---|
| `release-please` | nothing | Creates the releases every merged release PR describes, one run's job at a time |
| `release-sums` | `release-please`, whatever its result | Checks that `go.work.sum` holds the `go.mod` checksums each release commit's tags serve |
| `sdk-release` | `release-please` | Selects the quarry release tagged at the push's commit, and the ones no run can publish |
| `ci` | `release-please`, `release-sums`, `sdk-release`, whatever the last's result | Runs `ci.yml` on the push; after a failed `sdk-release`, as a push that publishes nothing |
| `publish` | `sdk-release`, `ci` | Publishes the selected release's SDK once `ci` has passed ([Quarry SDK publication](#quarry-sdk-publication)) |
| `unpublished` | `sdk-release`, whatever else the run did | Fails the run, one error per quarry release no run can publish |
| `published` | `release-sums`, `sdk-release`, `ci`, `publish`, whatever their results | Fails the run when a quarry release is tagged at the push's commit and nothing published it |

Once the run has completed, whatever it concluded, `release-pr.yml` opens or rebuilds the release PR on main's head. `workflow_run` names the workflow by its `name:` and runs only main's copy of `release-pr.yml`, so a change to it takes effect once it is on main. `tools/test_ci_release_commit.py` holds the pipeline's triggers, concurrency groups and the job and step names the release tools read; `tools/test_ci_job_gates.py` holds when each job runs.

- **The run shows `ci` skipped**: `release-please` or `release-sums` failed. For `release-please`, fix the cause and rerun the failed jobs. For `release-sums`, commit the `go.work.sum` lines its log names in a `chore` pull request; the fix's own push runs CI.
- **`Quarry release not published`**: run the dispatch the error names, or rerun the failed jobs after a failed `ci`, `sdk-release` or `publish` ([Quarry SDK publication](#quarry-sdk-publication)).
- **`ci` cancelled, with `Canceling since a higher priority waiting request for ci-push-refs/heads/main exists`**: a later push's `ci` replaced it while it waited, and checks its changes too. Nothing to do.
- **The `release-please` job waits for a long time**: an earlier run's job holds `release-please-tags`. Its `timeout-minutes: 15` ends it, and the next one starts.
- **`unknown revision <dir>/vX.Y.Z` in a CI run**: git found no such tag. Check `git ls-remote --tags origin '<dir>/vX.Y.Z'`; if it is missing, so is the release, and the `release-please` job's log says why.
- **`verifying <module>@<version>/go.mod: checksum mismatch`**: `go.work.sum` holds the checksum of another `go.mod` than the tag serves. The `release-sums` job of the release's run names the lines to commit.
- **`fatal: could not read Username for 'https://github.com'`**: anonymous `git` cannot fetch the repository, which happens only if it is no longer public. The direct fetch then needs git credentials in `ci.yml`'s jobs.

## Documentation checks

`make docs-check` holds every module's Markdown, in the workspace or kept out of it, to its code: the Go identifiers its code spans name, its relative links and their anchors, and its code-map entries; for a module that opts in, every Go file in a code map, every export named and every option in a table row ([doccheck](https://github.com/ashtonian/ci/tree/main/doccheck), at the release `DOCCHECK` pins, with the allow list `.doccheck.json`, keyed by module directory, `.` for quarry). It then runs quarry's guide tables rendered from its code against the code: its operator, option and error tables (`TestDocTables`, in `internal/apitest/wire`) and its capability matrix (`TestCapabilityMatrix`), which needs no database. Commands are held by the self-tests (`make test-ci`): each `./` package of a `go` command names a directory below the repository root or the document's own.

### Private references

This repository is public. Docs, comments, tests, fixtures and tooling describe code outside it generically ("a downstream consumer", "any server built on quarry") and cite only this repository's files and public modules; an "Imported by" line lists this repository's packages. CI's change-scope job runs go-ci-actions' [`private-references`](https://github.com/ashtonian/go-ci-actions#private-references), which fails on any tracked text line or path matching a pattern in the `PRIVATE_REFERENCE_PATTERNS` Actions secret: one POSIX extended regular expression per line, matched case-insensitively, `#` lines ignored. The patterns stay in the secret because they name what they guard, and the check reports only `path:line`, or `tracked path #N` for a path. Without the secret the check fails. Run it locally with a file of the same patterns, kept outside the repository:

```bash
make release-tools
python3 ~/.cache/go-ci-actions/lib/private_references.py ~/path/to/private-patterns
```

To change the patterns, replace the secret (`gh secret set PRIVATE_REFERENCE_PATTERNS -R ashtonian/quarry < patterns`).

## Quarry SQL matrix

Quarry requires Go 1.27 and publishes as `github.com/ashtonian/quarry`; its provider and client modules release with it at one version. The matrix, which CI runs ([Continuous integration](#continuous-integration)), is quarry's unit tests (every one under the race detector with `make test-quarry-race-all`, the ones tagged `concurrency` with `make test-quarry-race`), SQLite integration beside PostgreSQL 17 and 18 with PostGIS 3.6, PgBouncer in transaction and statement pool mode in front of the server, all under the race detector, the CockroachDB provider's integration tests and corpus on a single CockroachDB node, also under the race detector, the pgx providers' cross-server tests, both examples on every server, and the TypeScript SDK's shared corpora. The SDK release check installs its tarball in a fresh consumer and checks public declarations, runtime subpaths and self-contained JavaScript sourcemaps. The SDK package version follows quarry's. `tools/bench-quarry.sh` records the benchmark text, CPU profile and allocation profile of every quarry package with benchmarks ([verification](docs/operations.md#verification)).

`eval "$(make -s quarry-postgres-up)"` starts PostGIS 3.6 on PostgreSQL 18 in Docker and two PgBouncer servers in front of it, one in transaction and one in statement pool mode; it waits until each accepts connections, and exports `QUARRY_POSTGRES_DSN` and `QUARRY_POSTGIS_DSN` pointing at the server and `QUARRY_PGBOUNCER_TRANSACTION_DSN` and `QUARRY_PGBOUNCER_STATEMENT_DSN` at the PgBouncers. `make quarry-postgres-up QUARRY_PG_IMAGE=postgis/postgis:17-3.6` starts PostgreSQL 17 instead. `make quarry-postgres-down` removes all three and their network. For an existing server, set the variables yourself; a PgBouncer must pool that same server and serve every database on it under its own name (a `*` entry in `[databases]`). Then run `make test-quarry-integration`. Each case gets a fresh schema, first on the search path of every connection it opens; a PgBouncer case gets a fresh database instead, since PgBouncer forwards `search_path` only where it tracks it (PostgreSQL 18 and later). A requested server that is unavailable fails; an unrequested PostgreSQL case skips, unless `QUARRY_REQUIRE_PG=1`, which a run that must cover PostgreSQL sets, as CI's jobs do, so that a missing variable fails rather than skipping its PostgreSQL coverage, and likewise a PgBouncer case unless `QUARRY_REQUIRE_PGBOUNCER=1`. The release check clears the DSN variables and both requirements. `make quarry-release-check` verifies a candidate archive independently of the workspace; publication additionally requires clean public-proxy installation of the immutable release.

| Variable | Default | Description |
|---|---|---|
| `QUARRY_POSTGRES_DSN` | unset | The PostgreSQL server the integration tests run against, in either form pgx reads: a URL (`postgres://quarry:quarry@127.0.0.1:55432/quarry?sslmode=disable`) or keyword/value pairs (`host=127.0.0.1 port=55432 user=quarry password=quarry dbname=quarry sslmode=disable`). Unset, its tests skip |
| `QUARRY_POSTGIS_DSN` | unset | The PostGIS server of the geo tests, in either form; the fixture enables the extension in its `public` schema |
| `QUARRY_REQUIRE_PG` | unset | `1` fails a test whose server's variable is unset instead of skipping it |
| `QUARRY_PGBOUNCER_TRANSACTION_DSN` | unset | A PgBouncer in `pool_mode = transaction` in front of `QUARRY_POSTGRES_DSN`'s server, in either form; the test replaces its database with the one it creates. Unset, its tests skip |
| `QUARRY_PGBOUNCER_STATEMENT_DSN` | unset | The same in `pool_mode = statement` |
| `QUARRY_REQUIRE_PGBOUNCER` | unset | `1` fails a PgBouncer test whose variable is unset instead of skipping it |
| `QUARRY_TEST_TIMEOUT` | `30s` | A Go duration bounding the fixture's statements, connecting included, and each `quarrypgx` PostgreSQL test; raise it on a contended host |
| `QUARRY_PG_IMAGE` | `postgis/postgis:18-3.6@sha256:4a43…` | Make variable: the image `quarry-postgres-up` runs, pinned by digest, as `linux/amd64`; postgis/postgis publishes no arm64 image, so arm64 hosts emulate it |
| `QUARRY_PG_NAME` | `quarry-postgres` | Make variable: the container's name, which `quarry-postgres-down` removes |
| `QUARRY_PG_PORT` | `55432` | Make variable: the server's port on 127.0.0.1 |
| `QUARRY_PG_READY_SECONDS` | `180` | Make variable: how many seconds from a container's start `quarry-postgres-up` waits for its server to accept connections, the PostgreSQL server's and each PgBouncer's. A server that stops before then, or is not ready by then, fails the target |
| `QUARRY_PGBOUNCER_IMAGE` | `edoburu/pgbouncer:v1.26.1-p0@sha256:488422e38cff912895d0d65d8963fcd306e6ac589a724398b6eb8e294e94d624` | Make variable: the PgBouncer image, pinned by digest (PgBouncer 1.26.1); multi-arch |
| `QUARRY_PGBOUNCER_TRANSACTION_PORT` | `56432` | Make variable: the transaction-mode PgBouncer's port on 127.0.0.1; its container is `<QUARRY_PG_NAME>-pgbouncer-transaction` |
| `QUARRY_PGBOUNCER_STATEMENT_PORT` | `56433` | Make variable: the statement-mode PgBouncer's port on 127.0.0.1; its container is `<QUARRY_PG_NAME>-pgbouncer-statement` |

`quarry-postgres-up` runs [`tools/db-up.sh`](tools/db-up.sh), as `quarry-cockroach-up` does without PgBouncer. It writes the exports alone to stdout and everything else to stderr. The PgBouncers reach the server over the docker network `<QUARRY_PG_NAME>-net`, as `DB_HOST=<QUARRY_PG_NAME>` with SCRAM authentication; a PgBouncer is ready once a query through it reaches the server. On a failure it prints the logs of the containers it created and removes them, so a rerun starts cleanly; it removes only a container it created. `tools/test_ci_db_up.py` holds that behaviour against a fake docker (`make test-ci`).

- **`<name>: stopped while starting: exited (exit code N)`**, then the log: the server exited, and the log says why. Correct the cause and rerun.
- **`<name>: not ready after Ns`**, then the log: the server was still starting. An arm64 host emulates the image and starts it slower, more so under load: raise `QUARRY_PG_READY_SECONDS`.
- **`Conflict. The container name "/quarry-postgres" is already in use`**, then `<name>: docker run failed`: a server of that name is up, perhaps one other work shares, and the target leaves it running. Use it (with its exports), or choose another `QUARRY_PG_NAME` and `QUARRY_PG_PORT`; `make quarry-postgres-down` removes it. A server an earlier `quarry-postgres-up` started without PgBouncer is the same case: remove it and rerun for the PgBouncers.
- **`<name>-pgbouncer-<mode>: not ready after Ns`**, then its log: no query reached the server through it. `DNS lookup failed` in the log means the server container is not on `<QUARRY_PG_NAME>-net` (`docker network inspect <QUARRY_PG_NAME>-net`); `server login failed` means the server refused the user the target passes. Run `make quarry-postgres-down` and rerun.
- **`port is already allocated`**, then `<name>: docker run failed`: another process holds `QUARRY_PG_PORT`; choose another.

`eval "$(make -s quarry-cockroach-up)"` starts a single insecure CockroachDB node in Docker, waits until it serves SQL, creates the `quarry` database, and exports `QUARRY_COCKROACH_DSN` pointing at it; `make quarry-cockroach-down` removes it. Then run `make test-quarry-cockroach`, the CockroachDB provider's integration tests and the corpus on CockroachDB. Each case gets a fresh schema, as on PostgreSQL. An unrequested CockroachDB case skips, unless `QUARRY_REQUIRE_COCKROACH=1`. The container's memory is bounded, a quarter of it the node's cache and a quarter its SQL memory, so it fits a host whose Docker VM others share. The node starts with `COCKROACH_SKIP_ENABLING_DIAGNOSTIC_REPORTING=true`, so it sends no usage reports or update checks, and makes no cloud metadata requests (to `169.254.169.254`, `instance-data.ec2.internal` and `metadata.google.internal`) to fill them in; without it, a host whose network blocks link-local metadata logs a dropped connection for each such request as the node starts. Its `diagnostics.reporting.enabled` setting reads `false`.

With both servers up and `QUARRY_REQUIRE_PG=1` and `QUARRY_REQUIRE_COCKROACH=1` set, `make quarry-example-check` runs the server example's README walkthrough on all three providers and the sqlc example's tests on SQLite and PostgreSQL, and `make test-quarry-cross-server` runs the tests the single-server suites skip.

| Variable | Default | Description |
|---|---|---|
| `QUARRY_COCKROACH_DSN` | unset | The CockroachDB server of `quarrycrdb`'s integration tests, in either form pgx reads: a URL (`postgresql://root@127.0.0.1:56257/quarry?sslmode=disable`) or keyword/value pairs. Unset, its tests skip |
| `QUARRY_REQUIRE_COCKROACH` | unset | `1` fails a CockroachDB test when `QUARRY_COCKROACH_DSN` is unset instead of skipping it |
| `QUARRY_CRDB_IMAGE` | `cockroachdb/cockroach:v26.4.1@sha256:1333…` | Make variable: the image `quarry-cockroach-up` runs, pinned by the digest of its amd64 and arm64 index |
| `QUARRY_CRDB_NAME` | `quarry-cockroach` | Make variable: the container's name, which `quarry-cockroach-down` removes |
| `QUARRY_CRDB_PORT` | `56257` | Make variable: the node's SQL port on 127.0.0.1 |
| `QUARRY_CRDB_MEMORY` | `4g` | Make variable: the container's memory limit (docker's `--memory`) |
| `QUARRY_CRDB_READY_SECONDS` | `120` | Make variable: how many seconds from the container's start `quarry-cockroach-up` waits for the node to serve SQL and hold the database |
| `QUARRY_CRDB_GC_TTL_SECONDS` | `600` | Make variable: retention in seconds (integer, 1–2147483647) for dropped data and descriptors on the node: the default range's, which the test database and the databases the tests create take; applied before the server is reported ready |

- **`<name>: stopped while starting: exited (exit code 137)`**: the container ran out of memory; raise `QUARRY_CRDB_MEMORY`.
- **`conn closed`, then `connection reset by peer` on every later test, partway through the CockroachDB run**: the kernel killed the node at its memory bound. `docker inspect -f '{{.State.OOMKilled}}' quarry-cockroach` says `true` until the node is removed; raise `QUARRY_CRDB_MEMORY`.
- **`<name>: not ready after Ns`**, then the log: the node was still starting, or `CREATE DATABASE` failed; the log says which. Raise `QUARRY_CRDB_READY_SECONDS` on a loaded host.
- A name or port already in use fails as for PostgreSQL above; choose another `QUARRY_CRDB_NAME` or `QUARRY_CRDB_PORT`.
- **`create schema` or `create database` fails with SQLSTATE `53400`**: dropped schemas and tables still hold descriptors until garbage collection, and repeated suites exhausted the node's approximate 20,000-descriptor cap; one run of quarrycrdb's tests leaves about 2,400. `quarry-cockroach-up` sets `gc.ttlseconds=600` on the default range, which the test database and every database the tests create take, so descriptors become eligible after ten minutes, instead of the four-hour default. On a server started before that setting was applied, run `ALTER RANGE default CONFIGURE ZONE USING gc.ttlseconds = 600`; if the cap is already reached, restart the disposable test container. To retain older follower-read snapshots, raise `QUARRY_CRDB_GC_TTL_SECONDS` before starting it.

## Quarry SDK publication

The `release-please` workflow publishes `@ashtonian/quarry` from a stable quarry release tag, `vX.Y.Z`, on main. At the tag it runs the checks CI's `quarry-sdk` job runs, from the same composite action (`.github/actions/quarry-sdk-checks`): on Node.js 22.13.0, the engines floor, `make test-quarry-sdk` (type checks, lint, tests and corpora, then the build), `make quarry-sdk-registry-check` and `make quarry-sdk-release-check`; on the newest LTS, `pnpm test` in `sdk/ts` and `make quarry-sdk-release-check` again. None of them needs Go or the workspace, so a push's publication and a dispatch's check the same things, whatever CI did on the commit. It then requires the tag, the release manifest and the SDK package to agree on the version, verifies the packed consumer, and retains the exact tarball before publishing. Repeating a publication accepts an existing registry version only when its package integrity matches: `tools/check-quarry-sdk-registry.mjs needs-publish` reads npm's version document (`/@ashtonian%2Fquarry/X.Y.Z`), with a 30-second request deadline.

`pnpm publish` moves the `latest` dist-tag to whatever it publishes unless told otherwise, so before publishing, `tools/check-quarry-sdk-registry.mjs dist-tag` reads the package's dist-tags (`/-/package/@ashtonian%2Fquarry/dist-tags`, which npm's CDN does not cache, with a 30-second request deadline) and chooses the tag the publication takes, by semver precedence, so that no dist-tag ever moves back to an older version:

| Version to publish | dist-tag |
|---|---|
| Above `latest`, including the release of a pre-release `latest` | `latest` |
| Below `latest`, and above its line's `release-<major>.<minor>` or with no such tag yet | `release-<major>.<minor>`, such as `release-0.19`. npm refuses a tag that reads as a semver range, such as `v0.19` |
| Below `latest` and below its line's tag (a lower patch published after a higher one) | `backfill`, a fixed name nothing installs by; it points at the last such publication and means nothing else |
| The version `latest` or its line's tag names | None: the step fails, since that version is published already |
| A pre-release | None: the step fails, `publication is stable-only: X.Y.Z-… is a pre-release` |

A registry that does not answer, or names no `latest`, fails the step and nothing is published; a name npm does not hold is registered first ([The npm package](#the-npm-package)). Publication is stable-only: `sdk-release` refuses a pre-release tag, which `unpublished` reports with `publication is stable-only` and no dispatch to try, `Validate release selection` refuses a pre-release tag or GitHub release before the build, and the dist-tag decision refuses a pre-release version as well. Publications run one at a time, none cancelled, in the job-level concurrency group `quarry-sdk-publish` with `queue: max`, so each reads `latest` after the one before it has published.

npm scans packages before making them installable, so successful publication can precede availability by several minutes, and availability is not one fact. Each client resolves a version from its own form of the package metadata, which npm's CDN caches per form (`cache-control: public, max-age=300`, `vary: accept`): pnpm 12 reads the abbreviated document (`Accept: application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8, */*`), npm 12 the full one (`Accept: application/json`), and the version document is not cached at all. A probe of one form says nothing about another, so readiness is the consumer's own installation. The `wait` step (`tools/check-quarry-sdk-registry.mjs wait`) runs the `pnpm add` the consumer check runs, from a new project, store and metadata cache each attempt, until it installs the exact version; then npm's version document must name the bytes pnpm locked, and those must be the retained package's. The consumer check (`tools/check-quarry-sdk-release.sh --registry X.Y.Z`) installs through the same code and retries as well, since a cached copy can still lag the one the wait read.

Both retry only pnpm's reports that the registry view it read lacks the version: `ERR_PNPM_NO_MATCHING_VERSION` (npm's `ETARGET`), a 404 for the package metadata or the tarball (npm's `E404`), and a version document not found after pnpm installed. The pause starts at 5 seconds and doubles to 30; no attempt starts after the bound, so a version that never appears fails once the attempt running at the bound ends. Every other failure stops at once: authentication and other HTTP errors, malformed metadata, integrity mismatches, consumer failures, and a `pnpm add` still running after 5 minutes. Neither step republishes the package.

| Variable | Default | Description |
|---|---|---|
| `QUARRY_SDK_REGISTRY_WAIT_SECONDS` | `900` | Whole seconds the `wait` step retries installing the published version before it fails; npm's processing time. In the workflow, the step's `timeout-minutes: 16` stops it beyond that |
| `QUARRY_SDK_REGISTRY_RETRY_SECONDS` | `300` | Whole seconds `check-quarry-sdk-release.sh --registry` retries a version not yet visible; the metadata cache's lifetime. `0` tries once. In the workflow, the step's `timeout-minutes: 10` stops it beyond that |
| `QUARRY_SDK_DIR` | `sdk/ts` | The SDK whose tarball the release check packs and whose TypeScript compilers it runs |

Each install passes pnpm `--ignore-scripts`, the public registry, `--config.fetch-timeout=30000`, `--config.fetch-retries=1` and `--config.minimum-release-age=0`, which admits the version however recently it was published.

Publication uses npm trusted publishing: `pnpm publish` exchanges the `publish` job's OIDC token with npm, so it needs no stored npm token. The job runs on a GitHub-hosted runner, the only kind npm's trusted publishing accepts. Configure the trusted publisher in the package's npm settings with repository `ashtonian/quarry`, workflow filename `release-please.yml` and environment `npm` ([npm's trusted publisher requirements](https://docs.npmjs.com/trusted-publishers/)). Only the `publish` job names that environment, so npm refuses the token of any other job. The environment admits the refs `publish` runs on ([Repository settings](#repository-settings)): `main` for a push and for a dispatch that only prepares the package, and the release's `v*` tag for a dispatch that publishes. A `*` matches no `/`, so the other modules' tags, such as `client/vX.Y.Z`, are refused. Allow it to run `npm publish`: npm allows only `npm stage publish` unless told otherwise. `npm dist-tag` can stay off, since the publication itself carries its tag. npm checks none of this when you save it, and a saved trusted publisher cannot be changed, only deleted and added again. A new one expires unless it publishes within two days, so add it no earlier than that before a release.

A push publishes the quarry release tagged at its commit once the push's `ci` has passed, whichever run's `release-please` job created the tag ([CI on main](#ci-on-main)). A dispatch prepares or publishes a tag already released. By default it writes nothing to the registry and retains the verified package as an artifact of the run:

```bash
gh workflow run release-please.yml -R ashtonian/quarry -f tag=vX.Y.Z
```

Add `--ref vX.Y.Z -f publish=true` to publish through the trusted publisher and verify registry consumption. npm provenance attests the run's own commit, so publication requires that commit to be the release's, which `--ref` selects. A dispatch that publishes nothing still verifies registry consumption when that exact package already exists. It creates no release PR and no GitHub release.

A release can end without a run that publishes it, and then a run on main fails with `Quarry release not published`, naming the dispatch that publishes it:

- **`unpublished`** reports a release at a commit the push brought before its head, whose provenance no run can attest, and one this run's `release-please` job tagged for an earlier push whose own run does not publish it. `sdk-release` asks the Actions API for that commit's runs of `release-please.yml`, and refuses the release unless one published it, is queued or is in progress. That publication takes `release-<major>.<minor>` when a newer version is published already, so `latest` stays on the newer one.
- **`published`**, the last job of every push's run, reports a release tagged at the push's commit that neither the run's `publish` nor anything before it published. It reads the remote's tags as they are then.

The guide to go-ci-actions' release tools lists [every state of a run and what it means](https://github.com/ashtonian/go-ci-actions/blob/main/docs/release-please.md#release-workflow-runs). Never change an existing tag or overwrite a published version: on an integrity mismatch, inspect the retained tarball and the registry version.

A retained tarball is in the artifact storage, which `gh run download` does not read, and there is no command here that fetches it. It takes read access to the storage's S3 API, from whoever runs the storage, and the `s3://…` address in the summary of the run whose `publish` job retained it. The object is a ZIP holding `ashtonian-quarry-X.Y.Z.tgz`, `pack.json` and `source-commit.txt`; check it against the SHA-256 in the same summary. It is kept for at most 90 days. `gh workflow run release-please.yml -R ashtonian/quarry -f tag=vX.Y.Z` retains a new one.

The registry steps log each retry as `@ashtonian/quarry@X.Y.Z: not installable from https://registry.npmjs.org/ yet (pnpm add exited with status 1 (ERR_PNPM_…)); retrying in N s`, with pnpm's own output above it.

- **`… not installable from https://registry.npmjs.org/ within 900 s (N attempts; last: …); inspect npm processing/review status before retrying acceptance`** (the `wait` step): npm has not made the version installable. Check the package's page and the publisher's npm notifications for a held or rejected version. Once a fresh `pnpm add @ashtonian/quarry@X.Y.Z` installs it, rerun the failed jobs or dispatch the tag (`publish=false` accepts the existing version).
- **`… within 300 s …`** (the consumer step, after `wait` passed): a cached copy of the metadata or tarball lagged past its lifetime. Rerun the failed jobs; the `wait` step passes at once and the consumer retries again.
- **`installing @ashtonian/quarry@X.Y.Z from …: pnpm add exited with status 1 (ERR_PNPM_…)`**: a failure that is not a missing version, such as `HTTP status client error (403 Forbidden)` or a 5xx from the registry; pnpm's output above it says which. Nothing was retried. Rerun once the registry answers.
- **`… published version has different bytes`**: the registry's version is not the retained tarball. Inspect the retained tarball and the registry version; do not change an existing tag or overwrite a published version.
- **`TS2305: Module '"@ashtonian/quarry"' has no exported member …`** from `check-quarry-sdk-release.sh --registry` on an older release: the consumer program exercises the current SDK's API. Run that release tag's own `tools/check-quarry-sdk-release.sh` against its SDK instead.
- **On authentication failure** in `Publish with npm trusted publishing`: the package's trusted publisher does not name repository `ashtonian/quarry`, workflow `release-please.yml` and environment `npm`, each exactly. Correct it in the package's npm settings, then rerun the failed jobs.

### The npm package

`@ashtonian/quarry` holds two versions with no code, which registered its name: `0.0.0-placeholder`, published from the owner's account and deprecated, and `0.0.0-stage`, which npm added at that publication. Every other version is a release the `publish` job published through the trusted publisher, with provenance. The first is 0.39.0; the releases before it are not on npm.

npm accepts a trusted publisher only for a package that exists, so a name the registry does not hold, such as a renamed package's or a fork's, starts with one version published by hand. That version has no provenance, which only a workflow run can attest, so it is a placeholder and never a release. Until the name exists, each release's run on main ends red: `publish` retains the verified tarball, then fails at `Choose the dist-tag` with `registry returned HTTP 401 for …/dist-tags; a first publication is the owner's`, and `published` fails after it.

1. **Publish a placeholder** from the account that owns the scope. It is a directory of two files: a README, and a `package.json` with the package's `name`, a pre-release `version` such as `0.0.0-placeholder`, its `repository` and a `deprecated` message, which the registry shows on the version from the start.

   ```bash
   npm publish <directory> --access public --tag latest --registry=https://registry.npmjs.org/
   ```

   `--tag latest` is required: the dist-tag step fails on a package that names no `latest`, and every stable release is above a pre-release `latest`.
2. **Add the trusted publisher** on the package's npm settings page, or with npm 11.15 or later:

   ```bash
   npm trust github @ashtonian/quarry --repo ashtonian/quarry --file release-please.yml --env npm --allow-publish
   ```

3. **Publish a release within two days**, or the new trusted publisher expires. The next release publishes itself. A release whose run has ended red is published by rerunning that run's failed jobs, which runs `publish` again at the release's commit:

   ```bash
   gh run rerun <run-id> -R ashtonian/quarry --failed
   ```

Each of these `npm` commands changes the account's packages, so npm asks for the account's second factor. Run from a terminal, it prints an approval page's address, opens it on Enter and waits about five minutes for the approval; past that it fails with `404 Not Found - GET …/-/v1/done?authId=…` and has changed nothing. Run without a terminal, it fails at once with `EOTP`.
