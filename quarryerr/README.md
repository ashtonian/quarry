# quarry/quarryerr

The errors quarry returns and the codes it names them by. An application matches a code with `errors.Is`, reads what the refusal is about from the `Error`, and refuses requests of its own the same way, so a transport answers both alike.

```go
req, err := devices.Table().ParseList(query)
if errors.Is(err, quarryerr.CodeUnknownField) {
	// The request names a field the resource does not declare.
}
var refused *quarryerr.Error
if errors.As(err, &refused) {
	logger.InfoContext(ctx, "request refused",
		slog.String("code", refused.Code),
		slog.Any("field", refused.Details[quarryerr.DetailField]))
}

// An application's own refusal, answered as quarry's are.
err = quarryerr.NewError(quarryerr.CodePatchValueInvalid, "quantity must be at least 1",
	quarryerr.WithPath("/quantity"))
```

Two kinds of refusal reach an application:

- **The request's own:** a request quarry refuses for what the request itself says fails with an `*Error` under one of the catalog's codes.
- **The store's:** a one-row read whose key names no row returns `quarry.ErrNotFound`, and a write the database refuses for a constraint returns a `*ConstraintError`. Neither is an `*Error`. `exchange.Coded` gives each its code (E2101, E2093, E2099, E2100, E2124, E2138), which is how every transport answers them.

Where to read more:

