package engine

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// Definition is what the engine needs of a root Definition[T].
type Definition struct {
	Decl *Declared
	// Root is the root's *Declaration, which Model.Declarations hands back.
	Root any
	// ResourceOf is a core bound from the definition, as the root's
	// *Resource[T].
	ResourceOf func(*Core) any
}

// Declared is everything of a resource that neither T nor a provider
// decides at run time: the schemas, the columns and the options, checked by
// define. A Definition holds one and never changes it; a Model holds a copy
// of each member's, its relations added; bind copies one into each
// resource it builds, schemas cloned, so what binding resolves per
// provider (computed columns) changes its copy alone.
type Declared struct {
	// Cfg is shared by every parser, so limits, codec and clock apply
	// consistently through the resource API; gen generated the schemas. A
	// definition's has no clock: bind gives each resource a copy holding
	// the one WithClock gave it.
	Cfg     *core.ParserConfig
	Gen     *core.SchemaGenerator
	decoder core.JSONDecoder

	FilterSchema *filter.ResourceSchema
	sortSchema   *filter.SortSchema
	searchSchema *filter.SearchSchema
	PatchSchema  *patch.PatchSchema
	// ServerPatchSchema admits the server's own writes: patchSchema's
	// paths, the `quarry:"create"` fields and the `quarry:"server"` fields
	// (ParseServerMergePatch).
	ServerPatchSchema *patch.PatchSchema
	// createSchema holds a create body's members: the `quarry:"patch"` and
	// `quarry:"create"` fields, the key columns a client sends (ClientKeys,
	// ClientOrGeneratedKeys) and the memberships of writable relations.
	createSchema *patch.PatchSchema

	// rowType is T, the type Key reads a row of, and rowsType []T, the
	// type a result's rows are scanned into (RowSlice).
	rowType  reflect.Type
	rowsType reflect.Type
	// PartialRow wraps a row of T as the *Partial[T] a read under a field
	// mask holds without T (partialRowOf), an expansion of the resource
	// and a route's page (PartialItems): the one function of T the core
	// calls.
	PartialRow func(row reflect.Value, mask *FieldMask) any
	// RowApplier applies a patch to a row of T: an update's as the store
	// leaves the row (judgedRows), and a parsed one to a value the
	// application holds (quarry.Resource.ApplyValidatedPatch).
	RowApplier patch.RowApplier
	Table      string
	// PK are the key columns, in key order, keyOption the option that
	// declared them, as a refusal names it, and keyUnverified reports
	// UnverifiedKey.
	PK []string
	// keyTypes are the types of PK's columns, in its order (keyColumns).
	keyTypes      []core.TypeInfo
	keyOption     string
	keyUnverified bool
	tenant        string
	// global is Global: a resource with no tenant column whose scope's
	// tenant reaches every row (tenancy).
	global      bool
	deleted     string
	pageSize    int
	maxPageSize int
	// maxOffset is the most rows a list request skips (OffsetPaging), 0 for
	// a resource that pages by cursor alone.
	maxOffset int
	// groupBounds bound one request's grouping (MaxGroups, MaxAggregates).
	groupBounds filter.GroupingBounds
	// maxExpand is the most related rows a page expands (MaxExpandRows).
	maxExpand int
	// expandDepth is the most relations of a path a list expands
	// (ExpandDepth).
	expandDepth int
	// estimateThreshold is the estimate below which an estimated total is
	// counted (EstimateThreshold).
	estimateThreshold int64
	// totals are the totals a list request may ask for and the rows their
	// counts read (EstimatedTotalsOnly, TotalsUpTo, TotalsUnbounded).
	totals listTotals
	// maxAggregatedRows is the most matched rows a list's facets and its
	// groups aggregate (MaxAggregatedRows).
	maxAggregatedRows int64
	// TenantColumn is the tenant column's type, nil without one: each
	// resource bound from the declaration roots a tenant graph of its own
	// at it (NewTenantNode).
	TenantColumn *tenantColumn
	// accepted are the query parameters the endpoint reads itself
	// (AcceptParams).
	accepted []string
	// searchParam is the query parameter the search schema advertises when
	// it is not filter.ParamSearch; ParseList reads the search from either.
	searchParam string
	// read are the columns the resource reads, in field order, and
	// sqlTypes the declared database types among them (ColumnType);
	// tableColumns is every column of T, columnOrder the same in field
	// order, and columnFields the field holding each.
	read         []string
	sqlTypes     map[string]core.SQLType
	tableColumns map[string]reflect.Type
	columnOrder  []string
	columnFields map[string]*core.Field
	// scalars are the scalar types of the document columns their storage
	// declares one for (filter.ScalarStorage): the type the column holds.
	scalars map[string]core.TypeInfo
	// enums are the database enums of the columns their fields declare
	// one (storage:"enum"), by column: the labels that order its values.
	enums map[string]*core.Enum
	// undecodable holds why a read column's type, an sql.Scanner the
	// resource does not declare JSON, cannot be decoded as a stored
	// document (jsonkeys.CheckDecodable): RowScanner refuses ScanJSON on it.
	undecodable map[string]error
	// textDocuments are the read columns whose fields hold a document no
	// driver reads from text (heldAsText), which a scan decodes where the
	// result reports the column one of text (backend.Rows.Documents).
	textDocuments []string
	// scannedLists are the read columns declared no type whose fields hold
	// a list that scans itself, which a result reads otherwise where the
	// catalog declares the column a native array (rulesFor).
	scannedLists []string
	// access is what a request may learn of each column of T (ReadColumns,
	// QueryOnlyColumns).
	access map[string]columnAccess
	// maskable maps the names a list's field mask may name to their
	// fields' JSON members and columns (maskableFields).
	maskable map[string]maskField
	// readExprs are the computed columns (ReadExpr); nil without any.
	readExprs *computedColumns
	// optionalKey are the create body members of the key columns a body
	// names under ClientOrGeneratedKeys, all or none of them, in key
	// order; nil under any other key source.
	optionalKey []string
	// writes are how the resource's rows are written: the lifecycle
	// columns, the key source, the defaults, the unique constraints, the
	// write limits and the operations it serves.
	writes writeDeclaration
}

