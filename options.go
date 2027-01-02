package quarry

import (
	"context"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/patch"
)

// ResourceOption configures New. An option that sets one value, such as
// TenantColumn, PageSize or WriteLimits, is given once: Define refuses a
// second, the same value included, naming both, so no option silently
// replaces another. The key sources (ClientKeys and the rest) set one value
// between them, and so do the search modes. Options that each add to a list
// (ReadColumns, QueryOnlyColumns, ColumnType, ReadExpr, AcceptParams,
// ParserOptions, Fields, CustomizeSchemas, Unique, LiveUnique and the
// defaults) accumulate.
type ResourceOption = engine.ResourceOption

// Fields declares fields of the row type in code (package quarryfield), as
// their struct tags would: a row type the application does not own, such as
// one sqlc or protobuf generates, needs no quarry tag. row is any value of
// the row type, and each declaration points to one of its fields, such as
// quarryfield.Of(&row.Name, quarryfield.Filter()). Each setting of a field is
// declared once, by its tag or here; Define refuses one declared twice, and
// fields of another type than the row's.
func Fields[T any](row *T, fields ...core.FieldDeclaration) ResourceOption {
	generation := core.WithFields(row, fields...)
	option := engine.ParserOptions(core.WithGeneratorOptions(generation))
	return option
}

// PrimaryKey names the key's columns, in key order; the default is
// core.DefaultPrimaryKey ("id") alone. A key may include the tenant column, as
// (tenant_id, sku) does.
//
// A key of several columns is a Key of a value per column (ByKey, ByKeys,
// Table.Key), and a relation to or from the resource pairs a column with each
// of them in key order (HasMany, BelongsTo, Through).
//
// # Uniqueness
//
// The columns must be unique together among the table's rows. Every list ends
// its keyset with them, so pages are stable over a non-unique sort, and an
// update by key (ByID, ByKey) reaches the rows holding the key: columns two
// rows share page one of the rows out of every list and let an update by key
// change both.
//
// So Provider.Check, or the resource's first request, refuses a key the schema
// does not hold unique, with a *quarryerr.DeclarationError naming the unique
// indexes it found. The key must hold every column of the table's primary key,
// or of a unique constraint over every row whose columns are all NOT NULL
// (UnverifiedKey for a resource that only reads).
//
// # Key columns
//
// A key column is of any scalar type (core.IsKeyType) but an interval: a
// string, UUID, integer, float, decimal, boolean, date, time of day, timestamp
// or network value, or a pointer to or nullable wrapper (core.NullWrapperOf) of
// one. Every statement compares it by value, as a filter compares its type (a
// decimal stored as "1.50" is the key 1.5), and Go tells keys apart by their
// canonical text (corevalue.KeyTextOf).
//
// New refuses:
//
//   - no column, and a column listed twice;
//   - a column that is not one of T's, is computed (ReadExpr), is not read
//     (ReadColumns) or is the soft-delete column;
//   - a document, array or geometry column, which has no equality to identify a
//     row by, and an interval, which has none the backends share
//     (core.ErrIntervalKey).
func PrimaryKey(columns ...string) ResourceOption {
	option := engine.PrimaryKey(columns...)
	return option
}

// UnverifiedKey declares that the schema does not hold the resource's key
// unique, so Provider.Check does not ask it to, as it does of any other key
// (PrimaryKey): a view, a materialized view or a table without a unique
// constraint over the key. The resource only reads: it serves list, facets
// and get (Operations), Define refuses Operations naming another, and
// every write is refused before any statement with ErrKeyUnverified.
// The declaration makes the key no more unique than the rows are: a list
// whose page ends between two rows of one key skips the rest of them, and a
// get of a key several rows have is ErrKeyRepeated. No relation to it is
// Expandable, since an expansion names each related row by its key.
func UnverifiedKey() ResourceOption {
	option := engine.UnverifiedKey()
	return option
}

// TenantColumn names the column that holds a row's tenant. Every list is then
// held to Scope.Tenant, and so are tenant-scoped relation junctions. The
// column's field is a string, a UUID or an integer, or a pointer to or
// nullable wrapper (core.NullWrapperOf) of one; Scope.Tenant is
// normalized to it, and to every tenant column the resource's relations
// reach (Model).
func TenantColumn(column string) ResourceOption {
	option := engine.TenantColumn(column)
	return option
}

