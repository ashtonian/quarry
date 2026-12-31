#!/usr/bin/env python3
"""Select the release checks a change requires, from go-ci-actions scope's result.

Each release check reads only its module's tree, its own script and the trees
of the modules it archives beside its own, with every other dependency, and the
archive tool the Makefile pins, at the version pinned, so a change runs the
checks of the module trees it touches. The scope selects the jobs; this narrows
the modules job to those checks and drops it when none is selected.

It also writes what each job checks for acceptance: the scope's selection,
with the modules job's release checks in place of what the scope cannot see. On
a merge push it computes the same from the scope's measurement against the
merge's first parent, as the pull request's run measured it, and the push
reuses a job only when that covers its own. When that run checked the head
merged into an older trunk commit, because another merge landed first, it
computes the same of what differs between the two trees and of the change
since that commit.
"""
import json
import os
from pathlib import Path

# The lint toolchain's inputs. The lint job lints every package with them and
# the quarry-example job its examples; no release check lints.
LINT_CONFIG = (".lint-overlay.json", ".lint-toolchain.lock.json", "tools/lint-toolchain")
# quarry's tree: the repository, less what OUTSIDE lists.
ROOT = ""
# Shared build files, workflows and tooling: part of no module's tree, so a
# change to one that no check names runs every check.
OUTSIDE = (".github/", "tools/", ".release-please-manifest.json", "Makefile", "go.work", "go.work.sum",
           "release-please-config.json")
# The release-please action's check-config command, a step of its own in the
# modules job; make release-config-check runs it from a clone.
CONFIG_CHECK = "release-config-check"
# The checks in the order the modules job runs them, with the trees each
# reads. All but CONFIG_CHECK are make targets.
CHECKS = {
    # The configuration, and each file a release writes a version into.
    CONFIG_CHECK: ("release-please-config.json", "go.mod", "client/go.mod", "client/quarryclient/go.mod",
                   "examples/server/go.mod", "examples/sqlc/go.mod", "internal/observertest/go.mod", "internal/pgxconn/go.mod",
                   "quarrycrdb/go.mod", "quarryotel/go.mod", "quarrypgx/go.mod", "quarryprom/go.mod", "quarryslog/go.mod",
                   "quarrysql/go.mod", "internal/backend/release.go", "internal/pgxconn/contract.go",
                   "quarrycrdb/contract.go", "quarryotel/release.go", "quarrypgx/contract.go", "quarrysql/contract.go",
                   "sdk/ts/package.json"),
    "quarry-release-check": (ROOT, "tools/check-quarry-release.sh"),
    "quarry-client-release-check": ("client/", "tools/check-quarry-client-release.sh"),
    "quarryclient-release-check": ("client/quarryclient/", "tools/check-quarryclient-release.sh"),
    # The documentation check reads every module's Markdown, API and comments,
    # the workspace's and those kept out of it, and its allow list.
    "docs-check": (ROOT,),
    # Each published module's exported API against its last release's, which
    # it reads from their Go source and requirements alone (ENDINGS).
    "api-check": (ROOT, "tools/ci_api_check.py", "tools/ci_api_surface.go"),
    # The memory each compile and link of the published modules takes. It
    # follows from every module's Go source, and names only its script: a
    # forced build of everything takes about five minutes of a runner, one
    # more row type moves a compile's peak a little, and the bound leaves
    # room, so a change to the source leaves it to the runs at full scope,
    # the nightly's among them.
    "compile-memory": ("tools/ci_compile_memory.py",),
}
# Modules nested in another module's directory are not part of its archive,
# and prose at the root is in quarry's but read by none of its tests.
NESTED = {
    "quarry-release-check": ("client/", "examples/server/", "examples/sqlc/", ".doccheck.json", "CONTRIBUTING.md",
                             "SECURITY.md"),
    "quarry-client-release-check": ("client/quarryclient/",),
    # The example modules are published at no version.
    "api-check": ("examples/server/", "examples/sqlc/"),
}
# The files a check reads of its module trees, by how their names end, where
# that is not every file.
ENDINGS = {"api-check": (".go", "go.mod", "go.sum")}
# Modules a check archives from the working tree beside its own, since its
# module requires them at the version they release with it: each tree, and
# the modules nested in it, which that archive does not hold.
ARCHIVED = {
    "quarry-release-check": {"client/": ("client/quarryclient/",)},
    "quarryclient-release-check": {"client/": ("client/quarryclient/",)},
}
# What no release check reads: the scripts only their own job runs (the
# benchmarks', the database servers', the pnpm contract's and the SDK's), and
# the lint toolchain's inputs.
UNCHECKED = ("tools/bench-quarry.sh", "tools/db-up.sh", "tools/check-pnpm", "tools/check-quarry-sdk-", *LINT_CONFIG)
JOBS = ("test", "test-darwin", "quarry-postgres", "quarry-cockroach", "quarry-example", "quarry-sqlc", "quarry-sdk",
        "modules", "lint")


