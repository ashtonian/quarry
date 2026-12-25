# quarry/quarryerr

## Overview

The errors quarry returns and the codes it names them by. A request quarry refuses for what the request itself says fails with an `*Error` under one of the catalog's codes, and what the store answers (a key no row has, a constraint) takes its code from `exchange.Coded`. An application matches the code with `errors.Is`, reads what the refusal is about from the `Error`, and refuses requests of its own the same way, so a transport answers both alike.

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

A request quarry parses is refused with an `*Error`. What the store refuses is not: a one-row read whose key names no row returns `quarry.ErrNotFound`, and a write the database refuses for a constraint returns a `*ConstraintError`. `exchange.Coded` gives each of those its code (E2101, E2093, E2099, E2100, E2124), which is how every transport answers them.

The [error guide](../docs/reference/http-requests.md) tables every code with its HTTP status and says how each failure that is no request error is answered. The focused [example](example_test.go) is compiled and output-checked in the unit suite.

The package imports `internal/coretext` (JSON Pointer syntax and the text check `WithPath` reads a pointer by) and `quarry/observe` (`ErrStagePanicked`, which a `CatalogPanicError` matches), and nothing of quarry's type model (`quarry/core`): a program that only handles quarry's errors links none of it.

## Configuration

None.

## External Dependencies

None of its own: it imports the standard library and the two quarry packages above. `quarry/observe` imports `github.com/ashtonian/pkg/gowalker`, so a program that links this package links that module too.

## API

Codes:

- `Code` and its constants `Code*` (`CodeUnknownField` = E2071, …: each code's one definition, with its default message; its HTTP status is the contract's, `exchange.Status`).
- `Codes` (the table, sorted: the catalog).
- A `Code` is an error (`Error`, `ErrorCode`, `ErrorMessage`, `IsErrorUserFacing`) and the `errors.Is` target an `Error` of its code matches.

Errors:

