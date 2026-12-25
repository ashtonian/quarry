# The test cache

When `go test` replays a result instead of running the test, which targets replay, and what to do when a replay looks wrong. For anyone writing a unit test or reading a `(cached)` line.

## What a replay depends on

`go test` replays a package's last passing result, shown `(cached)`, when its test binary and its tests' inputs are unchanged.

- **The binary's key** covers the package, every package it links across the workspace, the build flags and tags (`-race` included) and the toolchain.
- **The inputs** are what the test process itself read: the environment variables it looked up, and the files and directories it opened or stat'ed inside its module, keyed by path, size and modification time (a directory by every entry's name and stat).
- **Nothing else is seen:** not files outside the module, not what a subprocess such as `go list` or `git` reads, not the network, a database or the clock.

## Which targets replay

The unit targets take `UNIT_TEST_COUNT` and replay. Every other `go test` passes `-count=1`:

- the integration targets (servers, PostgreSQL, CockroachDB);
- `test-quarry-client` (the corpora in `testdata`, outside its modules);
- the release checks (archives and the dependency versions their `go.mod` requires);
- the example checks.

`tools/test_ci_test_cache.py` fails when a `go test` in the Makefile passes neither, when a release check or a workflow step's `go test` omits `-count=1`, and when the nightly run would not rerun the unit targets.

## What a unit test may read

A unit test depends only on what it reads itself, inside its module. A test that needs more reads those inputs in-process or moves to an integration target. Two examples:

- **Quarry's type-text check** type-checks every package `go list ./...` finds, so it walks the module's directories itself (`readModuleTree`). A package added where no test imports it then reruns the check instead of replaying its last pass.
- **`TestTransportFreePackages_ImportNoNetHTTP`** links every package it lists for `go list -deps`, so a change to what they import changes the test binary.

## Across checkouts and in CI

Across checkouts the key matches because CI's setup step (go-ci-actions, `test-input-mtimes: content`) gives every tracked file an mtime derived from its bytes and every directory holding one a fixed mtime. Without it, each checkout stamps files with the checkout time, and a test that reads a file misses; it never replays a stale result.

| Where | Results are kept in |
|---|---|
| The self-hosted runners | A shared remote build cache, where a pull request reads `main`'s results and writes its own |
| The macOS job | The GitHub cache |
| A local working tree | The local `GOCACHE` |

## When a replay looks wrong

| Symptom | Cause | Fix |
|---|---|---|
| A `(cached)` pass you suspect is stale | The test reads something the key does not cover | Rerun: `make <target> UNIT_TEST_COUNT=-count=1`. If it now fails, move what the test reads inside its module and the test process, or the test to an integration target |
| A package reruns on every run | Its tests read a file written during the run, or one newer than two seconds (untracked files keep their times), or an environment variable that differs per run. `t.TempDir` reads `GOTMPDIR`, so a wrapper that sets a fresh `GOTMPDIR` per run defeats replay for every test that uses it | Read the fixture from the tracked tree; leave `GOTMPDIR` unset or fixed; `GODEBUG=gocachetest=1 go test …` prints why each result missed |
| `go clean -testcache` in a job did not rerun a package | `go clean -testcache` expires results older than its stamp by the time the cache reports for each; the remote cache reports when it copied the result into the job | Pass `UNIT_TEST_COUNT=-count=1` |
