# Releases

How a release is cut, what the API compatibility check compares, how the release configuration is laid out, and how to merge a release. For maintainers.

## How a release is cut

quarry's ten modules and the TypeScript SDK release together at one version.

- **Tags.** quarry itself is tagged `vX.Y.Z`. Every module below the root is tagged with its directory as the prefix, as Go expects: `quarrypgx/vX.Y.Z`, `client/quarryclient/vX.Y.Z`.
- **Versions** follow [semantic versioning](https://semver.org). While the modules are at `v0`, a minor version may change their API. Each module's `CHANGELOG.md` lists what changed.
- **[release-please](https://github.com/googleapis/release-please) cuts the releases** from [Conventional Commits](https://www.conventionalcommits.org) on main. `feat` raises the minor version and `fix` the patch. A breaking change (`feat(quarrypgx)!: …`) raises the minor version while the modules are at `v0`.
- **One release pull request** raises every version the release moves. Merging it tags the modules, writes their changelogs, publishes a GitHub release per module and, through the [SDK's publication](sdk-publication.md), the npm package.

The workflows run release-please through go-ci-actions' `release-please` action. Its [guide](https://github.com/ashtonian/go-ci-actions/blob/main/docs/release-please/README.md) is the reference for how it reads history, every check it makes and every error it prints. The stock `release-please-action` cannot load its plugins and refuses this configuration.

## Compatibility

`make api-check` compares the API of every module an application can import with the module's last release.

- **The modules** are the ones `.release-please-manifest.json` lists outside an `internal` directory.
- **The last release** is the highest release tag `HEAD` holds for the module, at a major version its module path can carry.
- **Each side is built in its own workspace**, the release's tree and the working tree: a provider is compared as built on the quarry it released with and on the quarry of the change.

What an incompatible change does depends on the module's major version:

- **At `v0`** a module promises no compatibility. The check lists its incompatible changes and passes: the list is what the next release breaks, which the commits that make those changes mark as breaking ([Commits](../../CONTRIBUTING.md#commits)).
- **From `v1`** the check fails on any incompatible change. Go gives a module one import path per major version, so the change is restored, or released as a new major version at a `/vN` module path.

### What is compared

The comparison is [apidiff](https://pkg.go.dev/golang.org/x/exp/cmd/apidiff)'s, at the commit the Makefile pins (`APIDIFF`), of two sets of packages:

- **Each package of the module an application can import**, one at a time: not a package under an `internal` directory, a command, or a package of a module nested in the module's directory. A package the working tree no longer has is an incompatible change.
- **Each internal package with a type those packages export**, for the changes to those types alone. An application cannot import `internal/engine`, but it holds the package's types: `quarry.Target` is an alias of one.

apidiff compares a type of another package by its name, so on its own it passes a change to such a type. `tools/ci_api_surface.go` lists the types the release's packages reach through an alias, a signature, a field, an embedded type, a method, a type argument or a type parameter's constraint, a type with no exported name among them. It stops at a type of a module outside this repository, which is that module's API.

### What it does not see

It reads declarations only. A change of behaviour, of an error's text, of the SQL a builder renders, of the HTTP contract or of the TypeScript SDK passes it.

A type's identity is its package and name, so moving a type the API exports from one internal package to another is an incompatible change to the check.

### When it cannot compare

The check exits 1 when a module breaks the rule above and 2 when it cannot compare:

- **`the checkout is shallow`**: the clone has no history to find the release tags in. CI's `modules` job checks out with `fetch-depth: 0`.
- **`no release tag is reachable from HEAD`**: the clone has no tags, though the manifest records releases. Run `git fetch --tags origin`.
- **`this check no longer reads its tools' output`**: a pin of apidiff, or a Go release, writes output the check does not read. Fix `tools/ci_api_check.py` with it.
  - apidiff exits 0 whatever it finds, so before comparing a module the check compares two trees of a module of its own.
  - It requires exactly the changes between them: a removed package, function and internal package, and a change to each internal type the first tree exports, with none to a type of a module it requires.
  - The message lists what it found beside what it expected.

A clone whose tags are older than the manifest compares with an older release than the last, and the check says so in a line naming both versions. That line is expected on the release pull request, whose manifest names the release it makes; anywhere else, fetch the tags and run it again.

## Release configuration

- **`release-please-config.json`** lists every module under `packages`, keyed by its directory.
- **`.release-please-manifest.json`** holds their released versions.
- **`linked-versions`** releases the ten together. A new module joins at the version the others are at, which the configuration check requires, and its first release is the group's next.
- **`bootstrap-sha`** is the last commit whose changes 0.33.0 holds. release-please reads no further back than it while a module has no GitHub release, so the first release's notes hold what came after 0.33.0 and not the whole history. Once every module has a release, their own release commits are the boundaries and the setting does nothing.
- **`make-latest`** marks quarry's own release, the root module's `vX.Y.Z`, as the repository's latest GitHub release. A release publishes the ten modules' releases in the same second, and GitHub would otherwise mark whichever came last.

### Where a version is written

A release writes the version into each place that names it:

- the modules' requirements on one another;
- the `replace` pins in `go.work`;
- the version constants in the providers and `quarryotel`;
- the requirements of the modules no release publishes: the examples and `internal/observertest`;
- the SDK's `package.json`.

Each such line carries an `x-release-please-version` marker, or sits between `x-release-please-start-version` and `x-release-please-end`, and its file is an `extra-files` entry.

`make release-config-check` simulates a release. CI runs it whenever one of those files changes. It fails on:

- a pin of quarry's version no release would move;
- an entry that holds no version;
- group members at different versions;
- a configuration that would open more than one release PR.

### Previewing and correcting a release

To see the release pull request the current main would produce:

```bash
GITHUB_TOKEN="$(gh auth token)" node "$(make -s release-tools)/release-please/run.mjs" --repo ashtonian/quarry --dry-run
```

- **Editing a release PR's description:** preserve the standalone `---` lines around the component `<details>` blocks. release-please reads the versions to publish from them after the merge.
- **Correcting a released changelog:** edit its section in a `docs` commit, which releases nothing, and the GitHub release's notes to match.

## Merging a release

Merge the release PR with `make release-merge`, never by hand. No CI runs on the release PR by itself, since release-please's token opened it, so the target runs CI on the merge commit it makes before `main` takes it:

1. It checks the release PR, as `make release-pr-check` does alone.
2. It makes and signs the merge of the head it checked onto the `main` it read, and pushes it to `release-merge/<number>`, the release PR's number.
3. That push runs `ci.yml`, in full, since the branch has no green run to measure from. The target waits up to an hour for the run, and for `Preserve complete validation coverage`, the check `main` requires, to pass on that very commit, printing what it waits for as that changes.
4. It pushes the same commit to `main` and deletes the staging branch, in one push. The ruleset takes it because the commit carries its passing check, and the push's CI reuses the staged run's jobs ([reusing a run on main](ci.md#reusing-a-pull-requests-run-on-main)).

A full run takes about 15 to 25 minutes.

- **Run the target again** to keep waiting, or once a failed job's rerun has passed. It lands the merge it staged while that is still the one to release, and stages a new one otherwise.
- **When `release-pr` rebuilds the release PR**, its head moves, and the next run stages the new merge.
- **Stale staging branches are deleted** by a run: that of a merge `main` or the release branch has moved past, and that of any release PR no longer open.
- **The ruleset has no bypass**, so no release lands without CI passing on its merge commit. go-ci-actions' `--skip-ci-check` would be refused here.
- **`RELEASE_MERGE_DRY_RUN=1`** prints the commands instead, and what CI shows on a merge already staged.

### What the target needs and checks

`make release-merge` merges only a head its own check passed. The check fetches main and `release-please--branches--main` as `origin` has them. It fails unless the branch is release-please's own build on main's current head: its commits made and signed by GitHub for release-please's account, changing a version in the manifest, with the `go.work.sum` lines its release requires.

Staging and landing are each one atomic push under a lease on `main`, the release branch and the staging branch. GitHub refuses the whole push if any has moved, so a release never merges with commits its notes do not name.

The target needs:

- push access;
- a git identity with a commit-signing key;
- a `GITHUB_TOKEN` (`gh auth token`'s through make) that can read Actions runs, check runs, commit statuses and `main`'s rules, and open pull requests.

### When it refuses

- **`release PR built from <X>, main is at <Y>; wait for release-pr to rebuild it`**: the `release-pr` workflow rebuilds it once the `release-please` run of main's newest push has finished, CI included. Run the target again then.
- **`release PR is not release-please's build: …`**: someone merged into, pushed to or edited the branch. Rerun the latest `release-pr` run, which rebuilds the branch, or push to main. Never merge such a branch.
- **`release PR's merge does not hold in go.work.sum …`**: main changed a released module's `go.mod` after the release PR was built, or someone edited it. Wait for the next `release-pr` run, or rerun the last one, which writes the lines; never edit the release PR's `go.work.sum`.
- **`CI failed on <commit>: …`**: a job of the staged run failed; the message links the run. Rerun the failed jobs if the code was not at fault, or fix it on `main` in a pull request, which rebuilds the release PR. Run the target again then.
- **`CI has not passed on <commit>, staged on release-merge/<number>, after 3600 s: …`**: the run is queued or still running. Run the target again to keep waiting. `no run of ci.yml on <commit> says anything yet` well after the push means the push started no run: check the Actions policy allows `push` and that `ci.yml`'s `push` trigger names `release-merge/**`.
- **`<commit>, staged on release-merge/<number>, is not the merge to release any more: …`**: `main` or the release branch moved while CI ran, and the target deleted the staging branch. Wait for `release-pr` to rebuild the release PR on main's head, then run the target again.

go-ci-actions' guide covers [the staged merge](https://github.com/ashtonian/go-ci-actions/blob/main/docs/release-please/releasing.md#ci-on-the-staged-merge), [every other refusal](https://github.com/ashtonian/go-ci-actions/blob/main/docs/release-please/operations.md#release-pr-check-and-merge) and a release PR GitHub [leaves unmerged](https://github.com/ashtonian/go-ci-actions/blob/main/docs/release-please/operations.md#release-pr-left-unmerged).

### Running release-please as another account

release-please runs with the job's `GITHUB_TOKEN`, as `github-actions[bot]`. To run it as another account, set the `RELEASE_PLEASE_TOKEN` secret and, in the same change, name the account in the `RELEASE_PLEASE_AUTHOR` repository variable, which the checks compare the release PR's commits with.

Use a GitHub App's account (`<app-slug>[bot]`), which no one signs in as, rather than a user's. An installation token lasts an hour, so the `release-please` and `release-pr` jobs would mint it from the App's key in place of the secret.
