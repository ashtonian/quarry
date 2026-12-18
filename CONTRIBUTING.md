# Contributing

[README](README.md) · [Operations and verification](docs/operations.md#verification) · [TypeScript SDK](sdk/ts/README.md) · [Server example](examples/server/README.md) · [sqlc example](examples/sqlc/README.md)

## Development

The repository's `go.work` ties quarry's seven modules together: quarry at the root, its providers (`quarrysql`, `quarrypgx`, `quarrycrdb`), the pgx transport the PostgreSQL and CockroachDB providers share (`internal/pgxconn`), and the Go client modules (`client`, `client/quarryclient`). A change to one is tested against the others' working trees. The modules release together at one version, and each requires the others it uses at that version; until that version is tagged the go command cannot read its `go.mod` from the module proxy, so `go.work`'s `replace` pins answer for them with the workspace's own copies. The examples (`examples/server`, `examples/sqlc`) are modules kept out of the workspace, each with a dependency graph of its own, that replace quarry's modules with this working tree.

Development requires:

- Go 1.27 or later.
- For the TypeScript SDK's targets, Node.js 22.13 or later (the SDK's `engines` floor) and the pnpm release `sdk/ts/package.json` pins in `packageManager` (pnpm 12). `make test-quarry-sdk` starts with `tools/check-pnpm.mjs`, which refuses any other pnpm on `PATH` and names the command that installs the pinned one (`npm install --global pnpm@X.Y.Z`).
- Docker, for the PostgreSQL, PgBouncer and CockroachDB servers the integration targets run against ([Quarry SQL matrix](#quarry-sql-matrix)).
- A C compiler for `make quarry-sqlc-generate` and `make quarry-sqlc-generate-check`: sqlc's PostgreSQL parser is cgo.

Run every target from the repository root.

| Command | What it runs |
|---|---|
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
| `make quarry-server-example-check` | The [server example](examples/server/README.md): its generated query catalogs regenerated and compared (`make quarry-catalog-check`), its OpenAPI client regenerated from its `openapi.json` and compared (`make quarry-openapi-client-check`), then `go mod tidy -diff`, `go vet` and its tagged tests under race, the README's walkthrough among them, on SQLite, and on PostgreSQL and CockroachDB |
| `make quarry-sqlc-example-check` | The [sqlc example](examples/sqlc/README.md): `go mod tidy -diff`, `go vet` and its integration tests under race, quarry and sqlc in one transaction on SQLite and on PostgreSQL |
| `make quarry-sqlc-generate` | Regenerates the sqlc example's committed query code from its `sqlc.yaml` and SQL with the pinned sqlc (`SQLC`) |
| `make quarry-sqlc-generate-check` | Fails when the sqlc example's committed code differs from what the pinned sqlc generates (`sqlc diff`); `make quarry-sqlc-generate` fixes it |
| `make docs-check` | Every module's Markdown, in the workspace or kept out of it, held to its code ([Documentation checks](#documentation-checks)) |

| Make variable | Default | Description |
|---|---|---|
| `PACKAGES` | `all` | The packages the `test-*` targets cover: `all`, or space-separated import paths, as a change scope passes the packages a change reaches. `make test-quarry-unit PACKAGES='github.com/ashtonian/quarry github.com/ashtonian/quarry/filter'` tests those two packages; each target takes its own modules' paths, and one with none runs nothing |
| `UNIT_TEST_COUNT` | empty | `go test`'s count flag for the unit targets: `test-quarry-unit`, `test-quarry-race` and `test-quarry-race-all`. Empty: a package replays its last passing result, shown `(cached)`, while its test binary and what its tests read are unchanged ([test cache](#test-cache)). `-count=1` reruns every test. Every other target passes `-count=1` itself |
| `MODARCHIVE` | `github.com/ashtonian/ci/modarchive@v0.1.0` | The [modarchive](https://github.com/ashtonian/ci/tree/main/modarchive) release the module archive checks run, as `module@version`; make exports it to their scripts, which refuse to run without it. It versions each module by `.release-please-manifest.json` |
| `DOCCHECK` | `github.com/ashtonian/ci/doccheck@v0.1.0` | The [doccheck](https://github.com/ashtonian/ci/tree/main/doccheck) release `make docs-check` runs, as `module@version` |
| `SQLC` | `go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1` | The sqlc release the generate targets run |

Every package builds with the race detector, modernc's SQLite included, though instrumenting it makes the SQLite-backed suites about five times slower: a package built without it leaves the linker uninstrumented copies of the generic code all packages share, `sync.Map`'s among them, and the detector then reports a correct publish through any `sync.Map` in the binary as a race ([golang/go#83598](https://github.com/golang/go/issues/83598)). Quarry's one goroutine of its own is the catalog check's read, whose tests carry the `concurrency` tag; another test that starts a read waits for it as one caller does, so it can fail under race only for a race in the read, which the tagged tests exercise. A unit test file that starts goroutines or calls `t.Parallel` carries the tag.

Public modules contain source, tests, licenses and user documentation; project plans, reviews and audits stay outside the repository. The module archive checks refuse an archive that would publish one.

### Test cache

`go test` replays a package's last passing result, shown `(cached)`, when its test binary and its tests' inputs are unchanged. The binary's key covers the package, every package it links across the workspace, the build flags and tags (`-race` included) and the toolchain. The inputs are what the test process itself read: the environment variables it looked up, and the files and directories it opened or stat'ed inside its module, keyed by path, size and modification time (a directory by every entry's name and stat). Nothing else is seen: not files outside the module, not what a subprocess such as `go list` or `git` reads, not the network, a database or the clock.

The unit targets take `UNIT_TEST_COUNT` and replay; every other `go test` passes `-count=1`: the integration targets (servers, PostgreSQL, CockroachDB), `test-quarry-client` (the corpora in `testdata`, outside its modules), the release checks (archives and the dependency versions their `go.mod` requires), and the example checks.

A unit test therefore depends only on what it reads itself, inside its module. A test that needs more reads those inputs in-process or moves to an integration target. Quarry's type-text check is the example: it type-checks every package `go list ./...` finds, so it walks the module's directories itself (`readModuleTree`), and a package added where no test imports it reruns the check instead of replaying its last pass. `TestTransportFreePackages_ImportNoNetHTTP` links every package it lists for `go list -deps`, so a change to what they import changes the test binary.

| Symptom | Cause | Fix |
|---|---|---|
| A `(cached)` pass you suspect is stale | The test reads something the key does not cover | Rerun: `make <target> UNIT_TEST_COUNT=-count=1`. If it now fails, move what the test reads inside its module and the test process, or the test to an integration target |
| A package reruns on every run | Its tests read a file written during the run, or one newer than two seconds (untracked files keep their times), or an environment variable that differs per run. `t.TempDir` reads `GOTMPDIR`, so a wrapper that sets a fresh `GOTMPDIR` per run defeats replay for every test that uses it | Read the fixture from the tracked tree; leave `GOTMPDIR` unset or fixed; `GODEBUG=gocachetest=1 go test …` prints why each result missed |

## Documentation checks

`make docs-check` holds every module's Markdown, in the workspace or kept out of it, to its code: the Go identifiers its code spans name, its relative links and their anchors, and its code-map entries; for a module that opts in, every Go file in a code map, every export named and every option in a table row ([doccheck](https://github.com/ashtonian/ci/tree/main/doccheck), at the release `DOCCHECK` pins, with the allow list `.doccheck.json`, keyed by module directory, `.` for quarry). It then runs quarry's guide tables rendered from its code against the code: its operator, option and error tables (`TestDocTables`) and its capability matrix (`TestCapabilityMatrix`), which needs no database.

This repository is public. Docs, comments, tests, fixtures and tooling describe code outside it generically ("a downstream consumer", "any server built on quarry") and cite only this repository's files and public modules; an "Imported by" line lists this repository's packages.

## Quarry SQL matrix

Quarry requires Go 1.27 and publishes as `github.com/ashtonian/quarry`; its provider and client modules release with it at one version. The matrix is quarry's unit tests (every one under the race detector with `make test-quarry-race-all`, the ones tagged `concurrency` with `make test-quarry-race`), SQLite integration beside PostgreSQL 17 and 18 with PostGIS 3.6, PgBouncer in transaction and statement pool mode in front of the server, all under the race detector, the CockroachDB provider's integration tests and corpus on a single CockroachDB node, also under the race detector, the pgx providers' cross-server tests, both examples on every server, and the TypeScript SDK's shared corpora. The SDK release check installs its tarball in a fresh consumer and checks public declarations, runtime subpaths and self-contained JavaScript sourcemaps. The SDK package version follows quarry's. `tools/bench-quarry.sh` records the benchmark text, CPU profile and allocation profile of every quarry package with benchmarks ([verification](docs/operations.md#verification)).

`eval "$(make -s quarry-postgres-up)"` starts PostGIS 3.6 on PostgreSQL 18 in Docker and two PgBouncer servers in front of it, one in transaction and one in statement pool mode; it waits until each accepts connections, and exports `QUARRY_POSTGRES_DSN` and `QUARRY_POSTGIS_DSN` pointing at the server and `QUARRY_PGBOUNCER_TRANSACTION_DSN` and `QUARRY_PGBOUNCER_STATEMENT_DSN` at the PgBouncers. `make quarry-postgres-up QUARRY_PG_IMAGE=postgis/postgis:17-3.6` starts PostgreSQL 17 instead. `make quarry-postgres-down` removes all three and their network. For an existing server, set the variables yourself; a PgBouncer must pool that same server and serve every database on it under its own name (a `*` entry in `[databases]`). Then run `make test-quarry-integration`. Each case gets a fresh schema, first on the search path of every connection it opens; a PgBouncer case gets a fresh database instead, since PgBouncer forwards `search_path` only where it tracks it (PostgreSQL 18 and later). A requested server that is unavailable fails; an unrequested PostgreSQL case skips, unless `QUARRY_REQUIRE_PG=1`, which a run that must cover PostgreSQL sets so that a missing variable fails rather than skipping its PostgreSQL coverage, and likewise a PgBouncer case unless `QUARRY_REQUIRE_PGBOUNCER=1`. The release check clears the DSN variables and both requirements. `make quarry-release-check` verifies a candidate archive independently of the workspace; publication additionally requires clean public-proxy installation of the immutable release.

| Variable | Default | Description |
|---|---|---|
| `QUARRY_POSTGRES_DSN` | unset | The PostgreSQL server the integration tests run against, in either form pgx reads: a URL (`postgres://quarry:quarry@127.0.0.1:55432/quarry?sslmode=disable`) or keyword/value pairs (`host=127.0.0.1 port=55432 user=quarry password=quarry dbname=quarry sslmode=disable`). Unset, its tests skip |
| `QUARRY_POSTGIS_DSN` | unset | The PostGIS server of the geo tests, in either form; the fixture enables the extension in its `public` schema |
| `QUARRY_REQUIRE_PG` | unset | `1` fails a test whose server's variable is unset instead of skipping it |
| `QUARRY_PGBOUNCER_TRANSACTION_DSN` | unset | A PgBouncer in `pool_mode = transaction` in front of `QUARRY_POSTGRES_DSN`'s server, in either form; the test replaces its database with the one it creates. Unset, its tests skip |
| `QUARRY_PGBOUNCER_STATEMENT_DSN` | unset | The same in `pool_mode = statement` |
| `QUARRY_REQUIRE_PGBOUNCER` | unset | `1` fails a PgBouncer test whose variable is unset instead of skipping it |
| `QUARRY_TEST_TIMEOUT` | `30s` | A Go duration bounding the fixture's statements, connecting included, and each `quarrypgx` PostgreSQL test; raise it on a contended host |
| `QUARRY_PG_IMAGE` | `postgis/postgis:18-3.6` | Make variable: the image `quarry-postgres-up` runs, as `linux/amd64`; postgis/postgis publishes no arm64 image, so arm64 hosts emulate it |
| `QUARRY_PG_NAME` | `quarry-postgres` | Make variable: the container's name, which `quarry-postgres-down` removes |
| `QUARRY_PG_PORT` | `55432` | Make variable: the server's port on 127.0.0.1 |
| `QUARRY_PG_READY_SECONDS` | `180` | Make variable: how many seconds from a container's start `quarry-postgres-up` waits for its server to accept connections, the PostgreSQL server's and each PgBouncer's. A server that stops before then, or is not ready by then, fails the target |
| `QUARRY_PGBOUNCER_IMAGE` | `edoburu/pgbouncer:v1.26.1-p0@sha256:488422e38cff912895d0d65d8963fcd306e6ac589a724398b6eb8e294e94d624` | Make variable: the PgBouncer image, pinned by digest (PgBouncer 1.26.1); multi-arch |
| `QUARRY_PGBOUNCER_TRANSACTION_PORT` | `56432` | Make variable: the transaction-mode PgBouncer's port on 127.0.0.1; its container is `<QUARRY_PG_NAME>-pgbouncer-transaction` |
| `QUARRY_PGBOUNCER_STATEMENT_PORT` | `56433` | Make variable: the statement-mode PgBouncer's port on 127.0.0.1; its container is `<QUARRY_PG_NAME>-pgbouncer-statement` |

`quarry-postgres-up` runs [`tools/db-up.sh`](tools/db-up.sh), as `quarry-cockroach-up` does without PgBouncer. It writes the exports alone to stdout and everything else to stderr. The PgBouncers reach the server over the docker network `<QUARRY_PG_NAME>-net`, as `DB_HOST=<QUARRY_PG_NAME>` with SCRAM authentication; a PgBouncer is ready once a query through it reaches the server. On a failure it prints the logs of the containers it created and removes them, so a rerun starts cleanly; it removes only a container it created. `tools/test_ci_db_up.py` holds that behaviour against a fake docker: `python3 -B -m unittest discover -s tools -p 'test_ci_*.py'`.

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
| `QUARRY_CRDB_MEMORY` | `2g` | Make variable: the container's memory limit (docker's `--memory`) |
| `QUARRY_CRDB_READY_SECONDS` | `120` | Make variable: how many seconds from the container's start `quarry-cockroach-up` waits for the node to serve SQL and hold the database |
| `QUARRY_CRDB_GC_TTL_SECONDS` | `600` | Make variable: retention in seconds (integer, 1–2147483647) for dropped data and schema descriptors in the test database; applied before the server is reported ready |

- **`<name>: stopped while starting: exited (exit code 137)`**: the container ran out of memory; raise `QUARRY_CRDB_MEMORY`.
- **`<name>: not ready after Ns`**, then the log: the node was still starting, or `CREATE DATABASE` failed; the log says which. Raise `QUARRY_CRDB_READY_SECONDS` on a loaded host.
- A name or port already in use fails as for PostgreSQL above; choose another `QUARRY_CRDB_NAME` or `QUARRY_CRDB_PORT`.
- **`create schema` fails with SQLSTATE `53400`**: dropped schemas still hold descriptors until garbage collection, and repeated suites exhausted the node's approximate 20,000-descriptor cap. The fixture sets `gc.ttlseconds=600` on its database so descriptors become eligible after ten minutes, instead of the four-hour default. On a server started before that setting was applied, run `ALTER DATABASE quarry CONFIGURE ZONE USING gc.ttlseconds = 600`; if the cap is already reached, restart the disposable test container. To retain older follower-read snapshots, raise `QUARRY_CRDB_GC_TTL_SECONDS` before starting it.

## Quarry SDK publication

`@ashtonian/quarry` is published from a stable quarry release tag. At the tag, a publication runs the SDK's checks: on Node.js 22.13.0, the engines floor, `make test-quarry-sdk` (type checks, lint, tests and corpora, then the build), `make quarry-sdk-registry-check` and `make quarry-sdk-release-check`; on the newest LTS, `pnpm test` in `sdk/ts` and `make quarry-sdk-release-check` again. None of them needs Go or the workspace. It then requires the tag and the SDK package to agree on the version, verifies the packed consumer, and retains the exact tarball before publishing. Repeating a publication accepts an existing registry version only when its package integrity matches: `tools/check-quarry-sdk-registry.mjs needs-publish` reads npm's version document (`/@ashtonian%2Fquarry/X.Y.Z`), with a 30-second request deadline.

`pnpm publish` moves the `latest` dist-tag to whatever it publishes unless told otherwise, so before publishing, `tools/check-quarry-sdk-registry.mjs dist-tag` reads the package's dist-tags (`/-/package/@ashtonian%2Fquarry/dist-tags`, which npm's CDN does not cache, with a 30-second request deadline) and chooses the tag the publication takes, by semver precedence, so that no dist-tag ever moves back to an older version:

| Version to publish | dist-tag |
|---|---|
| Above `latest`, including the release of a pre-release `latest` | `latest` |
| Below `latest`, and above its line's `release-<major>.<minor>` or with no such tag yet | `release-<major>.<minor>`, such as `release-0.19`. npm refuses a tag that reads as a semver range, such as `v0.19` |
| Below `latest` and below its line's tag (a lower patch published after a higher one) | `backfill`, a fixed name nothing installs by; it points at the last such publication and means nothing else |
| The version `latest` or its line's tag names | None: the step fails, since that version is published already |
| A pre-release | None: the step fails, `publication is stable-only: X.Y.Z-… is a pre-release` |

A registry that does not answer, or names no `latest`, fails the step and nothing is published; the first publication is the owner's (below). Publication is stable-only: the dist-tag decision refuses a pre-release version. Run publications one at a time, so that each reads `latest` after the one before it has published.

npm scans packages before making them installable, so successful publication can precede availability by several minutes, and availability is not one fact. Each client resolves a version from its own form of the package metadata, which npm's CDN caches per form (`cache-control: public, max-age=300`, `vary: accept`): pnpm 12 reads the abbreviated document (`Accept: application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8, */*`), npm 12 the full one (`Accept: application/json`), and the version document is not cached at all. A probe of one form says nothing about another, so readiness is the consumer's own installation. The `wait` step (`tools/check-quarry-sdk-registry.mjs wait`) runs the `pnpm add` the consumer check runs, from a new project, store and metadata cache each attempt, until it installs the exact version; then npm's version document must name the bytes pnpm locked, and those must be the retained package's. The consumer check (`tools/check-quarry-sdk-release.sh --registry X.Y.Z`) installs through the same code and retries as well, since a cached copy can still lag the one the wait read.

Both retry only pnpm's reports that the registry view it read lacks the version: `ERR_PNPM_NO_MATCHING_VERSION` (npm's `ETARGET`), a 404 for the package metadata or the tarball (npm's `E404`), and a version document not found after pnpm installed. The pause starts at 5 seconds and doubles to 30; no attempt starts after the bound, so a version that never appears fails once the attempt running at the bound ends. Every other failure stops at once: authentication and other HTTP errors, malformed metadata, integrity mismatches, consumer failures, and a `pnpm add` still running after 5 minutes. Neither step republishes the package.

| Variable | Default | Description |
|---|---|---|
| `QUARRY_SDK_REGISTRY_WAIT_SECONDS` | `900` | Whole seconds the `wait` step retries installing the published version before it fails; npm's processing time |
| `QUARRY_SDK_REGISTRY_RETRY_SECONDS` | `300` | Whole seconds `check-quarry-sdk-release.sh --registry` retries a version not yet visible; the metadata cache's lifetime. `0` tries once |
| `QUARRY_SDK_DIR` | `sdk/ts` | The SDK whose tarball the release check packs and whose TypeScript compilers it runs |

Each install passes pnpm `--ignore-scripts`, the public registry, `--config.fetch-timeout=30000`, `--config.fetch-retries=1` and `--config.minimum-release-age=0`, which admits the version however recently it was published.

Publication uses npm trusted publishing: the publishing workflow's job exchanges its OIDC token with npm, so it needs no stored npm token, and npm provenance attests the workflow's commit, which must be the release commit. Configure the trusted publisher with repository `ashtonian/quarry` and the publishing workflow's filename in the package's npm settings ([npm's trusted publisher requirements](https://docs.npmjs.com/trusted-publishers/)). Creating the package for the first time, or under a repository a trusted publisher does not name yet, requires an authenticated package owner: take the retained tarball of the release, publish those exact bytes with `pnpm publish <tarball> --access public --registry=https://registry.npmjs.org/`, then configure the trusted publisher for subsequent releases. Never change an existing tag or overwrite a published version.

The registry steps log each retry as `@ashtonian/quarry@X.Y.Z: not installable from https://registry.npmjs.org/ yet (pnpm add exited with status 1 (ERR_PNPM_…)); retrying in N s`, with pnpm's own output above it.

- **`… not installable from https://registry.npmjs.org/ within 900 s (N attempts; last: …); inspect npm processing/review status before retrying acceptance`** (the `wait` step): npm has not made the version installable. Check the package's page and the publisher's npm notifications for a held or rejected version. Once a fresh `pnpm add @ashtonian/quarry@X.Y.Z` installs it, rerun the publication; the existing version is accepted when its integrity matches.
- **`… within 300 s …`** (the consumer step, after `wait` passed): a cached copy of the metadata or tarball lagged past its lifetime. Rerun the consumer check; the `wait` step passes at once and the consumer retries again.
- **`installing @ashtonian/quarry@X.Y.Z from …: pnpm add exited with status 1 (ERR_PNPM_…)`**: a failure that is not a missing version, such as `HTTP status client error (403 Forbidden)` or a 5xx from the registry; pnpm's output above it says which. Nothing was retried. Rerun once the registry answers.
- **`… published version has different bytes`**: the registry's version is not the retained tarball. Inspect the retained tarball and the registry version; do not change an existing tag or overwrite a published version.
- **`TS2305: Module '"@ashtonian/quarry"' has no exported member …`** from `check-quarry-sdk-release.sh --registry` on an older release: the consumer program exercises the current SDK's API. Run that release tag's own `tools/check-quarry-sdk-release.sh` against its SDK instead.
- **On authentication failure** while publishing: verify the npm trusted publisher's repository and workflow filename.