// newResourceConfig is the configuration of a resource no option changes.
func newResourceConfig() resourceConfig {
	cfg := resourceConfig{
		pk: []string{core.DefaultPrimaryKey}, pageSize: filtersql.DefaultListLimit, maxPage: filtersql.MaxListLimit,
		maxExpandRows: DefaultMaxExpandRows, expandDepth: DefaultExpandDepth, estimateThreshold: DefaultEstimateThreshold,
		totalsUpTo: DefaultTotalsUpTo, maxAggregatedRows: DefaultMaxAggregatedRows,
	}
	return cfg
}

// RowType is T, the resource's row type.
func (r *Declared) RowType() reflect.Type {
	return r.rowType
}

// Define is quarry.Define's declaration without what depends on T: rowType
// is T. A refusal names the resource's table once, here; the phases name
// what they refuse within it.
func Define(table string, rowType reflect.Type, opts []ResourceOption) (*Declared, error) {
	cfg := newResourceConfig()
	for _, opt := range opts {
		opt(&cfg)
	}
	if !core.IsIdentifier(table) {
		err := fmt.Errorf("quarry: resource table %q is not a SQL identifier", table)
		return nil, err
	}
	r, err := declareResource(table, rowType, cfg)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", table, err)
		return nil, err
	}
	return r, nil
}