// Global declares that the resource's rows belong to no tenant, such as a
// shared catalog's: a scope's tenant reaches every row, and binds only
// where the resource's relations reach tenant columns. A resource that
// declares neither Global nor TenantColumn refuses a scope that names a
// tenant (ErrTenantUnbound), so a TenantColumn left out never drops the
// scope's tenant silently. Define refuses Global with TenantColumn.
func Global() ResourceOption {
	option := engine.Global()
	return option
}

// DeletedColumn names the soft-delete timestamp: a row is live while it is
// NULL, so its field must hold NULL (core.IsNullableType: a pointer, slice,
// map or interface, or a type such as sql.NullTime whose zero value writes
// NULL and scans NULL back; an sql.Scanner with no Value, or whose zero
// value writes a value, does not), it must be a timestamp, which Delete
// stamps with the instant it deletes the row at (*time.Time,
// sql.NullTime), and it is neither the key nor the tenant column. Lists
// exclude deleted rows unless Scope.IncludeDeleted; updates never reach
// them; Delete soft-deletes rows unless Hard, and Restore brings them
// back.
func DeletedColumn(column string) ResourceOption {
	option := engine.DeletedColumn(column)
	return option
}

// PageSize sets the page size a list request gets when it names none, and the
// largest it may name; default 50 and 1000. A list allocates its result up
// front for at most the default page and one row more, so a large page
// size over few rows costs no more than a default page.
func PageSize(def, max int) ResourceOption {
	option := engine.PageSize(def, max)
	return option
}

// DefaultEstimateThreshold is the estimate below which an estimated
// total is counted exactly (EstimateThreshold).
const DefaultEstimateThreshold = engine.DefaultEstimateThreshold

// EstimateThreshold sets the estimate below which a list asking for an
// estimated total (include_total=estimated) is counted exactly: a small
// population is where the planner's estimate errs most against the truth,
// and where a count costs least. n is not negative; 0 answers every
// estimated total with the estimate. The default is
// DefaultEstimateThreshold. Only PostgreSQL estimates (Dialect.EstimateRows):
// every other provider counts an estimated total exactly. ExactBelow
// overrides it for one list.
func EstimateThreshold(n int64) ResourceOption {
	option := engine.EstimateThreshold(n)
	return option
}

// EstimatedTotalsOnly refuses a list request's include_total=exact with
// E2067 on include_total, so no request counts the resource's rows exactly
// on demand; include_total=estimated is answered as without it. The
// schema document's list.totals names the values a request may give. Only
// PostgreSQL estimates (Dialect.EstimateRows): every other provider counts
// an estimated total, up to the resource's bound (TotalsUpTo). It holds every
// request a parser of the resource reads, Query's included; a count the
// server asks for itself (Count of a nil request) is exact.
func EstimatedTotalsOnly() ResourceOption {
	option := engine.EstimatedTotalsOnly()
	return option
}

// DefaultTotalsUpTo is the most rows the count of a list request's total
// reads, unless TotalsUpTo or TotalsUnbounded says otherwise.
const DefaultTotalsUpTo = engine.DefaultTotalsUpTo

// TotalsUpTo bounds the count of every total a list request asks for at n
// rows, n at least 1 and DefaultTotalsUpTo without it: an exact total, and the
// count an estimated total runs in the estimate's place (below
// EstimateThreshold on PostgreSQL, and always on every other provider). A
// population of n rows or more counts n, so a total of n reads as n or more,
// and a count of a large population costs at most n rows. An estimate at or
// above the threshold is the planner's and unbounded; a threshold above n has
// the populations between the two counted, and answered as n or more. The
// schema document's list.totals_up_to states n. It holds every request a
// parser of the resource reads, Query's and Count's of a parsed request
// included; Count of a nil request counts every row, and Count's UpTo replaces
// it for one count.
func TotalsUpTo(n int64) ResourceOption {
	option := engine.TotalsUpTo(n)
	return option
}

