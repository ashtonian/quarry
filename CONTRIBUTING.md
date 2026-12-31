# Contributing

How to set up, run the checks and land a change. How CI, releases and the tooling work inside is on the [internals pages](#how-it-works-inside).

## Set up

You need:

- **Go 1.27** or later.
- **Docker**, for the PostgreSQL, PgBouncer and CockroachDB servers the integration targets run against ([the SQL test matrix](docs/internals/sql-matrix.md)).
- **Python 3**, for `make lint` (the lint toolchain's launcher) and `make test-ci`.
- **Node.js 24 or later with npm, and `curl`**, for `make test-ci` and the release targets: they run go-ci-actions' tools, which its installer places once per pinned commit ([local tools](https://github.com/ashtonian/go-ci-actions/blob/main/docs/local-tools.md)).
- **Node.js 22.13 or later and pnpm 12**, for the TypeScript SDK's targets. Node.js 22.13 is the SDK's `engines` floor, and the pnpm release is the one `sdk/ts/package.json` pins in `packageManager`. `make test-quarry-sdk` starts with `tools/check-pnpm.mjs`, which refuses any other pnpm on `PATH` and names the command that installs the pinned one (`npm install --global pnpm@X.Y.Z`).
- **A C compiler** on every host but macOS, for the targets that test under the race detector (`make test`, the integration, client and example targets): Go's race detector needs one there.
- **The GitHub CLI**, for `make release-pr-check` and `make release-merge`. Sign it in with `gh auth login`, or set a `GITHUB_TOKEN`.

### The workspace

The repository's `go.work` ties quarry's modules together, so a change to one is tested against the others' working trees:

- quarry, at the root.
- Its providers: `quarrysql`, `quarrypgx` and `quarrycrdb`.
- Its observers: `quarryslog`, `quarryprom` and `quarryotel`.
- `internal/pgxconn`, the pgx transport the PostgreSQL and CockroachDB providers share.
- The Go client modules: `client` and `client/quarryclient`.
- `internal/observertest`, which holds the observers to the providers and is never published.

The others release together at one version, and each requires the others it uses at that version. Until that version is tagged the go command cannot read its `go.mod` from the module proxy, so `go.work`'s `replace` pins answer for them with the workspace's own copies.

The examples (`examples/server`, `examples/sqlc`) are modules kept out of the workspace. Each has a dependency graph of its own and replaces quarry's modules with this working tree.

## Run the checks

Run every target from the repository root.

| To check | Run |
|---|---|
| Every module's tests under the race detector, and the TypeScript SDK's | `make test` |
| Formatting, vet, staticcheck and golangci-lint | `make lint` |
| The documentation against the code | `make docs-check` |
| The CI configuration, after a change to a workflow, the Makefile or `tools/` | `make test-ci` |
| The commit messages | [The commit check](#commits) |
| All of the above but the commit messages, with the release, example and vulnerability checks | `make ci` |

- **Fix formatting.** `make fix` applies what `make lint`'s gofmt and `go fix -diff` report.
- **Test fewer packages.** `PACKAGES` narrows the test and lint targets: `make test-quarry-unit PACKAGES='github.com/ashtonian/quarry github.com/ashtonian/quarry/filter'`.
- **Test on PostgreSQL.** `make test` runs on SQLite alone unless a server's DSN is set. `eval "$(make -s quarry-postgres-up)"` starts the servers and exports the DSNs `make test-quarry-integration` reads; `make quarry-postgres-down` removes them.
- **Test on CockroachDB.** `eval "$(make -s quarry-cockroach-up)"` starts a node and exports the DSN `make test-quarry-cockroach` reads; `make quarry-cockroach-down` removes it.

[Make targets and variables](docs/internals/make-targets.md) lists every target and what it covers.

## What a change must pass

- **The required check.** `Preserve complete validation coverage` passes when the change-scope job passed and no other job failed or was cancelled. CI runs the jobs a change reaches ([continuous integration](docs/internals/ci.md)).
- **Workflows run only for the repository owner.** A run anyone else starts ends in `startup_failure`, so a pull request a bot opens runs nothing until the owner pushes to it ([dependency updates](docs/internals/ci.md#dependency-updates)).
- **Documentation changes with the code.** `make docs-check` fails on a code span that names no identifier, a broken link or anchor, and a rendered table that differs from the code ([documentation checks](docs/internals/documentation-checks.md)).
- **No private references.** The repository is public: describe code outside it generically, and cite only this repository's files and public modules ([private references](docs/internals/documentation-checks.md#private-references)).
- **Published modules hold source, tests, licenses and user documentation.** Project plans, reviews and audits stay outside the repository. The module archive checks refuse an archive that would publish one.
- **A unit test reads only what its own process opens, inside its module.** Unit results are replayed from the test cache, which sees nothing else; a test that needs more moves to an integration target ([the test cache](docs/internals/test-cache.md)).
- **A unit test file that starts goroutines or calls `t.Parallel` carries the `concurrency` tag.** `tools/test_ci_quarry_race.py` fails when one does not.
- **Lint reports new issues only.** golangci-lint in `make lint` covers the lines changed since the merge base with `origin/main`. The examples are held to every issue ([lint](docs/internals/lint.md)).
- **A published module's API is compared with its last release.** `make api-check` lists a `v0` module's incompatible changes and fails on any in a module at `v1` or above ([compatibility](docs/internals/releases.md#compatibility)).

## Commits

Release notes come from `main`'s first-parent history, so each pull request is one entry: its merge commit's subject.

- **Merge with a signed merge commit** that has `main` as its first parent and is titled as the conventional summary of the whole change. The repository's merge settings default to it:

  ```bash
  gh pr merge N --merge --subject "<title> (#N)" --body ""
  ```

  Put `!` in the title when the change breaks anything.
- **The branch's conventional commits decide what the merge releases:** the highest type among them, `BREAKING CHANGE` notes, `Release-As` and closed issues, counted per module by the files each commit touched. Mark the breaking branch commit itself (`feat(client)!: …` or a `BREAKING CHANGE:` footer).
- **The modules are linked**, so a release of one is a release of all. A module with no change of its own gets a changelog section that says so.

release-please drops a commit its parser cannot read, and with it the commit's type, notes and closed issues, and nothing fails. So every commit a pull request brings follows two rules:

1. **The subject is a conventional header:** `type: description`, with an optional `(scope)` and `!`. No body line starts with a word running straight into `(` with a second `(` or a line break before its `)`, such as `parse_decimal(CAST('10.50' AS BLOB))`: it reads as a footer and can fail the parser.
2. **A commit carries at most one `BREAKING CHANGE` footer or paragraph**, since release-please keeps only the last. State every break in one.

The `release notes` workflow checks both on every pull request, and again when its description changes, naming each commit whose type, notes or references would be lost. Run the check before pushing:

```bash
node "$(make -s release-tools)/release-please/check-commits.mjs" --base origin/main
```

Once the commits cannot be reworded, the fix is a `BEGIN_COMMIT_OVERRIDE … END_COMMIT_OVERRIDE` block in the pull request's description. It replaces each of the pull request's commits and follows the same rules.

## How it works inside

| Page | Covers |
|---|---|
| [Make targets and variables](docs/internals/make-targets.md) | Every make target and the variables that change what it runs |
| [The test cache](docs/internals/test-cache.md) | When `go test` replays a result, and what to do when it should not have |
| [The SQL test matrix](docs/internals/sql-matrix.md) | The database servers and pool modes the integration tests run on |
| [Lint and formatting](docs/internals/lint.md) | The pinned lint toolchain, gofmt and `go fix` |
| [Documentation checks](docs/internals/documentation-checks.md) | What `make docs-check` holds the Markdown to |
| [Continuous integration](docs/internals/ci.md) | The workflows, the change scope, each job, repository settings and dependency updates |
| [Compile memory and generic code](docs/internals/compile-memory.md) | The compile-memory limit and how generic code is kept under it |
| [Releases](docs/internals/releases.md) | Compatibility, the release configuration and merging a release |
| [SDK publication](docs/internals/sdk-publication.md) | How the TypeScript SDK reaches npm |
| [Verification](docs/internals/verification.md) | What each test suite proves |
| [Architecture](docs/internals/architecture.md) | How the packages fit together |
