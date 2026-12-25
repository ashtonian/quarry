# Compile memory and generic code

What `make compile-memory` bounds, how to fix a package that exceeds it, and the rules that keep quarry's generic API cheap to compile. For maintainers adding row types to a test package or methods to a generic type.

## Compile memory

`make compile-memory` builds the test binary of every package of the published modules under both build tags, each package compiled afresh. `tools/ci_compile_memory.py` is the build's `-toolexec`: it runs each tool the go command starts and records the tool's peak resident memory.

- **It prints the ten largest** and fails when one takes more than `COMPILE_MEMORY_LIMIT_MIB`, 2048 MiB by default.
- **It keeps nothing.** The measurements live in a temporary directory for the length of the run.

### Why there is a bound

A compile's memory follows what a package instantiates of quarry's generic API, not its size. The compiler writes a generic function once for each shape of type argument and a method of a generic type twice: 154 functions for each row type a package binds and serves routes for. `TestStencilsPerRowType` holds the count, and [generic code](#generic-code) the rules that keep it there.

| What a package declares | Compile memory |
|---|---|
| A row type of four fields, bound and served | About 10 MiB, more for a larger one |
| 80 row types, bound and served | About 800 MiB |
| A catalog written by hand with one handle of every type | 13 MiB for its row type |
| An SDK's client of a resource | About 5 MiB |
| Several hundred row types | Several GiB |

The go command compiles as many packages at once as the host has CPUs, so a build can hold that many of the largest at once. So tests that declare many row types are spread over packages: the database corpus is a package for each topic under `internal/corpus`, and the root package's black-box tests a package for each under `internal/apitest`.

### When it runs

- **In CI,** the `modules` job runs the check when the run is of [every job](ci.md#what-a-run-covers): the nightly, and whatever else the change scope runs whole, such as a change to the workflows, the Makefile or the CI scripts. A change to the source alone does not select it.
- **Locally,** `make ci` runs it. Run `make compile-memory` before a pull request that adds row types to a package near the bound.

The forced build takes about five minutes of a runner, one more row type moves a compile's peak a little, and the bound leaves room. So a package that passes the bound fails the next nightly, not its pull request.

### When it fails

| Failure | Cause | Fix |
|---|---|---|
| `compile <package>` over the limit | The package declares resources of too many row types | Move one topic's cases, with the row types only they use, into a package of their own. In the corpus that is a package beside the others exporting `Cases`, added to `allCases` in `internal/corpus/cases.go`; what two packages share goes in `internal/corpus/kit` |
| `compile <package>_test` over the limit | The package's external tests do | Move one topic's tests into a package of their own, as the packages of `internal/apitest` are; what two share goes in `internal/apitest/fixture` |
| `link <name>.test` over the limit | The test binary links every package its tests import, each resource's functions among them | Move the tests that import part of those packages into a test package of their own, so that each binary links a part |
| `the build compiled nothing under the wrapper` | The go command ran no compile through `-toolexec` | Read the build's output above it; a go release that changes `-a` or `-toolexec` needs the tool changed |

## Generic code

A row type is a type argument to most of quarry's API, so what a generic declaration compiles to is paid again by every row type an application has. These rules keep that cost down, and keep it from being paid for at run time.

### What the compiler does

As the probes of `TestStencilsPerRowType` measure it:

- **A generic type's whole method set is compiled for each set of type arguments**, in every package that names the instantiation, whether a method is called or not: two functions for a method with a pointer receiver, four for one with a value receiver.
- **Embedding instantiates.** A generic type that embeds another instantiates the embedded type as well and compiles its methods a second time as its own, and a type that is not generic gives a generic type that embeds it a wrapper per promoted method.
- **A generic function is compiled only where it is called**, and so is a generic method, one with type parameters of its own (`Client.ListInto[U]`).
- **Each compiled function costs the compiler about 50 KB of peak memory**, from 35 KB for a handle's method to 60 KB for a resource's, which is what [`make compile-memory`](#compile-memory) bounds.

### The rules

1. **A method belongs on a generic type only when its signature names the type parameter.** The rest belong to a type that is not generic, which the generic type holds and one accessor returns: `Resource.Table`, `Definition.Declaration`, `Client.Collection`, `ListParams.Untyped`. `Table`'s methods compile once; the same methods on `Resource[T]` would compile for every row type.
2. **A method that names the type parameter is a shell.** It converts between `T` and what the untyped code takes, and calls it: `Query[T]`'s refining methods copy a `queryExpr` and call a function on it, and `Client[T, C, P]`'s call `Collection`'s. The work is written once, in the code of no row type.
3. **Receivers are pointers.** A value receiver doubles a method's functions. Use one only where the language asks for it: a `MarshalJSON` of a type that is held by value, which `encoding/json` calls on a value it cannot address, and a method called on a map's element (`Partial.Has`).
4. **A generic type embeds nothing that has methods.** A type that extends another declares every method it has, and a test holds the two to each other: the handle types of `quarry/client` embed none of the types they extend (`TestHandles_ExtendTheirBases`), and `Resource[T]` holds its `Table` in a field.
5. **What only some row types need is a function.** `quarry.Matching`, `quarry.ExpandedRows`, `filter.SetInclude` and `Client.ListInto` cost the row types that call them and no others; as methods they would cost every row type.
6. **A value that differs between row types in nothing but its type is a defined type over an untyped one**: `type Cond[T any] Filter`, `type Order[T any] Ordering`. The conversion is free in both directions, so the functions of no row type build the value (`client.Compare`, `client.AllOf`) and the row type is named once, where it is converted.
7. **Generated code names no generic type that has a method set.** A catalog `quarrygen` writes declares field types of its own, which are not generic, and builds through the functions of rule 6 (`TestGeneratedCatalog`). An application with many row types generates its catalogs; a catalog written by hand pays for each handle type it uses.
8. **A wrapper of the row type is a second row type.** `Row[Partial[T]]` and `Page[Partial[T]]` are instantiations of their own beside `Row[T]` and `Page[T]`, so each row type pays twice for a method on a type that wraps a row: `filter.Page` has none, and `Row` and `Partial` have what their encoding needs and `Partial`'s `Has` and `Fields`.
9. **Run time comes first.** A compile saving is never paid for with an allocation or an indirect call on a request's path. A shell that must not allocate stays small enough for the compiler to inline, which `go build -gcflags=-m` shows, and a test holds it: `TestQuery_RefiningAllocatesNoQuery`, `TestHandles_BuiltInPlaceAreNotAllocated`, and the allocation budgets of `TestWorkload`.
10. **The root does not reuse an engine struct's name** for a type that is not that struct's counterpart: `TestSurface_DeclaresWhatACallerReads` holds a root struct to the engine's of the same name.

### The counts a test holds

`TestStencilsPerRowType` holds the result. Each bound is the count itself on Go 1.27, which CI's unit tests run on. A change that adds a method to a generic type fails it, and raises the bound in the same commit when the method is worth its cost to every row type.

| What one more row type adds | Probe | Functions |
|---|---|---|
| A resource bound and served | `internal/stencilprobe` | 154 |
| A catalog written by hand, one handle of every type | `internal/stencilprobe/handles` | 359 |
| An SDK's client of a resource | `client/quarryclient/internal/stencilprobe` | 74 |

When a count rises, the test logs the functions compiled for the probe's two row types; the methods that appear once for each are what the change added. Go 1.28's compiler reuses an instantiation a package the probe imports already compiled, so it counts fewer than each bound and the test passes there with room.