// TotalsUnbounded has every total a list request asks for count every row the
// request matches, however many: any client that may list may then ask for a
// count of the largest population its scope reaches, on every request. It
// takes TotalsUpTo's place, and the schema document leaves list.totals_up_to
// out. A server that needs a whole count of its own asks Count for one (UpTo)
// and leaves its clients' bounded.
func TotalsUnbounded() ResourceOption {
	option := engine.TotalsUnbounded()
	return option
}

// DefaultMaxAggregatedRows is the most matched rows a list request's facets
// and its groups aggregate, unless MaxAggregatedRows says otherwise.
const DefaultMaxAggregatedRows = engine.DefaultMaxAggregatedRows

// MaxAggregatedRows bounds the matched rows a list request's facets and its
// groups each aggregate at n, n at least 1 and DefaultMaxAggregatedRows
// without it. The facets of one request read them once for all, and so do its
// groups: at most n rows and one more, whatever the population. A request that
// matches more is refused with E2061 (quarryerr.CodeQueryTooExpensive), n its
// details' limit, and never answered with the counts of some of its rows, so a
// client narrows its filter. The schema document's list.max_aggregated_rows
// states n. It holds every list and facets request of the resource, the
// server's own (ParseServerList, Query) and quarryplan's statements included:
// a server that aggregates more declares a larger n.
func MaxAggregatedRows(n int64) ResourceOption {
	option := engine.MaxAggregatedRows(n)
	return option
}

// MaxGroups bounds the groups one list request answers (group_by,
// group_limit), at least 1; filter.DefaultMaxGroups without it. Matched
// rows that make more groups are answered as the first of them, reported
// truncated (filter.Groups).
func MaxGroups(n int) ResourceOption {
	option := engine.MaxGroups(n)
	return option
}

// MaxAggregates bounds the aggregates one list request names (aggregate),
// at least 1; filter.DefaultMaxAggregates without it.
func MaxAggregates(n int) ResourceOption {
	option := engine.MaxAggregates(n)
	return option
}

// DefaultMaxOffset is the most rows a list of a resource that offers offset
// paging skips, unless OffsetPaging says otherwise.
const DefaultMaxOffset = engine.DefaultMaxOffset

// OffsetPaging lets the resource's list requests skip rows by offset
// (ListInput.Offset, the offset parameter) beside paging by cursor, up to
// maxOffset rows, or DefaultMaxOffset when it is 0. The database reads and
// discards the rows an offset skips, and rows written between two requests
// shift the pages an offset names, so a list past the bound, and a walk that
// must miss no row, pages by cursor. A resource that offers it has no field
// filtered by the name offset.
func OffsetPaging(maxOffset int) ResourceOption {
	option := engine.OffsetPaging(maxOffset)
	return option
}

// DefaultMaxExpandRows is the most related rows one page of a list
// expands (MaxExpandRows).
const DefaultMaxExpandRows = engine.DefaultMaxExpandRows

// MaxExpandRows caps the related rows one page of the resource's lists
// expands (Expandable) at n, which is positive; the default is
// DefaultMaxExpandRows. The relations a list expands share it evenly, and
// each owner carries at most its relation's share over the page size,
// never more than the relation's ExpandLimit: a page of 50 rows expanding
// two relations carries at most 5 rows an owner of each. A page too large
// to carry one row an owner (page_size above n over the relations
// expanded) is E2067.
func MaxExpandRows(n int) ResourceOption {
	option := engine.MaxExpandRows(n)
	return option
}

// DefaultExpandDepth is the relations of the longest path a list expands
// unless ExpandDepth says otherwise: one, no path.
const DefaultExpandDepth = engine.DefaultExpandDepth

// ExpandDepth lets the resource's lists expand paths of up to n relations
// (expand=commands.receipts is a path of two), from 1 to
// filtersql.MaxIncludes. Every relation on a path is Expandable on the
// resource the one before it reaches, and each relation of a path counts
// against the relations a list includes and expands. The paths share
// MaxExpandRows with the other expansions.
func ExpandDepth(n int) ResourceOption {
	option := engine.ExpandDepth(n)
	return option
}