def holds(tree, path):
    """Whether a tree, a directory's or one file's path, holds path."""
    if tree == ROOT:
        return not path.startswith(OUTSIDE)
    return path.startswith(tree) if tree.endswith("/") else path == tree


def reads(check, path):
    for tree, nested in ARCHIVED.get(check, {}).items():
        if path.startswith(tree) and not path.startswith(nested):
            return True
    if path.startswith(NESTED.get(check, ())):
        return False
    endings = ENDINGS.get(check)
    if endings and holds(ROOT, path) and not path.endswith(endings):
        return False
    return any(holds(tree, path) for tree in CHECKS[check])


def release_checks(paths):
    """The release checks whose inputs changed; every one when unsure."""
    if paths is None:
        return list(CHECKS)
    selected = set()
    for path in paths:
        if path.startswith(UNCHECKED):
            continue
        owners = [check for check in CHECKS if reads(check, path)]
        if not owners:
            return list(CHECKS)
        selected.update(owners)
    return [check for check in CHECKS if check in selected]


def plan(jobs, paths):
    """The jobs to run and release checks to make, from the scope's jobs and changed paths."""
    unknown = set(jobs) - set(JOBS)
    if unknown:
        raise ValueError("scope selected jobs ci.yml does not define: " + " ".join(sorted(unknown)))
    checks = release_checks(paths)
    selected = set(jobs)
    if not checks:
        selected.discard("modules")
    return [job for job in JOBS if job in selected], checks


def selections(jobs, checks, scope_selections):
    """What each job checks: the scope's selection, except the modules job's release checks."""
    return {job: checks if job == "modules" else scope_selections[job] for job in jobs}


def measure(scope_jobs, paths, scope_selections):
    """The jobs, release checks and selections of one scope measurement."""
    jobs, checks = plan(scope_jobs, paths)
    return jobs, checks, selections(jobs, checks, scope_selections)


def listed_paths(listing):
    """The paths in a scope file listing, or None without one (a full run)."""
    if not listing:
        return None
    return [line for line in Path(listing).read_text().splitlines() if line]


def changed_paths(env):
    """The scope's changed paths, or None for a full run."""
    if env["SCOPE_FULL"] == "true":
        return None
    return listed_paths(env.get("SCOPE_FILES"))


COMPACT = {"separators": (",", ":")}


def remeasure(scope_selections, listing):
    """The selections of another of the scope's measurements, as acceptance reads them, or "" without one."""
    if not scope_selections:
        return ""
    scope = json.loads(scope_selections)
    _, _, chosen = measure(list(scope), listed_paths(listing), scope)
    return json.dumps(chosen, **COMPACT)


def main():
    env = os.environ
    scope_selections = json.loads(env.get("SCOPE_SELECTIONS") or "{}")
    jobs, checks, chosen = measure(json.loads(env["SCOPE_JOBS"]), changed_paths(env), scope_selections)
    targets = [check for check in checks if check != CONFIG_CHECK]
    # The scope's parent measurement selects the jobs the pull request's run did.
    parent = remeasure(env.get("SCOPE_PARENT_SELECTIONS"), env.get("SCOPE_PARENT_FILES"))
    tested = remeasure(env.get("SCOPE_TESTED_SELECTIONS"), env.get("SCOPE_TESTED_FILES"))
    tested_parent = remeasure(env.get("SCOPE_TESTED_PARENT_SELECTIONS"), env.get("SCOPE_TESTED_PARENT_FILES"))
    message = "jobs: " + (" ".join(jobs) or "none") + "; release checks: " + (" ".join(checks) or "none")
    print(message)
    with open(env["GITHUB_OUTPUT"], "a") as output:
        output.write(f"jobs={json.dumps(jobs, **COMPACT)}\n"
                     f"checks={' '.join(targets)}\nconfig-check={str(CONFIG_CHECK in checks).lower()}\n"
                     f"selections={json.dumps(chosen, **COMPACT)}\nparent-selections={parent}\n"
                     f"tested-selections={tested}\ntested-parent-selections={tested_parent}\n")
    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(summary, "a") as output:
            output.write(message + "\n")


if __name__ == "__main__":
    main()