- `Error` (`Code`, `Message`, `Path`, `Index`, `Details`, `Cause`; `ErrorCode`, `ErrorMessage`, `IsErrorUserFacing`), built only by `NewError(code, message, opts...)` and its `ErrorOption`s:
  - `WithPath` (the patch member's JSON Pointer, and the field it names).
  - `WithIndex` (the JSON Patch operation's position).
  - `WithField`, `WithParameter`.
  - `WithDetail` (any other `Details` key).
  - `WithCause`.
- `DetailField` / `DetailParameter` / `DetailRows` / `DetailConstraint` / `DetailAccept` / `DetailCount` / `DetailLimit` (the `Details` keys; `Details` is absent until an option sets an entry).
- `Details[DetailField]` follows the field rule below.

Violations:

- `ConstraintError` (a write the database refused for violating a constraint, as its provider classifies it: `Table`, `Kind`, `Key`, `Constraint`, `Columns`, the `Member` a body of the write leaves without a value where its column takes no NULL, the batch row `Index`, the driver's `Err`).
- `ConstraintKind` (`ConstraintUnique`, `ConstraintReference`, `ConstraintCheck`, `ConstraintNotNull`).
- `ErrConflict` (which a unique one matches; quarry declares its `ErrConflict` from it).

Failures:

- `StatementError` (`Table`, `Statement`, `Err`: one statement a resource ran on its provider that failed, named as its stage's observer sees it, `observe.StatementName`).
- `UnsupportedError` (`Provider`, `Capability`: an operation a provider does not support, matching `ErrUnsupported`, which quarry declares its `ErrUnsupported` from).
- `CatalogPanicError` (`Provider`, `Value`, `Stack`: a read of the catalog that panicked, matching `observe.ErrStagePanicked`).
- `DeclarationError` (`Resource`, `Table`, `Declared`, `Database`: a key, unique constraint, relation or database-filled column a resource declares that its table's catalog contradicts).
- `EnumMismatchError` (a column the resource and the catalog declare different enums of).
- `BodyReadError` (`Table`, `Request`, `Err`: a request body that could not be read to its end, no `*Error`).
- The [error guide](../docs/reference/http-requests.md) says how each is answered.

The field rule: `Details[DetailField]` names the one field an error is about, as the request named it:

- A filter or sort key as written (a dotted document path whole; a key of a relation predicate's or a document array's element filter by its name there; a scalar array's element condition by the array's name).
- An include, facet or response-field name.
- A relation field.
- For a patch operation the resource field its path's first token names, while `Path` keeps the whole pointer.

`WithPath` sets both, so a patch error with a path names its field; a path that is no valid pointer, the whole document, or a first token that holds U+0000 or is not valid UTF-8 names none.

An error about a field's name, operator or value names the field. So does one about the shape or size of what the request gave that field (an `$in` that is no array or holds too many members, a document nested too deep, a geo operand, a relation predicate nested too deep).

Errors about the request as a whole name none:

- Body size, JSON syntax and the shape of `$and` / `$or` / `$not` above any field.
- Filter nesting depth, cost and condition counts.
- Operation and sort-key counts.
- A cursor, the copy budget, a schema lookup.
- A JSON Patch operation refused before its path is read, which `Index` alone names.

A list parameter is `Details[DetailParameter]` instead. The unit suite holds every code to the rule (`internal/engine`'s `errors_internal_test.go`) and refuses an `Error` composite literal outside this package (`internal/apitest/build/errorliterals_test.go`).

## Build and test

From the quarry module directory:

```sh
go test -tags unit ./quarryerr/
```

The package's own test is its example. The catalog is held to `testdata/error_codes.json`, the list the TypeScript SDK and the Go client read, by `internal/apitest/wire/errors_test.go` and by `client`'s `TestCodes_AreTheServersCatalog`, which parses [`code.go`](code.go) from disk; `exchange`'s tests hold every code to an HTTP status.

## Operations

- *Health*: nothing to probe; the package holds no state beyond the catalog, which is read-only after initialisation.
- *Metrics and logs*: none of its own. Count refusals by `Error.Code`, a bounded set (`Codes`); never label a metric by `Message`, `Path` or a `Details` value, which the request chooses.

*Failure modes*:

- A client sees a code no handler matches: compare against `Codes()` and the [error guide](../docs/reference/http-requests.md); a code outside the catalog is an application's own and vouches for nothing (`IsErrorUserFacing` is false).
- `errors.Is` is false against the code of an error known to carry it: something re-created the error instead of wrapping it with `%w`. `Error.Is` matches by code through `Unwrap` chains only.
- `errors.As` finds no `*Error` in a write's or a read's error: the store refused the request, not the parser.
  - A constraint violation is a `*ConstraintError` under the `*StatementError` of the statement that failed (`errors.Is(err, quarryerr.ErrConflict)` for the key or a unique constraint), and a missing row is `quarry.ErrNotFound`.
  - Pass the error to `exchange.Coded` for the code a client is answered with; a NOT NULL violation of a column no body of the write fills (`Member` empty) has none and is the server's failure.

## Security

An `Error`'s `Message` describes the request and is safe to show the caller when its code is in the catalog (`IsErrorUserFacing`). Its `Cause` is the error the refusal wraps, a decoder's, a normalizer's or a store's, and a `ConstraintError`'s `Err` and a `StatementError`'s `Err` are a driver's, which can quote a value or a constraint definition the database holds: log them server-side and do not send them to a client. `CatalogPanicError.Stack` is a stack trace; keep it in logs.

## Code Map

| File | Responsibility |
|------|----------------|
| [`doc.go`](doc.go) | The package comment |
| [`code.go`](code.go) | The error codes and their message table; no application catalog dependency |
| [`errors.go`](errors.go) | `Error`, `NewError` and its `ErrorOption`s, the `Detail*` keys |
| [`violation.go`](violation.go) | `ConstraintError`, `ConstraintKind` and its constants, `ErrConflict`: a write's constraint violation, as every provider reports it |
| [`failures.go`](failures.go) | `ErrUnsupported`, `UnsupportedError`, `StatementError`, `CatalogPanicError`, `DeclarationError`, `EnumMismatchError`, `BodyReadError`: the failures a resource's requests and a provider's catalog check return that are no request error, declared here so the root package, its providers and the packages between them (`internal/engine`, `internal/backend`, `internal/pgxconn`) share one type for `errors.As` |
| [`example_test.go`](example_test.go) | The output-checked example: an error built with a path and a detail, wrapped, and matched by its code |