// ReadColumns limits the columns the resource reads — quarryplan.Columns, a
// list's page, an update's RETURNING — to these columns of T; the default is
// every column. Sensitive columns (hashes, secrets, tokens) then stay in the
// database and their fields read as zero. No response carries a value of a
// column the resource does not read, so the key, every sort key's column
// (cursors carry the keys' values) and every facet's column (buckets are
// keyed by its values) must be read, and so must the columns a relation's
// includes and facets pair. A filter, search or relation over an unread
// column returns no values, but its matches disclose them by inference, so
// it must be read too unless QueryOnlyColumns names it. A relation is held
// to its target's read set as well as its owner's. Define, NewModel and
// WithPaths refuse a declaration that needs another column.
func ReadColumns(columns ...string) ResourceOption {
	option := engine.ReadColumns(columns...)
	return option
}

// QueryOnlyColumns names columns ReadColumns leaves out that requests may
// still filter and search by, and filter by a relation correlating on: a
// large text column searched but never listed, for example. Their values
// never appear in a response, but a request can infer them from which rows
// match, so name only columns whose values the caller may learn. A
// query-only column is still no sort key or facet, and no relation that
// includes or facets correlates on it. Each must be a column of T the
// resource does not read.
func QueryOnlyColumns(columns ...string) ResourceOption {
	option := engine.QueryOnlyColumns(columns...)
	return option
}

// ColumnType declares a column's storage role, including JSON documents and
// native SQL arrays, or a dialect read cast for network/interval values.
// New validates the field representation and refuses duplicate or
// unknown declarations. Values still require their declared storage codec.
func ColumnType(column string, t core.SQLType) ResourceOption {
	option := engine.ColumnType(column, t)
	return option
}

// ParserOptions sets the parser's limits, codec and schema generation
// (core.With*). New refuses options that set what the resource declares
// itself: its table's name, its columns' types (ColumnType) and its clock
// (WithClock).
func ParserOptions(opts ...core.Option) ResourceOption {
	option := engine.ParserOptions(opts...)
	return option
}

// AcceptParams names query parameters the endpoint reads itself. ParseList
// leaves them alone; any other parameter that is neither a list parameter
// (filter.Param*) nor a filterable field is an error (E2071). A name that is
// a list parameter, the search parameter, or a flat filter on a request
// field (filter.CheckAcceptedParam) is refused by Define, and by NewModel
// and WithPaths for the fields they add: ParseList would skip that filter.
func AcceptParams(names ...string) ResourceOption {
	option := engine.AcceptParams(names...)
	return option
}

// SearchSubstring searches by substring, the default: a row matches when
// one of its search fields holds the query as one string, both lowercased
// by Unicode's simple mapping, with LIKE's metacharacters matching
// themselves, on every provider. It has no index on SQLite, which scans
// the rows a list's filter leaves; PostgreSQL's and CockroachDB's
// trigram index (`USING gin (<column> gin_trgm_ops)`) serves it. New
// refuses it on a resource with no search fields.
func SearchSubstring() ResourceOption {
	option := engine.SearchSubstring()
	return option
}

// SearchLanguage searches by stemmed full text under the text search
// configuration lang ("english", or schema-qualified as
// "pg_catalog.simple"): to_tsvector @@ plainto_tsquery, every query word
// required, on PostgreSQL and CockroachDB. New refuses it on SQLite
// (ErrUnsupported), on a resource with no search fields, and for a
// lang that is no (schema-qualified) identifier.
func SearchLanguage(lang string) ResourceOption {
	option := engine.SearchLanguage(lang)
	return option
}

// Schemas are the schemas Define generates from T's struct tags, as
// CustomizeSchemas hands them over.
type Schemas struct {
	Filter *filter.ResourceSchema
	Sort   *filter.SortSchema
	// Search is nil when T has no search fields.
	Search *filter.SearchSchema
	// Patch holds the `quarry:"patch"` fields: an update's and a replace's
	// body.
	Patch *patch.PatchSchema
	// ServerPatch holds the fields a client or the server writes: Patch's,
	// the `quarry:"create"` fields and the `quarry:"server"` fields
	// (ParseServerMergePatch).
	ServerPatch *patch.PatchSchema
	// Create holds a create body's members: the `quarry:"patch"` and
	// `quarry:"create"` fields, and the key columns under ClientKeys and
	// ClientOrGeneratedKeys.
	Create *patch.PatchSchema
}