- **[Error codes](../docs/reference/error-codes.md)** tables every code with its HTTP status.
- **[Handle errors](../docs/guides/error-handling.md#failures)** says how each failure that is no request error is answered.
- **The [example](example_test.go)** is compiled and output-checked in the unit suite.

## Where to start

- **API reference:** [pkg.go.dev](https://pkg.go.dev/github.com/ashtonian/quarry/quarryerr). Every exported name's rules are in its doc comment.
- **Everything else:** the [documentation index](../docs/README.md).

## Codes

- **`Code`** and its constants `Code*` (`CodeUnknownField` = E2071, …) are each code's one definition, with its default message. Its HTTP status is the contract's, `exchange.Status`.
- **`Codes`** is the table, sorted: the catalog.
- **A `Code` is an error** (`Error`, `ErrorCode`, `ErrorMessage`, `IsErrorUserFacing`) and the `errors.Is` target an `Error` of its code matches.

## Errors

`Error` holds `Code`, `Message`, `Path`, `Index`, `Details` and `Cause`, and has `ErrorCode`, `ErrorMessage` and `IsErrorUserFacing`. It is built only by `NewError(code, message, opts...)` and its `ErrorOption`s:

| Option | Sets |
|---|---|
| `WithPath` | The patch member's JSON Pointer, and the field it names |
| `WithIndex` | The JSON Patch operation's position |
| `WithField`, `WithParameter` | `Details[DetailField]`, `Details[DetailParameter]` |
| `WithDetail` | Any other `Details` key |
| `WithCause` | The error the refusal wraps |

The `Details` keys are `DetailField`, `DetailParameter`, `DetailRows`, `DetailConstraint`, `DetailAccept`, `DetailCount` and `DetailLimit`. `Details` is absent until an option sets an entry.

### Which field an error names

`Details[DetailField]` names the one field an error is about, as the request named it:

- A filter or sort key as written: a dotted document path whole; a key of a relation predicate's or a document array's element filter by its name there; a scalar array's element condition by the array's name.
- An include, facet or response-field name.
- A relation field.
- For a patch operation, the resource field its path's first token names, while `Path` keeps the whole pointer.

`WithPath` sets both, so a patch error with a path names its field. A path that is no valid pointer, the whole document, or a first token that holds U+0000 or is not valid UTF-8 names none.

An error about a field's name, operator or value names the field. So does one about the shape or size of what the request gave that field: an `$in` that is no array or holds too many members, a document nested too deep, a geo operand, a relation predicate nested too deep.

Errors about the request as a whole name none:

- Body size, JSON syntax and the shape of `$and` / `$or` / `$not` above any field.
- Filter nesting depth, cost and condition counts.
- Operation and sort-key counts.
- A cursor, the copy budget, a schema lookup.
- A JSON Patch operation refused before its path is read, which `Index` alone names.

A list parameter is `Details[DetailParameter]` instead. The unit suite holds every code to the rule (`internal/engine`'s `errors_internal_test.go`) and refuses an `Error` composite literal outside this package (`internal/apitest/build/errorliterals_test.go`).

## Violations and failures

None of these is an `*Error`. [Handle errors](../docs/guides/error-handling.md#failures) says how each is answered.

| Type | What it is |
|---|---|
| `ConstraintError` | A write the database refused for violating a constraint, as its provider classifies it: `Table`, `Kind`, `Key`, `Constraint`, `Columns`, the `Members` a body of the write gave those columns by, the batch row `Index`, the driver's `Err` |
| `ConstraintKind` | `ConstraintUnique`, `ConstraintReference`, `ConstraintCheck`, `ConstraintNotNull`, `ConstraintRange` |
| `ErrConflict` | What a unique violation matches. quarry declares its `ErrConflict` from it |
| `StatementError` | `Table`, `Statement`, `Err`: one statement a resource ran on its provider that failed, named as its stage's observer sees it (`observe.StatementName`) |
| `UnsupportedError` | `Provider`, `Capability`: an operation a provider does not support. It matches `ErrUnsupported`, which quarry declares its `ErrUnsupported` from |
| `CatalogPanicError` | `Provider`, `Value`, `Stack`: a read of the catalog that panicked. It matches `observe.ErrStagePanicked` |
| `DeclarationError` | `Resource`, `Table`, `Declared`, `Database`: a key, unique constraint, relation or database-filled column a resource declares that its table's catalog contradicts |
| `EnumMismatchError` | A column the resource and the catalog declare different enums of |
| `BodyReadError` | `Table`, `Request`, `Err`: a request body that could not be read to its end |

## When matching fails

- **A client sees a code no handler matches:** compare against `Codes()` and the [error codes](../docs/reference/error-codes.md). A code outside the catalog is an application's own and vouches for nothing (`IsErrorUserFacing` is false).
- **`errors.Is` is false against the code of an error known to carry it:** something re-created the error instead of wrapping it with `%w`. `Error.Is` matches by code through `Unwrap` chains only.
- **`errors.As` finds no `*Error` in a write's or a read's error:** the store refused the request, not the parser.
  - A constraint violation is a `*ConstraintError` under the `*StatementError` of the statement that failed (`errors.Is(err, quarryerr.ErrConflict)` for the key or a unique constraint), and a missing row is `quarry.ErrNotFound`.
  - Pass the error to `exchange.Coded` for the code a client is answered with. A NOT NULL or range violation of a column no body of the write fills (`Members` empty) has none and is the server's failure.

**Metrics and logs:** the package writes none. Count refusals by `Error.Code`, a bounded set (`Codes`). Never label a metric by `Message`, `Path` or a `Details` value, which the request chooses.

## Security

- **`Message`** describes the request and is safe to show the caller when its code is in the catalog (`IsErrorUserFacing`).
- **`Cause`** is the error the refusal wraps: a decoder's, a normalizer's or a store's. A `ConstraintError`'s `Err` and a `StatementError`'s `Err` are a driver's. Each can quote a value or a constraint definition the database holds: log them server-side and do not send them to a client.
- **`CatalogPanicError.Stack`** is a stack trace; keep it in logs.

## Code map

| File | Responsibility |
|------|----------------|
| [`doc.go`](doc.go) | The package comment |
| [`code.go`](code.go) | The error codes, and the class (`Class*`) and message of each; no application catalog dependency |
| [`errors.go`](errors.go) | `Error`, `NewError` and its `ErrorOption`s, the `Detail*` keys |
| [`violation.go`](violation.go) | `ConstraintError`, `ConstraintKind` and its constants, `ErrConflict`: a write's constraint violation, as every provider reports it |
| [`failures.go`](failures.go) | `ErrUnsupported`, `UnsupportedError`, `StatementError`, `CatalogPanicError`, `DeclarationError`, `EnumMismatchError`, `BodyReadError`: the failures a resource's requests and a provider's catalog check return that are no request error, declared here so the root package, its providers and the packages between them (`internal/engine`, `internal/backend`, `internal/pgxconn`) share one type for `errors.As` |
| [`example_test.go`](example_test.go) | The output-checked example: an error built with a path and a detail, wrapped, and matched by its code |

- **Imports.** `internal/coretext` (JSON Pointer syntax and the text check `WithPath` reads a pointer by) and `quarry/observe` (`ErrStagePanicked`, which a `CatalogPanicError` matches). It imports nothing of quarry's type model (`quarry/core`): a program that only handles quarry's errors links none of it. `quarry/observe` imports `github.com/ashtonian/pkg/gowalker`, so a program that links this package links that module too.
- **Tests.** The package's own test is its example. The catalog is held to `testdata/error_codes.json`, the list the TypeScript SDK and the Go client read, by `internal/apitest/wire/errors_test.go` and by `client`'s `TestCodes_AreTheServersCatalog`, which parses [`code.go`](code.go) from disk. `exchange`'s tests hold every code to an HTTP status.
- **State.** None beyond the catalog, which is read-only after initialisation.