// declareResource runs define's phases in order, each over what the ones
// before it resolved, and stops at the first refusal: the options, the
// schemas T's struct tags generate, T's columns, the schemas as the
// options shape them, the columns a request reads, how each column is
// stored, what a request's fields name, the writes, and the applier of the
// patch schemas' patches.
func declareResource(table string, rowType reflect.Type, cfg resourceConfig) (*Declared, error) {
	err := checkResourceConfig(cfg)
	if err != nil {
		return nil, err
	}
	r := newDeclaration(table, rowType, cfg)
	err = r.generateSchemas(cfg)
	if err != nil {
		return nil, err
	}
	walk, err := r.resolveColumns(cfg)
	if err != nil {
		return nil, err
	}
	err = r.resolveSchemas(cfg)
	if err != nil {
		return nil, err
	}
	err = r.resolveReads(cfg, walk)
	if err != nil {
		return nil, err
	}
	err = r.resolveStorage(cfg)
	if err != nil {
		return nil, err
	}
	err = r.resolveQueryFields()
	if err != nil {
		return nil, err
	}
	r.writes, err = r.declareWrites(cfg)
	if err != nil {
		return nil, err
	}
	for _, u := range r.writes.uniqueConstraints(r.deleted) {
		r.FilterSchema.Unique = append(r.FilterSchema.Unique, filter.UniqueColumns{Columns: u.Columns, LiveOn: u.LiveOn})
	}
	err = r.declareApplier()
	if err != nil {
		return nil, err
	}
	return r, nil
}

// declareApplier builds the applier of the resource's patches and holds
// the patch schemas, as the options customized them, to what it can write.
func (r *Declared) declareApplier() error {
	applier, err := patch.NewRowApplier(r.Gen, r.Cfg, r.rowType)
	if err != nil {
		return err
	}
	for _, schema := range []*patch.PatchSchema{r.PatchSchema, r.ServerPatchSchema} {
		err = applier.CheckSchema(schema)
		if err != nil {
			return err
		}
	}
	r.RowApplier = applier
	return nil
}

// checkResourceConfig refuses a value two options set, options that
// contradict each other and a limit out of its range.
func checkResourceConfig(cfg resourceConfig) error {
	if cfg.repeated != nil {
		return cfg.repeated
	}
	if cfg.pageSize <= 0 || cfg.maxPage < cfg.pageSize {
		err := fmt.Errorf("page size %d must be positive and at most the maximum %d", cfg.pageSize, cfg.maxPage)
		return err
	}
	if cfg.maxOffset != nil && (*cfg.maxOffset < 0 || *cfg.maxOffset > math.MaxInt32) {
		err := fmt.Errorf("OffsetPaging(%d): the largest offset is positive, at most %d, or 0 for the default", *cfg.maxOffset, math.MaxInt32)
		return err
	}
	// A path's relations each count against the relations a list includes
	// and expands, so a longer one is unreachable.
	if cfg.expandDepth < 1 || cfg.expandDepth > filtersql.MaxIncludes {
		err := fmt.Errorf("ExpandDepth(%d): a path is 1 to %d relations, the most a list includes and expands", cfg.expandDepth, filtersql.MaxIncludes)
		return err
	}
	if cfg.maxExpandRows <= 0 {
		err := fmt.Errorf("MaxExpandRows %d is not positive", cfg.maxExpandRows)
		return err
	}
	if cfg.estimateThreshold < 0 {
		err := fmt.Errorf("EstimateThreshold %d is negative", cfg.estimateThreshold)
		return err
	}
	if cfg.totalsUpTo < 1 {
		err := fmt.Errorf("TotalsUpTo(%d): a total's bound is at least 1", cfg.totalsUpTo)
		return err
	}
	if cfg.maxAggregatedRows < 1 || cfg.maxAggregatedRows == math.MaxInt64 {
		err := fmt.Errorf("MaxAggregatedRows(%d): a list aggregates at least 1 row, and fewer than the greatest int64", cfg.maxAggregatedRows)
		return err
	}
	if cfg.maxGroups != nil && (*cfg.maxGroups < 1 || *cfg.maxGroups >= math.MaxInt32) {
		err := fmt.Errorf("MaxGroups(%d): a list answers at least 1 group", *cfg.maxGroups)
		return err
	}
	if cfg.maxAggregates != nil && *cfg.maxAggregates < 1 {
		err := fmt.Errorf("MaxAggregates(%d): a request names at least 1 aggregate", *cfg.maxAggregates)
		return err
	}
	if cfg.global && cfg.tenant != "" {
		err := fmt.Errorf("Global and TenantColumn(%q) exclude each other: a global resource's rows belong to no tenant", cfg.tenant)
		return err
	}
	return nil
}