// CustomizeSchemas changes the generated schemas while the resource is
// built: a patch path pattern (patch.PatchSchema.AddPath), a patch path's
// validator or narrower operation set (UpdatePath), a filter field's
// narrower operator set. New runs the functions in order, before its
// checks, so a customized schema is held to the read set (ReadColumns), the
// column declarations and the computed columns as a generated one is; an
// error fails New. The key and system fields are set after the
// functions run. The resource keeps copies: a schema a function holds on to
// changes nothing once New returns, and the accessors hand out
// copies too. A nil fn is refused.
func CustomizeSchemas(fn func(Schemas) error) ResourceOption {
	if fn == nil {
		refused := engine.CustomizeSchemas(nil)
		return refused
	}
	customize := func(schemas engine.Schemas) error {
		err := fn(Schemas(schemas))
		return err
	}
	option := engine.CustomizeSchemas(customize)
	return option
}

// CreatedAt names the column that holds when a row was created: a create
// sets it to the resource clock's time (WithClock, given to Bind), and no
// write changes it after. Its field is a timestamp, or a pointer to or
// nullable wrapper of one.
//
// A lifecycle column (CreatedAt, UpdatedAt) is quarry's to write:
// Define refuses one that is not a column of T, that is the key, tenant,
// soft-delete or a computed column, that two lifecycle options name, or
// whose field a client or the server writes (`quarry:"patch"`, `"create"`
// or `"server"`), and a patch path a customized schema adds over one
// (CustomizeSchemas).
func CreatedAt(column string) ResourceOption {
	option := engine.CreatedAt(column)
	return option
}

// UpdatedAt names the column that holds when a row last changed: a create
// sets it, and so does every update that writes a row's columns, to the
// resource clock's time, read once for every row and stamp of the write. An
// update SkipUnchanged leaves a row unchanged keeps its stamp, and one that
// writes no column stamps nothing. A per-call Stamp or StampSQL naming the
// column stamps it instead, for that call: StampSQL("updated_at", "now()")
// stamps the database's clock. Its field is a timestamp, or a pointer to or
// nullable wrapper of one; Define holds it to CreatedAt's rules.
func UpdatedAt(column string) ResourceOption {
	option := engine.UpdatedAt(column)
	return option
}

// VersionColumn names the column that counts a row's writes: a create sets
// it to 1, and every write that changes the row, its memberships of
// Writable relations included, moves it one up. An update that writes a
// row's columns moves it as it stamps UpdatedAt (SkipUnchanged leaves an
// unchanged row's), and a membership change that inserts or deletes a pair
// of the row moves it once for the write; a write that does both moves it
// once. A read-modify-write compares it to know the row is as it read it.
// Its field is an integer, never NULL; Define holds it to CreatedAt's
// rules, and an Increment or Stamp naming it is refused.
func VersionColumn(column string) ResourceOption {
	option := engine.VersionColumn(column)
	return option
}

// Tenancy is whose rows a resource holds, as the schema document names it
// (client.Schema.Tenancy), and so what a scope's tenant does to them.
type Tenancy string

const (
	// TenancyTenant: each row is one tenant's, and a request reaches its
	// scope's tenant's rows alone (TenantColumn).
	TenancyTenant = Tenancy(engine.TenancyTenant)
	// TenancyGlobal: the rows belong to no tenant, and a request reaches
	// every row; its scope's tenant binds where relations reach tenant
	// columns (Global).
	TenancyGlobal = Tenancy(engine.TenancyGlobal)
	// TenancyNone: the resource declares neither, and refuses a scope that
	// names a tenant (ErrTenantUnbound).
	TenancyNone = Tenancy(engine.TenancyNone)
)

// KeySource is where a created row's key comes from, as the schema
// document names it (client.Schema.KeySource).
type KeySource string

const (
	// KeySourceClient: the create body names the key (ClientKeys).
	KeySourceClient = KeySource(engine.KeySourceClient)
	// KeySourceGenerated: quarry asks the resource's KeyGenerator for one
	// (GeneratedKeys).
	KeySourceGenerated = KeySource(engine.KeySourceGenerated)
	// KeySourceClientOrGenerated: the create body names the key, or quarry
	// asks the resource's KeyGenerator for the key of a body that names
	// none (ClientOrGeneratedKeys).
	KeySourceClientOrGenerated = KeySource(engine.KeySourceClientOrGenerated)
	// KeySourceDatabase: the key columns' database defaults fill it
	// (DatabaseKeys).
	KeySourceDatabase = KeySource(engine.KeySourceDatabase)
)

