# Continuous integration

Which workflows run, what a run covers, what each job does, and how to act on a failure. For maintainers changing a workflow, reading a red run or setting up the repository.

## The workflows

| Workflow | Runs | Does |
|---|---|---|
| `ci.yml` | On pull requests, on dispatch, for every push to `main` and for a push to a `release-merge/<number>` branch | The [jobs](#the-jobs) a change reaches |
| `release-please` | On every push to `main` | Tags the releases, then calls `ci.yml` and publishes ([CI on main](#ci-on-main)) |
| `release-notes.yml` | On pull requests | Checks a pull request's commit messages ([Commits](../../CONTRIBUTING.md#commits)) |
| `release-pr.yml` | After each `release-please` run | Keeps the release pull request current |
| `nightly.yml` | Once a day | Runs everything ([the nightly](#the-nightly)) |
| `go-next.yml` | Once a day while there is one | Runs the Go jobs on [Go's next release candidate](#gos-next-release) |
| `artifacts.yml` | On dispatch alone | Stores and reads back an artifact from a runner, which checks the artifact storage by itself |

On `main`, the `release-please` workflow calls `ci.yml` once the push's releases are tagged. On a `release-merge/<number>` branch, `make release-merge` stages a release's merge commit ([Merging a release](releases.md#merging-a-release)).

## Who can start a run

GitHub Actions runs workflows here only for the repository owner. The repository's Actions policy refuses a run anyone else starts, and every workflow's jobs check the actor, themselves or through a job they need.

- **A refused run** ends in `startup_failure` with `Actor is not allowed to trigger Actions workflows`.
- **A pull request a bot opens**, such as Dependabot's or the release PR, therefore runs nothing by itself. The owner runs a Dependabot pull request's checks by pushing to it ([Dependency updates](#dependency-updates)). `make release-merge` runs CI on the release PR's merge commit by pushing it to a staging branch ([Merging a release](releases.md#merging-a-release)).
- **A dispatched run's checks never count toward a pull request's required check.** GitHub counts only the checks of runs certain events start, such as `pull_request` and `push`, and `workflow_dispatch` is not one of them.
- **A workflow that adds an event adds it to the policy first**, or its runs end in `startup_failure` with `Event '<event>' is not allowed to trigger Actions workflows`.

## What a run covers

CI runs what a change reaches. The change-scope job runs go-ci-actions' [`scope`](https://github.com/ashtonian/go-ci-actions), configured in `ci.yml`.

**What the change is measured from:**

- **A pull request** is measured from the base its merge commit merges into.
- **A push** is measured from the newest `release-please` run on `main` whose `ci` job passed (`history-jobs: ci`: every job it shows succeeded or was skipped, and one succeeded). A failed, cancelled or superseded CI therefore leaves no change unvalidated, while a publication that fails behind a green CI keeps its commit a base.

**What the scope selects:**

- **The packages a change reaches**: each package holding a changed file (its directory, its `testdata` tree, or an embedded file), and every workspace package whose build or tests depend on one. The test and lint targets cover only the reached packages (`PACKAGES`).
- **The jobs whose packages or paths the change reaches**, [below](#the-jobs).
- **The release checks of the module trees it touches**, through `tools/ci_release_checks.py`. The modules job runs only when one is selected.

A file a test reads from outside its package, such as a corpus in `testdata`, is declared in the scope's `go-owners`. `tools/test_ci_release_checks.py` fails when a test reads a tracked file outside its directory that `go-owners` does not name, and when an entry of `go-owners` matches no tracked file, as one whose file moved does.

**What widens it:**

- **`go-ignore`** lists what no workspace Go code reads: this file, the changelogs, the release configuration, the lint toolchain's inputs, `tools/`, the SDK and the examples, whose own jobs read them.
- **Every package** is reached by a module manifest, `go.work` or any other file no package owns.
- **Every job** runs for:
  - a change to the workflows, the Makefile or the CI scripts;
  - a dispatch;
  - a staged release merge, whose branch has no green run to measure from;
  - the `full-ci` label on a pull request (it applies from the next push or run);
  - a change the scope cannot measure.

When a job you expected is skipped, or ran unexpectedly, read the scope step's log. Each job's line names the file or package that selected it, and `reason` and `go-reason` say what the change was measured from and why the Go scope widened.

## The jobs

| Job | Runs on a change to | Does |
|---|---|---|
| `scope` | anything | The self-tests (`make test-ci`), the runner labels, the [private references](documentation-checks.md#private-references) check and the change scope |
| `test` | any package | `make test-quarry-unit`, `make test-quarry-race` and `make test-quarry-client` on the newest Go 1.27 patch; nightly, `make test-quarry-race-all` in place of the first two |
| `test-darwin` | any package | The unit, SQLite integration and client tests on macOS, since modernc's SQLite is generated per platform. The repository variable `MACOS_CI=off` leaves the job out; `make test-quarry-unit test-quarry-integration test-quarry-client` on a Mac covers it then |
| `quarry-postgres` | any package but the CockroachDB provider's and the client modules' | `make test-quarry-integration` beside PostgreSQL 19, with both PgBouncer modes |
| `quarry-cockroach` | a package the CockroachDB provider depends on | `make test-quarry-cockroach` on the node `make quarry-cockroach-up` starts |
| `quarry-example` | either example, or any file of quarry's they build against | `make quarry-example-check` and `make test-quarry-cross-server`, with both servers up |
| `quarry-sqlc` | the sqlc example's `sqlc.yaml`, SQL or generated code | `make quarry-sqlc-generate-check` |
| `quarry-sdk` | the SDK, the corpora or the SDK's check scripts | The SDK's checks on its Node.js floor, then its runtime tests and packed consumer on the newest LTS |
| `modules` | a module's tree, documentation or the release configuration | `make docs-check`, the module archive checks of the modules touched, `make api-check` when a published module's Go source or requirements change, `make compile-memory` when the run is of every job, and go-ci-actions' `check-config` (`make release-config-check`) |
| `lint` | any package, or the lint configuration | `make lint` on Go 1.27.0, the declared floor, so vet is also the floor's build check |
| `quarry-benchmarks` | nightly | `tools/bench-quarry.sh`; the artifact `quarry-benchmarks-<commit>` holds each package's `benchmarks.txt`, `cpu.pprof` and `allocs.pprof` |
| `vulncheck` | nightly | `make vulncheck`, whether main moved or not, since a vulnerability is published against code that has not changed |
| `accepted` | every pull request, dispatch and staged release merge | `Preserve complete validation coverage`, the required check |

### The required check

`accepted` fails unless the scope passed and no other job failed or was cancelled, and records the run for the merge. A job the scope left out counts as passed, and so does `test-darwin` under `MACOS_CI=off`.

It runs whatever the other jobs did, because GitHub counts a required check whose job was skipped as passed. `tools/test_ci_job_gates.py` evaluates every job's `if` as Actions does and lists each job that runs after one that failed or was skipped, with the results it runs after.

### Cancellation

A newer run of the same pull request cancels the older one. A run on `main` is never cancelled once it has started, since the next push is measured from the last green one.

## Reusing a pull request's run on main

A merge onto `main` reuses the passing jobs of the run that checked it (go-ci-actions' `acceptance`). `accepted` records a receipt naming the run, the commit it checked out, the workflow and a digest of the repository variables.

The push uses a receipt only on its first attempt, and only when that run's newest attempt passed within seven days. Which run it is depends on the merge:

- **A release:** the run of its staged push, on the very commit `main` takes.
- **A pull request:** its run, on GitHub's merge of the head into the push's base with the push's tree.
- **Otherwise:** a dispatched run on the head itself.

The push then skips each selected job GitHub shows passed there on a selection that covers the push's. A staged or dispatched run's jobs cover it whole.

- **Another merge landed first**, so the pull request's run checked the head merged into an older `main`: the scope rebuilds that merge, and a job is reused only when what differs between the two trees reaches none of the packages or release checks the push needs of it.
- **Anything else** runs the push's scoped jobs, including a squash or rebase merge, a direct push or a rerun.

## The nightly

The nightly runs every suite and release check at full scope, every unit test rerun rather than replayed and every quarry unit test under the race detector. It is the [test cache](test-cache.md)'s backstop.

- **A scheduled run selects nothing** when the last green one was on the same commit. `gh workflow run nightly.yml -R ashtonian/quarry` always runs everything.
- **Its failure** is a regression that scoping or the targeted race run let through, or a new toolchain release breaking a floating Go or Node.js version. Reproduce it with the failing step's make target and fix it on a branch.
- **A `govulncheck` failure** names the advisory and the call path to it. The fix is the module bump its "Fixed in" line gives; a standard-library advisory clears once the Go release that fixes it is out.
- **GitHub turns off a public repository's schedules** after 60 days without activity. Turn the workflow back on from the Actions tab.

## Go's next release

`go-next.yml` runs `ci.yml` once a day on the newest release candidate of Go's next release, while go.dev lists one (go-ci-actions' [`next-go`](https://github.com/ashtonian/go-ci-actions/blob/main/docs/next-go.md)). From a release until the next one's first candidate it runs nothing.

Every Go job runs on the candidate in place of the release the job names. Four jobs are left out:

- `lint`, whose Go and tools are pinned.
- `quarry-sdk`, which runs no Go.
- The nightly's `quarry-benchmarks` and `vulncheck`.
- `accepted`, since a merge reuses no job that ran on another Go.

A scheduled run selects nothing when the last green one was on the same commit, so a later candidate is checked once `main` moves. `gh workflow run go-next.yml -R ashtonian/quarry` always runs everything.

### When it fails

Its failure is something the candidate changed: a check `go vet` gained, a change to the compiler or the standard library that a test depends on, or a pinned tool that cannot read what the candidate writes. The jobs on the stable release fail the same way the day that release is out, so fix it before then.

1. **Reproduce it** with `GOTOOLCHAIN=<candidate> make <target>`: the failing step's target, on the candidate as go.dev names it (`go1.28rc1`).
2. **Check the fix's branch** with `gh workflow run ci.yml -R ashtonian/quarry --ref <branch> -f go-version=<candidate>`, which runs the same jobs and records nothing for a merge.

A defect in a dependency is fixed there, and the job stays red until quarry requires the fixed release.

## How CI fetches quarry's modules

Every `ci.yml` run sets `GOPRIVATE` to `github.com/ashtonian/quarry`, so its jobs fetch quarry's own modules straight from their tags on GitHub, with `git` over anonymous HTTPS. A version requested before its tag existed stays not found in proxy.golang.org and sum.golang.org until their negative cache expires, and a push can require versions tagged moments before.

`go.sum` and `go.work.sum` still hold their checksums, and every other module goes through the proxy and the checksum database. The release checks set `GOPRIVATE` empty and serve the candidates they build from a file proxy.

## Repository settings

On a new repository, set the Actions policy, the fork approval and the action pinning before attaching a runner. The repository is public, and an attached runner takes whatever job the settings of that moment let through. Create the `npm` environment before the first push that brings the workflows to `main`.

| Setting | Value | Without it |
|---|---|---|
| Runners labelled `arc-quarry` | Linux amd64 with Docker, Go's build cache and the artifact storage | Every job but `test-darwin` and `publish` waits for a runner. `.github/actionlint.yaml` lists the label: a job on one neither listed there nor hosted by GitHub fails `make lint` with `label "…" is unknown` |
| Secret `CI_ARTIFACT_ENDPOINT` | The artifact storage's origin | `accepted`, the benchmarks and the SDK's retained package fail to store their artifacts |
| Secret `PRIVATE_REFERENCE_PATTERNS` | The patterns ([Private references](documentation-checks.md#private-references)) | `scope` fails, and every job after it is skipped |
| Secret `RELEASE_PLEASE_TOKEN`, variable `RELEASE_PLEASE_AUTHOR` | Optional ([Merging a release](releases.md#merging-a-release)) | release-please uses the job's `GITHUB_TOKEN`, as `github-actions[bot]` |
| Variable `MACOS_CI` | `off` leaves `test-darwin` out | `test-darwin` runs |
| Actions policy | Only the owner as an actor; events `push`, `pull_request`, `workflow_dispatch`, `schedule`, `workflow_call` and `workflow_run` | Anyone's pull request starts a workflow on the self-hosted runners. Without `workflow_run` in it, every `release-pr` run ends in `startup_failure` and the release PR stays as it was last built |
| Fork pull request approval | "Require approval for all external contributors" (Settings → Actions → General) | GitHub asks for approval only on a first contribution by default, so the Actions policy alone keeps a returning contributor's workflow changes off the self-hosted runners |
| Action pinning | "Require actions to be pinned to a full-length commit SHA" (Settings → Actions → General) | A workflow can name an action by a tag or branch, which its owner can move to other code |
| Actions permissions | Actions may create pull requests | `release-pr` fails to open the release PR with `GITHUB_TOKEN` |
| Merge settings | Merge commits, titled by the pull request's title, with an empty message | A merge's subject is not the conventional summary its release note comes from ([Commits](../../CONTRIBUTING.md#commits)) |
| Ruleset on `main` | Requires `Preserve complete validation coverage`, with no bypass actors | A pull request whose jobs failed can merge. A bypass lets any push land on `main` unchecked; `make release-merge` needs none, since CI checks its merge commit on the staging branch first |
| Private vulnerability reporting | Enabled (Settings → Advanced Security) | The link in [SECURITY.md](../../SECURITY.md) takes no report, and a reporter has only public issues |
| Environment `npm` | Deployment branches and tags limited to the branch `main` and the tag pattern `v*`; no required reviewers and no wait timer | The first `publish` job creates it with no rules, and npm then accepts a `publish` job run from any branch. A reviewer or a timer holds the push's run open, and the release PR is neither rebuilt nor merged until it finishes |
| npm trusted publisher | [SDK publication](sdk-publication.md) | `publish` fails to authenticate |

## Dependency updates

Dependabot (`.github/dependabot.yml`) opens one grouped pull request a week per ecosystem, for releases at least seven days old:

| Ecosystem | Directories | Commit prefix |
|---|---|---|
| Go modules | Every module in the repository, the examples included. quarry's own modules are left out: a release raises them together | `chore(deps)` |
| npm | The TypeScript SDK. A `package.json` range is raised, never widened | `chore(deps)`, or `chore(deps-dev)` for development dependencies |
| GitHub Actions | The workflows, and the composite action under `.github/actions`. The owner's own actions skip the cooldown | `ci` |

The configuration names every directory, and `tools/test_ci_dependabot.py` derives each list from the tracked tree: it fails when a module, pnpm project or composite action is missing, or when a listed directory holds none.

### Landing a Dependabot pull request

A Dependabot pull request runs nothing by itself: the Actions policy refuses every run Dependabot starts. That is deliberate. CI runs on self-hosted runners with the repository's secrets, and a dependency update is code from outside the repository.

The owner's push to its branch is what runs CI, since `ci.yml` and `release-notes.yml` admit a pull request Dependabot opened once the owner is the actor. A dispatched run on the branch is no substitute: its checks can pass on the head commit while the pull request stays blocked. For each one:

1. Review the diff: the requirement and lockfile or `go.sum` changes, and the linked release notes. A new dependency, or a module path that changed, needs more care than a version bump.
2. Merge `main` into the branch with a signed merge commit and push it. The push runs CI and the commit check on the pull request, as on any of the owner's.

   ```bash
   gh pr checkout <number> -R ashtonian/quarry
   git fetch origin main
   git merge -S --no-edit origin/main
   git push
   ```

   When the branch already contains `main`, the merge makes no commit and there is nothing to push: wait for `main` to move, or push an empty signed commit, `git commit --allow-empty -S -m "chore: run CI on the dependency update"`.
3. Once `Preserve complete validation coverage` passes, merge with a signed merge commit: `gh pr merge <number> --merge --subject "<title> (#<number>)" --body ""`. The push reuses the pull request run's passing jobs unless `main` has moved since that run ([reusing a pull request's run](#reusing-a-pull-requests-run-on-main)). Dependabot's `chore(deps): …` releases nothing.

Dependabot stops rebasing a pull request once someone else has pushed to it, so keeping the branch current is the owner's from then on. A push of Dependabot's, such as the one `@dependabot recreate` makes, runs nothing: repeat step 2. An update to go-ci-actions moves every pin of one of its actions together; the release targets then fetch the release tools at the new pin.

### Database images

Dependabot does not update the database images, which the Makefile and `ci.yml` pin by digest. To move one, read its tag's current digest from the registry, write it wherever the image is named, and run CI. `make test-ci` fails when two places name the same image at different digests, or name two PostGIS images.

```bash
docker buildx imagetools inspect postgis/postgis:19-3.7 --format '{{.Manifest.Digest}}'
```

## CI on main

Every push to `main` runs one pipeline, the `release-please` workflow. A release commit raises the modules' requirements on one another to the version it releases, which exists only once the workflow has tagged it, so CI on main follows the tagging:

| Job | Needs | Does |
|---|---|---|
| `release-please` | nothing | Creates the releases every merged release PR describes, one run's job at a time |
| `release-sums` | `release-please`, whatever its result | Checks that `go.work.sum` holds the `go.mod` checksums each release commit's tags serve |
| `sdk-release` | `release-please` | Selects the quarry release tagged at the push's commit, and the ones no run can publish |
| `ci` | `release-please`, `release-sums`, `sdk-release`, whatever the last's result | Runs `ci.yml` on the push; after a failed `sdk-release`, as a push that publishes nothing |
| `publish` | `sdk-release`, `ci` | Publishes the selected release's SDK once `ci` has passed ([SDK publication](sdk-publication.md)) |
| `unpublished` | `sdk-release`, whatever else the run did | Fails the run, one error per quarry release no run can publish |
| `published` | `release-sums`, `sdk-release`, `ci`, `publish`, whatever their results | Fails the run when a quarry release is tagged at the push's commit and nothing published it |

Once the run has completed, whatever it concluded, `release-pr.yml` opens or rebuilds the release PR on main's head. `workflow_run` names the workflow by its `name:` and runs only main's copy of `release-pr.yml`, so a change to it takes effect once it is on main.

`tools/test_ci_release_commit.py` holds the pipeline's triggers, concurrency groups and the job and step names the release tools read. `tools/test_ci_job_gates.py` holds when each job runs.

### When a run on main fails

- **The run shows `ci` skipped**: `release-please` or `release-sums` failed. For `release-please`, fix the cause and rerun the failed jobs. For `release-sums`, commit the `go.work.sum` lines its log names in a `chore` pull request; the fix's own push runs CI.
- **`Quarry release not published`**: run the dispatch the error names, or rerun the failed jobs after a failed `ci`, `sdk-release` or `publish` ([SDK publication](sdk-publication.md)).
- **`ci` cancelled, with `Canceling since a higher priority waiting request for ci-push-refs/heads/main exists`**: a later push's `ci` replaced it while it waited, and checks its changes too. Nothing to do.
- **The `release-please` job waits for a long time**: an earlier run's job holds `release-please-tags`. Its `timeout-minutes: 15` ends it, and the next one starts.
- **`unknown revision <dir>/vX.Y.Z` in a CI run**: git found no such tag. Check `git ls-remote --tags origin '<dir>/vX.Y.Z'`; if it is missing, so is the release, and the `release-please` job's log says why.
- **`verifying <module>@<version>/go.mod: checksum mismatch`**: `go.work.sum` holds the checksum of another `go.mod` than the tag serves. The `release-sums` job of the release's run names the lines to commit.
- **`fatal: could not read Username for 'https://github.com'`**: anonymous `git` cannot fetch the repository, which happens only if it is no longer public. The direct fetch then needs git credentials in `ci.yml`'s jobs.
