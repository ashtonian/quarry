package engine

import (
	"errors"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/patch"
)

// ErrNoSuchKey is ParseKey's refusal of a key's text.
var ErrNoSuchKey = errors.New("no key of the key columns has this text")

// ErrTenantInvalid is a Scope.Tenant a tenant column cannot hold.
var ErrTenantInvalid = errors.New("Scope.Tenant is not a value of the tenant column's type")

// ErrTenantRequired is a request of a tenant-scoped resource without a tenant.
var ErrTenantRequired = errors.New("a tenant-scoped resource needs Scope.Tenant")

// ErrTenantUnbound is a scope's tenant on a resource that declares no tenancy.
var ErrTenantUnbound = errors.New("a resource that declares neither TenantColumn nor Global serves no Scope.Tenant")

// ErrTenancyUndeclared is a resource without tenancy where it is required.
var ErrTenancyUndeclared = errors.New("declares neither TenantColumn nor Global, and the provider requires tenancy")

// ErrNoTarget is a write whose target names no key and no non-empty filter.
var ErrNoTarget = errors.New("the target names no key and no filter")

// ErrKeyInvalid is a target key the key columns cannot hold.
var ErrKeyInvalid = errors.New("not a value of the key column's type")

// ErrNotFound is a one-row read's key that names no row its scope reaches.
var ErrNotFound = errors.New("no such row")

// ErrKeyRepeated is a read by a key that more than one row has.
var ErrKeyRepeated = errors.New("more than one row has the key")

// ErrKeyUnverified is a write of a resource declared UnverifiedKey.
var ErrKeyUnverified = errors.New("UnverifiedKey declares a resource that only reads")

// ErrForeign is a request value a resource did not parse handed to it.
var ErrForeign = errors.New("not parsed by this resource")

// ErrUnjudged is a patch with findings given to a write without Judge.
var ErrUnjudged = patch.ErrUnjudged

// ErrWriteScope is a write whose Scope reaches past the rows it writes.
var ErrWriteScope = errors.New("the scope reaches past the rows the write writes")

// ErrConflictTarget is an OnConflict target the resource does not declare.
var ErrConflictTarget = errors.New("the conflict target is neither the key nor a declared unique constraint")

// ErrTooManyRows is a multi-row write that reaches more rows than its MaxRows.
var ErrTooManyRows = backend.ErrTooManyRows

// ErrConflict is a write a unique constraint or the key refuses.
var ErrConflict = core.ErrConflict

// ErrUpdateBatchTargets means the locked preimages do not match every named key.
var ErrUpdateBatchTargets = errors.New("update batch targets did not match")

// ErrCommitUnknown is a COMMIT whose outcome the provider cannot know.
var ErrCommitUnknown = backend.ErrCommitUnknown

// ErrSerialization is a transaction the database aborted to serialize it.
var ErrSerialization = backend.ErrSerialization

// ErrSnapshotIsolation is OneSnapshot where each statement takes a snapshot.
var ErrSnapshotIsolation = backend.ErrSnapshotIsolation

// ErrNoTransaction is a ForUpdate get outside a transaction.
var ErrNoTransaction = errors.New("a locking read needs a transaction")

// ErrProviderMismatch is a resource given a transaction of another provider.
var ErrProviderMismatch = errors.New("not the resource's provider")

// ErrRegistered is a registration under a name the registry already holds.
var ErrRegistered = errors.New("already registered")

// ErrBindOptionMissing is a Bind not given a dependency its definition needs.
var ErrBindOptionMissing = errors.New("the definition needs a bind option it was not given")

// ErrBindOptionUndeclared is a Bind given a dependency its definition lacks.
var ErrBindOptionUndeclared = errors.New("a bind option the definition does not declare")

// ErrUnsupported is an operation the provider or the declaration lacks.
var ErrUnsupported = core.ErrUnsupported

// ErrTableNotFound is a table the statements name that the catalog lacks.
var ErrTableNotFound = errors.New("the database has no such table")

// ErrColumnNotFound is a column the statements name that the table lacks.
var ErrColumnNotFound = errors.New("the table has no such column")

// ErrCatalogUnchecked is a SQL build before the catalog has been read.
var ErrCatalogUnchecked = core.ErrCatalogUnchecked