// KeyGenerator makes the keys of created rows (GeneratedKeys, and
// ClientOrGeneratedKeys for a body that names none), given to Bind
// (WithKeyGenerator). Package quarrybind has generators of UUIDv7 and
// UUIDv4 keys; an application with keys of another kind implements it, over
// the write's instant (WriteTime) and the entropy it injects, so a test's keys
// are deterministic.
type KeyGenerator interface {
	// NewKey returns a new row's key: a value for each key column but the
	// tenant column, which the scope fills, in key order.
	NewKey(ctx context.Context) (Key, error)
}

// ClientKeys makes a create body carry the row's key, the default: every
// key column but the tenant column, which the scope fills, is a required
// member of the body.
func ClientKeys() ResourceOption {
	option := engine.ClientKeys()
	return option
}

// GeneratedKeys makes the server make each created row's key, and a create
// body naming a key column refused. The KeyGenerator that makes them is a
// dependency, not a fact of the declaration, so Bind takes it
// (WithKeyGenerator) and refuses the definition without one
// (ErrBindOptionMissing).
func GeneratedKeys() ResourceOption {
	option := engine.GeneratedKeys()
	return option
}

// ClientOrGeneratedKeys lets a create body name the row's key, as under
// ClientKeys, or leave it to the server, as under GeneratedKeys: every key
// column but the tenant column, which the scope fills, is an optional
// member of the body, which names all of them or none (E2090 naming the
// first it leaves out), and Bind takes the KeyGenerator that makes the key
// of each row whose body names none (WithKeyGenerator), refusing the
// definition without one (ErrBindOptionMissing). A named key a stored row
// holds conflicts as under ClientKeys (ErrConflict), so a client that names
// its key may retry a create (OnConflict on a target that holds the key:
// KeyConflict, or, on a tenant-scoped resource whose key does not hold the
// tenant column, a Unique over the tenant column and the key), and a batch
// may mix rows that name their key with rows that do not.
func ClientOrGeneratedKeys() ResourceOption {
	option := engine.ClientOrGeneratedKeys()
	return option
}

// DatabaseKeys makes the key columns' database defaults (an identity
// column, gen_random_uuid()) fill each created row's key, read back with
// the row, and a create body naming a key column refused. The catalog check
// (Provider.Check) refuses a key column but the tenant's that the database
// does not fill, as DatabaseDefault's.
func DatabaseKeys() ResourceOption {
	option := engine.DatabaseKeys()
	return option
}

// Default fills column with value when a create leaves its member out, on
// every provider alike, and a replace resets an absent optional member to
// it. DefaultOn scopes it to one of the two. value is held to what a server
// patch of the column takes, its type, enum, bounds and document schema
// included (ServerMergePatchMap), and the schema document gives it as the
// member's default in the create and the replace section it applies on.
// The column is a field a client or the server writes (`quarry:"patch"`,
// `"create"` or `"server"`), not required on a write the default applies
// on (its required tag), and has one default (Default, GeneratedDefault or
// DatabaseDefault); Define refuses any other.
func Default(column string, value any, opts ...DefaultOption) ResourceOption {
	option := engine.Default(column, value, opts...)
	return option
}

// GeneratedDefault is Default with a value the server computes for each
// row a create fills or a replace resets, such as one derived from the
// request's context. The function that computes it is Bind's
// (WithDefaultFunc), which refuses the definition without one
// (ErrBindOptionMissing). Its value is checked when the write runs, and the
// schema document gives the member no default. Define holds the column to
// Default's rules, DefaultOn's included.
func GeneratedDefault(column string, opts ...DefaultOption) ResourceOption {
	option := engine.GeneratedDefault(column, opts...)
	return option
}

// DefaultOption shapes a column's Default or GeneratedDefault.
type DefaultOption = engine.DefaultOption