// newDeclaration is the declaration of what cfg states outright, before
// any phase resolves the rest.
func newDeclaration(table string, rowType reflect.Type, cfg resourceConfig) *Declared {
	totals := listTotals{estimatedOnly: cfg.estimatedTotalsOnly, upTo: cfg.totalsUpTo}
	if cfg.totalsUnbounded {
		totals.upTo = 0
	}
	keyOption, declared := cfg.setBy[valueKey]
	if !declared {
		keyOption = "PrimaryKey(" + quotedList(cfg.pk) + ") (the default)"
	}
	r := &Declared{
		rowType:           rowType,
		rowsType:          reflect.SliceOf(rowType),
		Table:             table,
		PK:                cfg.pk,
		keyOption:         keyOption,
		keyUnverified:     cfg.keyUnverified,
		tenant:            cfg.tenant,
		global:            cfg.global,
		deleted:           cfg.deleted,
		pageSize:          cfg.pageSize,
		maxPageSize:       cfg.maxPage,
		maxOffset:         cfg.offsetBound(),
		groupBounds:       cfg.groupBounds(),
		maxExpand:         cfg.maxExpandRows,
		expandDepth:       cfg.expandDepth,
		estimateThreshold: cfg.estimateThreshold,
		totals:            totals,
		maxAggregatedRows: cfg.maxAggregatedRows,
		accepted:          slices.Clone(cfg.accepted),
	}
	return r
}

// resolveColumns resolves T's columns from the fields the generator walks,
// and refuses an option naming a column T lacks or a writability tag on a
// column quarry writes itself. It returns the walk, whose fields a list's
// mask names (resolveReads).
func (r *Declared) resolveColumns(cfg resourceConfig) (*core.StructFields, error) {
	walk, err := r.Gen.StructFields(r.rowType)
	if err != nil {
		return nil, err
	}
	order, fieldsByColumn, err := resourceColumns(r.Gen, walk)
	if err != nil {
		return nil, err
	}
	columns := make(map[string]reflect.Type, len(order))
	for name, f := range fieldsByColumn {
		columns[name] = f.Type()
	}
	err = checkKeyColumns(cfg.pk, columns, r.rowType)
	if err != nil {
		return nil, err
	}
	for _, c := range []struct{ option, column string }{{"tenant", cfg.tenant}, {"deleted", cfg.deleted}} {
		if c.column == "" {
			continue
		}
		_, ok := columns[c.column]
		if !ok {
			err = fmt.Errorf("%s column %q is not a column of %s", c.option, c.column, gowalker.TypeText(r.rowType))
			return nil, err
		}
	}
	err = checkDeletedColumn(cfg, columns[cfg.deleted])
	if err != nil {
		return nil, err
	}
	r.columnOrder = order
	r.columnFields = fieldsByColumn
	r.tableColumns = columns
	err = r.checkWritableColumns(cfg)
	if err != nil {
		return nil, err
	}
	err = r.optionalKeyMembers(cfg.keys)
	if err != nil {
		return nil, err
	}
	return walk, nil
}

// resolveSchemas shapes the generated schemas as the options declare them
// (search mode, CustomizeSchemas), adds the system fields and the key, and
// resolves the column facts the schemas carry: the enums, the tenant
// column's type and the documents' scalars.
func (r *Declared) resolveSchemas(cfg resourceConfig) error {
	err := r.setSearchMode(cfg.search)
	if err != nil {
		return err
	}
	err = r.customizeSchemas(cfg.customize)
	if err != nil {
		err = fmt.Errorf("customizing schemas: %w", err)
		return err
	}
	err = r.checkSearchLanguage()
	if err != nil {
		return err
	}
	r.enums, err = enumColumns(r.Gen, r.columnFields)
	if err != nil {
		return err
	}
	r.FilterSchema.SystemFields = systemFields(r.Table, cfg, r.tableColumns, r.columnFields, r.enums)
	err = checkSystemFields(r.FilterSchema.SystemFields)
	if err != nil {
		return err
	}
	indexed := indexedColumns(cfg)
	markIndexed(r.FilterSchema.Fields, indexed)
	markIndexed(r.FilterSchema.SystemFields, indexed)
	r.FilterSchema.PrimaryKey = slices.Clone(cfg.pk)
	r.FilterSchema.TenantColumn = cfg.tenant
	r.setSearchParam()
	err = r.checkQueryParams(r.FilterSchema)
	if err != nil {
		return err
	}
	if cfg.tenant != "" {
		r.TenantColumn, err = newTenantColumn(r.Table, cfg.tenant, r.tableColumns[cfg.tenant])
		if err != nil {
			return err
		}
	}
	r.scalars, err = scalarColumns(r.Gen, r.columnFields)
	return err
}

