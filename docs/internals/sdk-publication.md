# SDK publication

How `@ashtonian/quarry` reaches npm: what a publication checks, what the package's README carries, which dist-tag it takes, how it waits for the registry, and what to do when a step fails. For maintainers publishing a release or registering a package name.

## What a publication runs

The `release-please` workflow publishes `@ashtonian/quarry` from a stable quarry release tag, `vX.Y.Z`, on main.

1. **The SDK's checks, at the tag.** They are the ones CI's `quarry-sdk` job runs, from the same composite action (`.github/actions/quarry-sdk-checks`):
   - On Node.js 22.13.0, the engines floor: `make test-quarry-sdk` (type checks, lint, tests and corpora, then the build), `make quarry-sdk-registry-check` and `make quarry-sdk-release-check`.
   - On the newest LTS: `pnpm test` in `sdk/ts` and `make quarry-sdk-release-check` again.
2. **Version agreement.** The tag, the release manifest and the SDK package must agree on the version.
3. **The packed consumer** is verified, and the exact tarball retained, before publishing.
4. **Publication**, with the [dist-tag](#the-dist-tag) chosen for the version.
5. **Registry consumption**, once the registry [serves the version](#waiting-for-the-registry).

None of the checks needs Go or the workspace, so a push's publication and a dispatch's check the same things, whatever CI did on the commit.

Repeating a publication accepts an existing registry version only when its package integrity matches: `tools/check-quarry-sdk-registry.mjs needs-publish` reads npm's version document (`/@ashtonian%2Fquarry/X.Y.Z`), with a 30-second request deadline.

Publications run one at a time, none cancelled, in the job-level concurrency group `quarry-sdk-publish` with `queue: max`, so each reads `latest` after the one before it has published.

## The packed README

`sdk/ts/README.md` links the repository's documentation by relative path, which a checkout and GitHub resolve and a registry's page for the package cannot. So the package carries a README whose links are absolute, at the release's tag: a reader on npm reaches the pages of the version they installed.

`pnpm pack` runs the package's `prepack` script, `node scripts/pack-readme.js stage`, which rewrites `README.md`, and then `postpack`, `node scripts/pack-readme.js restore`, which puts the original back. Every pack of a tag runs both, so the tag packs to the same bytes wherever it is packed.

| The README links | The packed README names |
|---|---|
| A file, such as `../../docs/guides/typescript-queries.md#sorting` | `https://github.com/ashtonian/quarry/blob/vX.Y.Z/docs/guides/typescript-queries.md#sorting` |
| A directory, such as `../../examples/server/` | `https://github.com/ashtonian/quarry/tree/vX.Y.Z/examples/server` |
| An image | `https://raw.githubusercontent.com/ashtonian/quarry/vX.Y.Z/…`, the file's bytes |
| An address with a scheme, or a heading of the README itself | The same address |

- **What is read:** the destinations of Markdown links and images, reference definitions, and the `href` and `src` of HTML elements. Code spans and fenced blocks are left as written.
- **Where the addresses come from:** `repository` in `sdk/ts/package.json` names the repository and the package's directory in it, and the tag is `v` and the package's `version`, which a release sets.
- **Between releases** the version is the last release's, so a pack from `main` names that tag, where a page added since does not exist. Only a release's tag is published.
- **What holds it:** `pnpm test` packs the real README (`scripts/pack-readme.test.js`), and `make quarry-sdk-release-check` packs as the publication does and reads the installed README: no relative address, and every address in the repository at the version's tag.

When a pack fails on the README:

- **`pack-readme: README.md links what a packed README cannot name: …`**: each line names a link and why: it names nothing in the repository, leaves the repository, or starts at the repository's root. Correct the link in `sdk/ts/README.md`; nothing was rewritten.
- **`pack-readme: package.json: repository …`**: `repository.url` is not the GitHub repository or `repository.directory` is not `sdk/ts`. Correct `sdk/ts/package.json`.
- **`README.md` is left rewritten in the working tree**: a pack failed after `prepack`. The original is in `sdk/ts/node_modules/.cache/pack-readme/README.md`; `node scripts/pack-readme.js restore` in `sdk/ts` puts it back, and so does the next pack before it rewrites.
- **A JSON syntax error** from `make quarry-sdk-release-check`, or from a registry step reading `pack.json`: a lifecycle script wrote to stdout, which `pnpm pack --json` prints ahead of its document. `scripts/pack-readme.js` writes to stderr alone; keep any script added beside it to the same.

## The dist-tag

`pnpm publish` moves the `latest` dist-tag to whatever it publishes unless told otherwise. So before publishing, `tools/check-quarry-sdk-registry.mjs dist-tag` reads the package's dist-tags and chooses the tag the publication takes, by semver precedence, so that no dist-tag ever moves back to an older version. It reads `/-/package/@ashtonian%2Fquarry/dist-tags`, which npm's CDN does not cache, with a 30-second request deadline.

| Version to publish | dist-tag |
|---|---|
| Above `latest`, including the release of a pre-release `latest` | `latest` |
| Below `latest`, and above its line's `release-<major>.<minor>` or with no such tag yet | `release-<major>.<minor>`, such as `release-0.19`. npm refuses a tag that reads as a semver range, such as `v0.19` |
| Below `latest` and below its line's tag (a lower patch published after a higher one) | `backfill`, a fixed name nothing installs by; it points at the last such publication and means nothing else |
| The version `latest` or its line's tag names | None: the step fails, since that version is published already |
| A pre-release | None: the step fails, `publication is stable-only: X.Y.Z-… is a pre-release` |

A registry that does not answer, or names no `latest`, fails the step and nothing is published. A name npm does not hold is registered first ([The npm package](#the-npm-package)).

Publication is stable-only, and three places refuse a pre-release:

- `sdk-release` refuses a pre-release tag, which `unpublished` reports with `publication is stable-only` and no dispatch to try.
- `Validate release selection` refuses a pre-release tag or GitHub release before the build.
- The dist-tag decision refuses a pre-release version.

## Waiting for the registry

npm scans packages before making them installable, so successful publication can precede availability by several minutes, and availability is not one fact. Each client resolves a version from its own form of the package metadata, which npm's CDN caches per form (`cache-control: public, max-age=300`, `vary: accept`):

| Client | Reads |
|---|---|
| pnpm 12 | The abbreviated document (`Accept: application/vnd.npm.install-v1+json; q=1.0, application/json; q=0.8, */*`) |
| npm 12 | The full one (`Accept: application/json`) |

The version document is not cached at all. A probe of one form says nothing about another, so readiness is the consumer's own installation.

- **The `wait` step** (`tools/check-quarry-sdk-registry.mjs wait`) runs the `pnpm add` the consumer check runs, from a new project, store and metadata cache each attempt, until it installs the exact version. Then npm's version document must name the bytes pnpm locked, and those must be the retained package's.
- **The consumer check** (`tools/check-quarry-sdk-release.sh --registry X.Y.Z`) installs through the same code and retries as well, since a cached copy can still lag the one the wait read.

### What is retried

Both retry only pnpm's reports that the registry view it read lacks the version:

- `ERR_PNPM_NO_MATCHING_VERSION` (npm's `ETARGET`);
- a 404 for the package metadata or the tarball (npm's `E404`);
- a version document not found after pnpm installed.

The pause starts at 5 seconds and doubles to 30. No attempt starts after the bound, so a version that never appears fails once the attempt running at the bound ends.

Every other failure stops at once: authentication and other HTTP errors, malformed metadata, integrity mismatches, consumer failures, and a `pnpm add` still running after 5 minutes. Neither step republishes the package.

Each retry is logged as `@ashtonian/quarry@X.Y.Z: not installable from https://registry.npmjs.org/ yet (pnpm add exited with status 1 (ERR_PNPM_…)); retrying in N s`, with pnpm's own output above it.

### Variables

| Variable | Default | Description |
|---|---|---|
| `QUARRY_SDK_REGISTRY_WAIT_SECONDS` | `900` | Whole seconds the `wait` step retries installing the published version before it fails; npm's processing time. In the workflow, the step's `timeout-minutes: 16` stops it beyond that |
| `QUARRY_SDK_REGISTRY_RETRY_SECONDS` | `300` | Whole seconds `check-quarry-sdk-release.sh --registry` retries a version not yet visible; the metadata cache's lifetime. `0` tries once. In the workflow, the step's `timeout-minutes: 10` stops it beyond that |
| `QUARRY_SDK_DIR` | `sdk/ts` | The SDK whose tarball the release check packs and whose TypeScript compilers it runs |

Each install passes pnpm `--ignore-scripts`, the public registry, `--config.fetch-timeout=30000`, `--config.fetch-retries=1` and `--config.minimum-release-age=0`, which admits the version however recently it was published.

## Trusted publishing

Publication uses npm trusted publishing: `pnpm publish` exchanges the `publish` job's OIDC token with npm, so it needs no stored npm token. The job runs on a GitHub-hosted runner, the only kind npm's trusted publishing accepts.

Configure the trusted publisher in the package's npm settings ([npm's trusted publisher requirements](https://docs.npmjs.com/trusted-publishers/)):

| Setting | Value |
|---|---|
| Repository | `ashtonian/quarry` |
| Workflow filename | `release-please.yml` |
| Environment | `npm` |
| Allowed commands | `npm publish`. npm allows only `npm stage publish` unless told otherwise. `npm dist-tag` can stay off, since the publication itself carries its tag |

- **Only the `publish` job names that environment**, so npm refuses the token of any other job.
- **The environment admits the refs `publish` runs on** ([Repository settings](ci.md#repository-settings)): `main` for a push and for a dispatch that only prepares the package, and the release's `v*` tag for a dispatch that publishes. A `*` matches no `/`, so the other modules' tags, such as `client/vX.Y.Z`, are refused.
- **npm checks none of this when you save it**, and a saved trusted publisher cannot be changed, only deleted and added again.
- **A new one expires unless it publishes within two days**, so add it no earlier than that before a release.

## Publishing from a push or a dispatch

A push publishes the quarry release tagged at its commit once the push's `ci` has passed, whichever run's `release-please` job created the tag ([CI on main](ci.md#ci-on-main)).

A dispatch prepares or publishes a tag already released. By default it writes nothing to the registry and retains the verified package as an artifact of the run:

```bash
gh workflow run release-please.yml -R ashtonian/quarry -f tag=vX.Y.Z
```

- **To publish,** add `--ref vX.Y.Z -f publish=true`. It publishes through the trusted publisher and verifies registry consumption. npm provenance attests the run's own commit, so publication requires that commit to be the release's, which `--ref` selects.
- **A dispatch that publishes nothing** still verifies registry consumption when that exact package already exists.
- **A dispatch creates** no release PR and no GitHub release.

### A release no run published

A release can end without a run that publishes it. A run on main then fails with `Quarry release not published`, naming the dispatch that publishes it:

- **`unpublished`** reports two kinds of release: one at a commit the push brought before its head, whose provenance no run can attest, and one this run's `release-please` job tagged for an earlier push whose own run does not publish it.
  - `sdk-release` asks the Actions API for that commit's runs of `release-please.yml`, and refuses the release unless one published it, is queued or is in progress.
  - That publication takes `release-<major>.<minor>` when a newer version is published already, so `latest` stays on the newer one.
- **`published`**, the last job of every push's run, reports a release tagged at the push's commit that neither the run's `publish` nor anything before it published. It reads the remote's tags as they are then.

The guide to go-ci-actions' release tools lists [every state of a run and what it means](https://github.com/ashtonian/go-ci-actions/blob/main/docs/release-please/operations.md#release-workflow-runs).

### The retained tarball

Never change an existing tag or overwrite a published version: on an integrity mismatch, inspect the retained tarball and the registry version.

A retained tarball is in the artifact storage, which `gh run download` does not read, and there is no command here that fetches it.

- **Access:** read access to the storage's S3 API, from whoever runs the storage, and the `s3://…` address in the summary of the run whose `publish` job retained it.
- **Contents:** a ZIP holding `ashtonian-quarry-X.Y.Z.tgz`, `pack.json` and `source-commit.txt`. Check it against the SHA-256 in the same summary.
- **Retention:** at most 90 days. `gh workflow run release-please.yml -R ashtonian/quarry -f tag=vX.Y.Z` retains a new one.

## When a registry step fails

- **`… not installable from https://registry.npmjs.org/ within 900 s (N attempts; last: …); inspect npm processing/review status before retrying acceptance`** (the `wait` step): npm has not made the version installable. Check the package's page and the publisher's npm notifications for a held or rejected version. Once a fresh `pnpm add @ashtonian/quarry@X.Y.Z` installs it, rerun the failed jobs or dispatch the tag (`publish=false` accepts the existing version).
- **`… within 300 s …`** (the consumer step, after `wait` passed): a cached copy of the metadata or tarball lagged past its lifetime. Rerun the failed jobs; the `wait` step passes at once and the consumer retries again.
- **`installing @ashtonian/quarry@X.Y.Z from …: pnpm add exited with status 1 (ERR_PNPM_…)`**: a failure that is not a missing version, such as `HTTP status client error (403 Forbidden)` or a 5xx from the registry; pnpm's output above it says which. Nothing was retried. Rerun once the registry answers.
- **`… published version has different bytes`**: the registry's version is not the retained tarball. Inspect the retained tarball and the registry version; do not change an existing tag or overwrite a published version.
- **`TS2305: Module '"@ashtonian/quarry"' has no exported member …`** from `check-quarry-sdk-release.sh --registry` on an older release: the consumer program exercises the current SDK's API. Run that release tag's own `tools/check-quarry-sdk-release.sh` against its SDK instead.
- **`relative address in the packed README: …`** from the same check on a release before the packed README's links were absolute: that release's README carries relative links. Run that release tag's own `tools/check-quarry-sdk-release.sh` against its SDK instead.
- **On authentication failure** in `Publish with npm trusted publishing`: the package's trusted publisher does not name repository `ashtonian/quarry`, workflow `release-please.yml` and environment `npm`, each exactly. Correct it in the package's npm settings, then rerun the failed jobs.

## The npm package

`@ashtonian/quarry` holds two versions with no code, which registered its name: `0.0.0-placeholder`, published from the owner's account and deprecated, and `0.0.0-stage`, which npm added at that publication. Every other version is a release the `publish` job published through the trusted publisher, with provenance. The first is 0.39.0; the releases before it are not on npm.

### Registering a new name

npm accepts a trusted publisher only for a package that exists. So a name the registry does not hold, such as a renamed package's or a fork's, starts with one version published by hand. That version has no provenance, which only a workflow run can attest, so it is a placeholder and never a release.

Until the name exists, each release's run on main ends red: `publish` retains the verified tarball, then fails at `Choose the dist-tag` with `registry returned HTTP 401 for …/dist-tags; a first publication is the owner's`, and `published` fails after it.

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