// DefaultOn scopes a column's default to the writes ops lists, as a typed
// document member's default_on tag scopes its default: core.WriteCreate
// fills the column where a create leaves its member out (a create body, a
// batch create, ServerCreateMap, an upsert's insert), and
// core.WriteReplace resets it to the default where a replace body leaves
// its member out. Without DefaultOn the default applies on both. A patch
// writes no row whole, so it leaves no column out for a default to fill:
// Define refuses core.WritePatch, as it refuses a list of no write and a
// second DefaultOn on one default.
func DefaultOn(ops ...core.WriteOperations) DefaultOption {
	option := engine.DefaultOn(ops...)
	return option
}

// DatabaseDefault leaves column, which the resource never writes, to the
// database's default on create, and reads the value back with the row.
// Define refuses a column a client or the server writes, the key (see
// DatabaseKeys), the tenant, soft-delete or a lifecycle column, a computed
// column, and a column with another default. A database default on a column
// the resource writes is never consulted: quarry always sends that column,
// so every provider stores the same row. The catalog check (Provider.Check,
// or the resource's first request) refuses, with a *quarryerr.DeclarationError,
// a column the database does not fill: one with no default of its own or of
// its domain that is no identity, no generated column and not SQLite's
// rowid, where an insert would store NULL or fail on NOT NULL.
func DatabaseDefault(column string) ResourceOption {
	option := engine.DatabaseDefault(column)
	return option
}

// Unique declares a unique constraint the table holds under name over
// columns, which the application's migrations create: quarry creates no
// constraint. Define refuses a name that is no SQL identifier or that two
// declarations share, no column, a column named twice, and a column that is
// not one of T's or is computed (ReadExpr).
//
// Two rows holding NULL in one of columns do not conflict, unless the table's
// constraint is PostgreSQL's NULLS NOT DISTINCT, which the catalog check reads
// and no option declares.
//
// A filter on the constraint's first column, or on its first beside the
// tenant's, costs as one on an indexed field (core.WithMaxCost).
func Unique(name string, columns ...string) ResourceOption {
	option := engine.Unique(name, columns...)
	return option
}

// LiveUnique declares a unique constraint, as Unique does, that holds among
// the live rows alone: a soft-deleted row's values of columns are free for
// another row to take, and restoring a row whose values a live row has
// taken since is a conflict. The table holds it as a unique index partial
// on the deleted column being NULL:
//
//	CREATE UNIQUE INDEX widgets_name ON widgets (tenant_id, name) WHERE deleted_at IS NULL;
//
// Define refuses it on a resource without a deleted column (DeletedColumn),
// whose every row is live, and refuses what it refuses of Unique. A foreign
// key cannot reference a partial index, so no relation references it, and
// a filter on its columns costs as indexed only where a field's indexed tag
// says so: the index serves no request that reads deleted rows.
func LiveUnique(name string, columns ...string) ResourceOption {
	option := engine.LiveUnique(name, columns...)
	return option
}

// UniqueConstraint is a declared unique constraint, as
// Table.UniqueConstraints and Declaration.UniqueConstraints return it.
type UniqueConstraint struct {
	// Name is the constraint's name, which a violation of it carries
	// (quarryerr.ConstraintError.Constraint).
	Name string
	// Columns are its columns in the order they were declared, the tenant's
	// among them where the constraint holds within a tenant.
	Columns []string
	// Members are the JSON names of the members a body of a create, a patch
	// or a replace may give the columns' values by, in the columns' order. A
	// column the server alone fills, the tenant's above all, has none.
	Members []string
	// Live reports a constraint that holds among the live rows alone
	// (LiveUnique).
	Live bool
}

// uniqueConstraints are declared as the public type names them.
func uniqueConstraints(declared []engine.UniqueConstraint) []UniqueConstraint {
	constraints := make([]UniqueConstraint, len(declared))
	for i, u := range declared {
		constraints[i] = UniqueConstraint(u)
	}
	return constraints
}

// DefaultMaxRows is the most rows a multi-row write reaches when neither
// the resource (WriteLimits) nor the call (WithLimits) bounds it.
const DefaultMaxRows = engine.DefaultMaxRows

// DefaultMaxPairs is the most junction rows one write's membership changes
// name when neither the resource (WriteLimits) nor the call (WithLimits)
// bounds them: ten owners at patch.DefaultMaxRelationValues keys each, or
// every row of a DefaultMaxRows batch at 20.
const DefaultMaxPairs = engine.DefaultMaxPairs

