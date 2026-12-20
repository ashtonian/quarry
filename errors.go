package quarry

import (
	"errors"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/patch"
)

// ErrNoSuchKey is ParseKey's refusal of a key's text: text a key column
// cannot hold, such as letters for an integer column, or text holding
// U+0000 or invalid UTF-8 (core.CheckText). The text is the request's, an
// item route's path segment, and no row has that key, so answer it as the
// row not found. ErrKeyInvalid, unlike it, is the server's.
var ErrNoSuchKey = errors.New("no key of the key columns has this text")

// ErrTenantInvalid is a Scope.Tenant a tenant column the request reaches
// cannot hold: text that is not a UUID for a UUID column, or not a decimal
// integer in the range of an integer column and of the int64 every provider
// stores (core.ErrIntegerBeyondStorage). Like ErrTenantRequired, it is the
// server's mistake, never the request's.
var ErrTenantInvalid = errors.New("Scope.Tenant is not a value of the tenant column's type")

// ErrTenantRequired is a list or a get of a tenant-scoped resource built
// with neither Scope.Tenant nor Scope.Governance, or a write without
// Scope.Tenant. It is the server's mistake, never the request's.
var ErrTenantRequired = errors.New("a tenant-scoped resource needs Scope.Tenant")

// ErrTenantUnbound is a scope that names a tenant, without governance, on a
// resource that declares neither TenantColumn nor Global: its rows hold no
// tenant, so serving it would drop the tenant and reach every tenant's
// rows. It is refused before any statement is built, on every verb, and is
// the server's mistake, never the request's: exchange.Coded answers it 500
// E2122 with the catalog message alone.
var ErrTenantUnbound = errors.New("a resource that declares neither TenantColumn nor Global serves no Scope.Tenant")

// ErrTenancyUndeclared is a resource that declares neither TenantColumn
// nor Global, bound on a provider opened to require tenancy (quarrysql's,
// quarrypgx's and quarrycrdb's RequireTenancy): Bind,
// Model.Bind and New refuse it, so a multi-tenant application fails at
// startup rather than serve a table whose tenancy it never declared.
var ErrTenancyUndeclared = errors.New("declares neither TenantColumn nor Global, and the provider requires tenancy")

// ErrNoTarget is an update built without keys or a non-empty filter.
var ErrNoTarget = errors.New("an update needs a key or a filter")

// ErrKeyInvalid is a target key, a Target's or an update batch row's, the
// key columns cannot hold: a value of another Go type, text that is not a
// UUID for a UUID column, or another number of values than the key has
// columns (ByID on a key of two). The key is the server's, from its route
// or its store, so a client never sees it as a filter error.
var ErrKeyInvalid = errors.New("not a value of the key column's type")

// ErrNotFound is a one-row read's key that names no row its scope reaches
// (Get, GetPartial): no row has the key, or the scope's tenant, live rows,
// policy or governance hide it, which the error does not tell apart.
var ErrNotFound = errors.New("no such row")

// ErrKeyRepeated is a read by key (Get, GetPartial, GetMany) of a key more
// than one row its scope reaches has, so no one row answers it. Only a
// resource whose key nothing holds unique returns it: one declared
// UnverifiedKey, or on a provider opened with SkipCatalogCheck. It is the
// schema's fault, never the request's.
var ErrKeyRepeated = errors.New("more than one row has the key")

// ErrKeyUnverified is a write of a resource declared UnverifiedKey, whose
// key may name several rows: it is refused before any statement. It is the
// server's mistake, never the request's.
var ErrKeyUnverified = errors.New("UnverifiedKey declares a resource that only reads")

// ErrForeign is a request value a resource did not parse handed to it: a
// ListRequest, GetRequest, filter or patch another resource parsed, a
// WithPaths view's or its base's included, or one assembled by hand. A
// resource compiles and applies only what its own schemas validated; parse
// the value with it.
var ErrForeign = errors.New("not parsed by this resource")