// resolveReads resolves the columns a request reads (ReadColumns), those
// it reads through an expression (ReadExpr) and those it may only query by
// (QueryOnlyColumns), what a request may learn of each, and the fields a
// list's mask may name; walk is T's walk (resolveColumns).
func (r *Declared) resolveReads(cfg resourceConfig, walk *core.StructFields) error {
	read, err := readColumns(cfg, r.tableColumns)
	if err != nil {
		return err
	}
	r.readExprs, err = newComputedColumns(r.Table, cfg, r.tableColumns, read)
	if err != nil {
		return err
	}
	err = r.readExprs.checkDocuments(r.FilterSchema, r.sortSchema)
	if err != nil {
		return err
	}
	err = r.checkComputedPatches()
	if err != nil {
		return err
	}
	err = r.checkIdentityPatches()
	if err != nil {
		return err
	}
	err = r.checkTaggedPairs()
	if err != nil {
		return err
	}
	err = r.checkRequiredWrites()
	if err != nil {
		return err
	}
	for _, name := range r.columnOrder {
		if read == nil || read[name] {
			r.read = append(r.read, name)
		}
	}
	queryOnly, err := queryOnlyColumns(cfg, r.tableColumns, read)
	if err != nil {
		return err
	}
	r.access = columnAccesses(r.tableColumns, read, queryOnly)
	r.maskable, err = maskableFields(r.Gen, walk, r.columnFields, r.access)
	if err != nil {
		return err
	}
	err = checkRowMembers(walk.Type())
	return err
}

// resolveStorage resolves the database type each column is stored as
// (sqlTypes), the key's among them (keyTypes), and refuses a read column no
// row scan can fill.
func (r *Declared) resolveStorage(cfg resourceConfig) error {
	var err error
	r.sqlTypes, err = sqlTypes(cfg, r.tableColumns, r.Gen, r.columnFields)
	if err != nil {
		return err
	}
	r.keyTypes = make([]core.TypeInfo, len(r.PK))
	for i, column := range r.PK {
		r.keyTypes[i] = r.columnTypeInfo(column)
	}
	err = r.checkScannable()
	if err != nil {
		return err
	}
	for _, name := range r.read {
		if r.heldAsText(name) {
			r.textDocuments = append(r.textDocuments, name)
		}
		scans := scansList(r.columnFields[name].Type())
		if scans && r.sqlTypes[name] == "" {
			r.scannedLists = append(r.scannedLists, name)
		}
	}
	return nil
}

// resolveQueryFields refuses a field a request sorts, filters, facets or
// searches by over a column it may not learn (checkUnreadColumns), and a
// relation of a relation tag that correlates on a column the resource
// does not store, or groups related keys by other columns than its key;
// then it gives each relation the fields it correlates by.
func (r *Declared) resolveQueryFields() error {
	err := r.checkUnreadColumns(r.FilterSchema.Fields, sortKeys(r.sortSchema), searchFields(r.searchSchema))
	if err != nil {
		return err
	}
	for _, f := range r.FilterSchema.Fields {
		if f.Relation == nil || f.RelatedBy != nil {
			continue
		}
		owner := f.Relation.OwnerColumns()
		for _, c := range owner {
			_, ok := r.tableColumns[c]
			if !ok {
				err = fmt.Errorf("relation %q correlates on %q, which is not a column of %s", f.ExternalName, c, gowalker.TypeText(r.rowType))
				return err
			}
			if r.computed(c) {
				err = computedCorrelation(f.ExternalName, c)
				return err
			}
		}
		if (f.Includable || f.Facetable) && !slices.Equal(owner, r.PK) {
			err = fmt.Errorf("relation %q: an include or facet groups related keys by the owner's key (%s), and the relation correlates on %s",
				f.ExternalName, strings.Join(r.PK, ", "), strings.Join(owner, ", "))
			return err
		}
		f.RelatedBy = r.correlationFields(owner)
	}
	return nil
}