// Limits bound a multi-row write: a create batch, an update by a filter or
// by keys, and an update batch. Zero takes the default; a negative limit
// is refused.
type Limits struct {
	// MaxRows is the most rows the write reaches: a batch of more, a key
	// target naming more, or a filter matching more is refused with
	// ErrTooManyRows, and nothing is written. Zero is DefaultMaxRows.
	MaxRows int
	// MaxParameters is the most parameters one statement of a batch binds,
	// which chunks it. Zero is the dialect's parameter budget.
	MaxParameters int
	// MaxPairs is the most junction rows the write's relation membership
	// changes name: the rows it writes times the keys its relation
	// operations name, summed over the operations and the relations (a
	// create row's members, an update's patch for each target row). A
	// create or a key target past it is E2098, matching ErrTooManyRows,
	// naming the relation whose changes pass it (details.field), before
	// any statement runs; a filter target holds at most MaxPairs
	// over its patch's keys rows, and one that matches more is refused as
	// one past MaxRows is, before anything is written. A replace's removal
	// of the members it leaves out is not counted: the pairs stored bound
	// it, not the request. Zero is DefaultMaxPairs.
	MaxPairs int
}

// WriteLimits sets the resource's Limits for every multi-row write; a
// call's WithLimits overrides them limit by limit, and a limit neither sets
// takes its default. Define refuses a negative limit.
func WriteLimits(l Limits) ResourceOption {
	option := engine.WriteLimits(engine.Limits(l))
	return option
}

// Operations names the verbs the resource serves a client: the schema
// document's operations (client.Schema.Operations), which clients and
// admin interfaces offer. A resource without the option serves every verb
// it can, in the order list, facets, get, create, replace, update, delete,
// restore. Operations() names none: a
// resource registered for its schema document alone, such as a relation's
// target that no route serves, offers no verb. Define refuses an
// operation the resource does not serve, a write of one declared
// UnverifiedKey among them, and one named twice. Code of the
// application's own is not held to it: the server calls every verb, but
// for a write under UnverifiedKey.
func Operations(ops ...Operation) ResourceOption {
	option := engine.Operations(ops...)
	return option
}

// ColumnExpr is a computed column's SQL expression for the dialect of the
// provider the resource is built on: trusted application SQL, never request
// text, naming the resource's own columns qualified by its table.
// New calls it once, with its provider's dialect, so one
// declaration serves whichever provider an application's configuration
// opens; it returns an error, such as filtersql.ErrUnsupportedDialect, for a
// dialect it cannot serve, and New fails.
type ColumnExpr func(filtersql.Dialect) (string, error)

// SQL is a ColumnExpr that every dialect reads alike.
func SQL(sql string) ColumnExpr {
	columnExpr := engine.SQL(sql)
	converted := ColumnExpr(columnExpr)
	return converted
}

// ReadExpr reads column through expr instead of the table's column: a value
// the table holds in no column, such as a count of related rows, a
// many-to-many's keys as an array, or a nullable column read through
// coalesce. Every statement selects the expression as `(sql) AS column`, so
// a list's page and an update's RETURNING scan it into the column's field,
// and a field tagged filter, sort, facet or search compiles those against
// the same expression, as does a server policy naming the column
// (filter.ResourceSchema.PolicyField), hidden or not filterable.
// New resolves the expression once, for its provider's dialect; a
// dialect the expression refuses fails New, naming the table, the
// column and the dialect.
//
// A computed column must be read, and cannot be the key, the tenant or the
// deleted column, be patched, stamped or incremented, hold document paths or
// element members, or correlate a relation. A relation to the resource
// filters by it through the same expression. The resource's schemas
// (FilterSchema, SortSchema, SearchSchema) and its schema document name the
// column; the filter schema carries the resolved expressions
// (filter.ResourceSchema.Computed), quarryplan.ListQuery's statements
// included.
func ReadExpr(column string, expr ColumnExpr) ResourceOption {
	option := engine.ReadExpr(column, engine.ColumnExpr(expr))
	return option
}

// DefaultExpandLimit is the most related rows an expansion of a relation
// carries per owner (ExpandLimit overrides it): fewer than an include's
// DefaultMaxIncludePerRelation keys, as a row weighs more than its key.
const DefaultExpandLimit = engine.DefaultExpandLimit