// ErrUnjudged is a patch with findings, the broken constraints and document
// members a parse WithPatchFindings keeps, given to a write without Judge,
// to a build or to ApplyValidatedPatch (patch.ErrUnjudged): nothing would
// have decided them, so nothing is written. It is the server's mistake, not
// the request's, and carries no code. Give the update a Judge, or parse the
// patch without the option.
var ErrUnjudged = patch.ErrUnjudged

// ErrWriteScope is a write built with a Scope that reaches past the rows
// it writes: Governance on any write, which reaches its own tenant's rows
// alone, and IncludeDeleted on a create, an update, a replace or a soft
// delete, which write live rows alone. A hard delete takes IncludeDeleted
// to purge soft-deleted rows, and a restore implies it.
var ErrWriteScope = errors.New("the scope reaches past the rows the write writes")

// ErrConflictTarget is an OnConflict target that names neither the key
// (KeyConflict) nor a unique constraint the resource declares (Unique).
var ErrConflictTarget = errors.New("the conflict target is neither the key nor a declared unique constraint")

// ErrTooManyRows is a multi-row write that reaches more rows than its
// MaxRows (Limits): an update batch of more rows, a target naming more
// keys, or a ByFilter target of an update, a delete or a restore matching
// more rows. Nothing is written. A
// GetMany naming more keys than it reads in one page (PageSize,
// MaxExpandRows) is ErrTooManyRows too, refused before anything is read.
var ErrTooManyRows = backend.ErrTooManyRows

// ErrConflict is a write refused because a unique constraint the resource
// declares (Unique), or its key, already holds a value the write writes:
// the cause is a *core.ConstraintError of kind core.ConstraintUnique
// (core.ErrConflict). Nothing is written.
var ErrConflict = core.ErrConflict

// ErrUpdateBatchTargets means the locked preimages do not match every named key.
var ErrUpdateBatchTargets = errors.New("update batch targets did not match")

// ErrCommitUnknown is a COMMIT whose outcome the provider cannot know: the
// connection failed, or the settle timeout ran out, while the database was
// committing, or the database answered in a way that does not say whether
// the commit took: a FATAL that ended the session, CockroachDB's ambiguous
// result (SQLSTATE 40003), or CockroachDB's 57014, which it answers when
// its statement or transaction timeout cuts a COMMIT short. After an
// update, the update may have been applied. Every other error from Update
// or UpdateBatch means nothing the update wrote is kept; after this one,
// read the rows back before retrying a write that is not idempotent, and a
// provider that retries never runs the update again itself. A one-snapshot
// list (OneSnapshot) in a transaction of its own wrote nothing, so its
// unknown COMMIT leaves only its reads unconfirmed: a provider that
// retries runs it again, as after ErrSerialization, and one that does not
// returns this, which the caller may retry the same way. errors.Is matches
// it; the commit's own error is under it.
var ErrCommitUnknown = backend.ErrCommitUnknown

// ErrSerialization is a transaction the database aborted to keep concurrent
// transactions serializable (SQLSTATE 40001), or one it chose to abort to
// break a deadlock (40P01). An update, or a one-snapshot list
// (OneSnapshot), in a transaction of its own keeps nothing, and running it
// again may succeed: a provider that retries does so within its bound
// before it returns this (core.RetryPolicy: quarrycrdb by default,
// quarrypgx when given a policy of more than one attempt). A one-snapshot
// list's reads hold only once its COMMIT succeeds, so this at its COMMIT
// discards them too. In a caller's transaction (Resource.In) it is returned
// at once, never retried. The update's savepoint undoes its own writes and
// the transaction keeps what it wrote before, and stays usable, but for
// CockroachDB once the transaction has read or written: it aborted the
// whole transaction, and the error joins its refusal to roll back to the
// savepoint. The retry that holds either way is the caller's: roll the
// transaction back and run it again from its start, its reads included.
// errors.Is matches it; the database's error is under it.
var ErrSerialization = backend.ErrSerialization