// Bind is the resource core of d on provider p (quarry.Definition.Bind,
// quarry.Model.Bind): d copied with schemas of its own, filterSchema among them,
// its node in the tenant graph, the dependencies given checked against
// what d declares, and the checks that need p. A model's relations reach
// across its members' filter schemas, so a model clones them together and
// hands each member its own (filter.CloneSchemas).
func (d *Declared) Bind(p *Provider, given bindConfig, filterSchema *filter.ResourceSchema, node *tenantNode) (*Core, error) {
	if p == nil {
		err := fmt.Errorf("quarry: %s: no provider", d.Table)
		return nil, err
	}
	tenancy := d.tenancy()
	if p.requireTenancy && tenancy == TenancyNone {
		err := fmt.Errorf("quarry: %s: %w", d.Table, ErrTenancyUndeclared)
		return nil, err
	}
	bound, err := d.bindWith(given)
	if err != nil {
		return nil, err
	}
	decl := d.clone(filterSchema)
	if given.clock != nil {
		cfg := *d.Cfg
		cfg.Clock = given.clock
		decl.Cfg = &cfg
	}
	r := &Core{
		Declared:   decl,
		members:    newWriteSchemas(&decl),
		bindings:   bound,
		expansions: map[string]*expansion{},
		tenantNode: node,
		doc:        NewDocumentCache(),
		kept:       new(keptStatements),
		provider:   p,
		dialect:    p.dialect,
		exec:       p.db.Writer(),
		reads:      p.db.Reader(),
	}
	err = r.checkSearchSupport()
	if err != nil {
		return nil, err
	}
	r.FilterSchema.Computed, err = r.readExprs.resolve(r.dialect)
	if err != nil {
		return nil, err
	}
	r.computedSQL = r.FilterSchema.ComputedSQL()
	err = filtersql.CheckKeys(r.FilterSchema, r.dialect)
	if err != nil {
		unsupported := &quarryerr.UnsupportedError{Provider: p.name, Capability: "the key the schema declares"}
		err = fmt.Errorf("quarry: %s: %w: %w", r.Table, unsupported, err)
		return nil, err
	}
	err = filtersql.CheckFacets(r.FilterSchema, r.dialect)
	if err != nil {
		unsupported := &quarryerr.UnsupportedError{Provider: p.name, Capability: "the facets the schema declares"}
		err = fmt.Errorf("quarry: %s: %w: %w", r.Table, unsupported, err)
		return nil, err
	}
	err = filtersql.CheckGroups(r.FilterSchema, r.dialect)
	if err != nil {
		unsupported := &quarryerr.UnsupportedError{Provider: p.name, Capability: "the groups and aggregates the schema declares"}
		err = fmt.Errorf("quarry: %s: %w: %w", r.Table, unsupported, err)
		return nil, err
	}
	r.Desc = r.descriptor()
	r.scanRules, err = r.RowRules()
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", r.Table, err)
		return nil, err
	}
	return r, nil
}

// clone is a copy of d whose schemas are d's cloned, filterSchema the
// filter schema's clone: what a model (its relations) or a bound resource
// (bind's computed columns) changes and d never does. Everything else
// define fixed is shared, read-only.
func (d *Declared) clone(filterSchema *filter.ResourceSchema) Declared {
	c := *d
	c.FilterSchema = filterSchema
	c.sortSchema = d.sortSchema.Clone()
	c.searchSchema = d.searchSchema.Clone()
	c.PatchSchema = d.PatchSchema.Clone()
	c.ServerPatchSchema = d.ServerPatchSchema.Clone()
	c.createSchema = d.createSchema.Clone()
	return c
}
