# Documentation checks

Where each kind of page lives, what `make docs-check` holds the Markdown to, and how to fix what it reports. For anyone changing a README or a page under `docs/`.

## Where a page goes

| Content | Home |
|---|---|
| What a package is, one example, links, and a code map of its files | The package's `README.md` |
| One task, step by step | `docs/guides/` |
| Facts that are looked up: options, struct tags, the grammar, error codes | `docs/reference/` |
| Running quarry: failure modes, limits, observability, trust boundaries | `docs/operations/` |
| How the code, the tests, CI and releases work | `docs/internals/` |
| The API reference | Doc comments, read on [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry) |

- **Every page is in the index.** Add a new page to [`docs/README.md`](../README.md), one line under its kind.
- **State a fact once**, on the page whose reader needs it, and link to it from everywhere else.
- **A module's own pages live in its tree**, such as `sdk/ts/docs/`. The check reads a code span against the module whose tree holds the page, so a provider's configuration is checked only from the provider's directory.
- **A code map closes each package's README:** a table under a heading containing "Code map", one row per Go file, naming what the file declares.

## What the check holds

`make docs-check` runs [doccheck](https://github.com/ashtonian/ci/tree/main/doccheck), at the release `DOCCHECK` pins, over every module's Markdown, in the workspace or kept out of it:

| Check | Rule |
|---|---|
| Identifiers | Each Go identifier a code span names resolves against the module's exported API |
| Links | Each relative link names a file or directory, and its anchor a heading |
| Code maps | Each path in a code map names a file or directory |
| Files listed | Every Go file that declares something is in its package's code map |
| Exports named | Every exported name appears in a code span or code block of the module's Markdown |
| Options tabled | Every option is named in a table row outside a code map |

The last three apply to a module that opts in with `"reverse": true` in the allow list, `.doccheck.json`. The list is keyed by module directory, `.` for quarry. Every entry needs a reason, and an entry that matches nothing is a finding.

It then holds quarry's rendered tables to the code:

- **The operator, option and error tables** (`TestDocTables`, in `internal/apitest/wire`).
- **The capability matrix** (`TestCapabilityMatrix`), which needs no database.

Commands are held by the self-tests (`make test-ci`): each `./` package of a `go` command names a directory below the repository root or the document's own.

## Fixing a finding

- **`X names nothing M declares`**: rename the reference to the identifier's current name, or drop it.
- **`link …: … does not exist`** or **`has no heading or anchor`**: the target or its heading moved. Anchors are GitHub's: the heading's text lowercased, punctuation dropped, spaces as hyphens.
- **`code map entry …: no such file`**: the file was renamed, split or removed. Update the row.
- **`… code map does not list it`**: add a row naming the file to the nearest README's code map.
- **`… is exported and no Markdown names it`**: name it in its file's code map row, or on the guide or reference page that covers it.
- **`… is an option no table row names`**: add a row to the [option table](../reference/options.md) its builder's page holds.
- **A rendered table differs from the code**: the table sits between `<!-- BEGIN rendered … -->` and `<!-- END rendered … -->`. Change the code, then run the command the `BEGIN` line names.

Move a check's target when a page moves. Do not allow a finding to make a page pass.

## Private references

This repository is public. Docs, comments, tests, fixtures and tooling describe code outside it generically ("a downstream consumer", "any server built on quarry") and cite only this repository's files and public modules. An "Imported by" line lists this repository's packages.

CI's change-scope job runs go-ci-actions' [`private-references`](https://github.com/ashtonian/go-ci-actions/blob/main/docs/private-references.md). It fails on any tracked text line or path matching a pattern in the `PRIVATE_REFERENCE_PATTERNS` Actions secret:

- **The patterns** are one POSIX extended regular expression per line, matched case-insensitively, `#` lines ignored.
- **They stay in the secret** because they name what they guard. The check reports only `path:line`, or `tracked path #N` for a path.
- **Without the secret** the check fails.

Run it locally with a file of the same patterns, kept outside the repository:

```bash
python3 "$(make -s release-tools)/lib/private_references.py" ~/path/to/private-patterns
```

To change the patterns, replace the secret (`gh secret set PRIVATE_REFERENCE_PATTERNS -R ashtonian/quarry < patterns`).