// ErrSnapshotIsolation is a list that asks for one snapshot (OneSnapshot)
// in a transaction that takes a snapshot per statement, a PostgreSQL or
// CockroachDB transaction at READ COMMITTED: the list's parts could read
// different states, so it is refused before any of its rows are returned.
// Run the list outside the transaction, where it reads in one of its own,
// or in a transaction begun REPEATABLE READ or SERIALIZABLE. It is the
// server's mistake, never the request's.
var ErrSnapshotIsolation = backend.ErrSnapshotIsolation

// ErrNoTransaction is a get that locks the rows it reads (ForUpdate) on a
// resource no transaction scopes (In): the lock would end with the
// statement that took it. It is the server's mistake, never the
// request's.
var ErrNoTransaction = errors.New("a locking read needs a transaction")

// ErrProviderMismatch is a resource given a transaction of another
// provider (In): a transaction holds one database's statements.
var ErrProviderMismatch = errors.New("not the resource's provider")

// ErrRegistered is a registration under a name the registry already holds.
var ErrRegistered = errors.New("already registered")

// ErrBindOptionMissing is a Bind, or a New, not given a dependency its
// definition declares it needs: WithKeyGenerator under GeneratedKeys or
// ClientOrGeneratedKeys, or WithDefaultFunc for a GeneratedDefault column.
var ErrBindOptionMissing = errors.New("the definition needs a bind option it was not given")

// ErrBindOptionUndeclared is a Bind, or a New, given a dependency its
// definition does not declare: WithKeyGenerator for keys from elsewhere, or
// WithDefaultFunc for a column with no GeneratedDefault.
var ErrBindOptionUndeclared = errors.New("a bind option the definition does not declare")

// ErrUnsupported is an operation the resource's provider, or its
// declaration, does not support, refused before anything runs and never
// approximated: stemmed search (SearchLanguage) on SQLite, a key or facet
// the dialect cannot compare, a write in a CockroachDB follower read
// (quarrycrdb.FollowerRead), the PostgreSQL provider's one-snapshot list
// (OneSnapshot) on a connection through PgBouncer in statement pooling
// mode, which holds no transaction, a restore or Revive on a resource
// without a deleted column, a Revive on a LiveUnique conflict target, and
// a BuildCreate under OnConflict. *core.UnsupportedError names the provider
// and the operation where a provider refuses it; errors.Is matches this
// under it (core.ErrUnsupported).
var ErrUnsupported = core.ErrUnsupported

// ErrTableNotFound is a table a resource's statements name that the
// database's catalog lacks (Provider.Check): the resource's own, a
// relation's, or a policy lookup's a request or Check names. It is not
// cached, so a table a migration creates once the provider is open is
// found by the next check.
var ErrTableNotFound = errors.New("the database has no such table")

// ErrColumnNotFound is a column a resource's statements name that its
// table, by the database's catalog, lacks (Provider.Check): a column of
// the resource's own table but a computed one (ReadExpr), or a key column
// of a relation's pair or target table. It is not cached, so a column a
// migration adds once the provider is open is found by the next check.
var ErrColumnNotFound = errors.New("the table has no such column")

// ErrCatalogUnchecked is a SQL builder (BuildList, BuildFacets,
// IncludeQueries, ListQuery, BuildUpdate, BuildUpdateBatch) called on a
// CockroachDB resource whose tables no read of the catalog has found, or
// under a scope whose policy looks up a table no read has found: the
// builder refuses rather than build statements whose parameters CockroachDB
// would type itself, which it refuses in some pgx execution mode for a
// CITEXT or a domain-typed column, or compare a CITEXT key with a STRING
// one, which it compares in no mode. Call Provider.Check once every
// resource is bound, naming the lookup tables no resource
// names (filter.PolicyConstraints.LookupTables), then build. A request
// reads both itself before it compiles, so it never returns this;
// PostgreSQL and SQLite type every parameter themselves and never return
// it either. SQL an application
// compiles for filter.CockroachDialect itself returns it too, from each
// render that needs a column's type over a table the dialect's catalog
// lacks: read one with quarrycrdb.ReadCatalog and type the dialect with it
// (filter.Dialect.WithCatalog) (core.ErrCatalogUnchecked).
var ErrCatalogUnchecked = core.ErrCatalogUnchecked
