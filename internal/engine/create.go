package engine

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/sqlplan"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// Create is quarry.Resource.Create's result, its rows untyped.
func (r *Core) Create(ctx context.Context, rows []*CreateRequest, s Scope, opts []CreateOption) (RowsCreate, error) {
	err := r.ready(ctx, s)
	if err != nil {
		return RowsCreate{}, err
	}
	composed, err := r.composeCreate(ctx, rows, s, opts)
	if err != nil {
		return RowsCreate{}, err
	}
	if composed.upsert != nil {
		upserted, upsertErr := r.upsert(ctx, composed, s)
		return upserted, upsertErr
	}
	sink := newCreateSink(r, composed)
	err = r.exec.Insert(ctx, composed.req, composed.form, sink)
	if err != nil {
		r.locateRefused(ctx, composed, err)
		return RowsCreate{}, err
	}
	created, err := sink.result()
	return created, err
}

// RowsCreate is a CreateResult as the core builds it, its rows untyped
// (typedCreate).
type RowsCreate struct {
	Created      RowSlice
	Updated      RowSlice
	Existing     RowSlice
	Indexes      *CreateIndexes
	RelationRows int64
}

// CreatePlan is a create compiled for its resource's provider.
type CreatePlan struct {
	// Inserts are the INSERT … RETURNING statements of the rows, in the
	// create's order, each returning the resource's Columns of the rows
	// from First, Rows of them. Run them in order.
	Inserts []CreateChunk

	req     backend.InsertRequest
	dialect filtersql.Dialect
	table   string
}

// CreateChunk is one INSERT of a create's rows.
type CreateChunk struct {
	First, Rows int
	Statement
}

// HasRelations reports whether the plan writes pairs of its inserted rows.
func (p *CreatePlan) HasRelations() bool {
	hasPairs := p.req.HasPairs()
	return hasPairs
}

// Admits reports whether the plan's scope holds a policy every row must pass.
func (p *CreatePlan) Admits() bool {
	admits := p.req.Admit != nil
	return admits
}

// Relations are the statements that write the pairs of the rows of owners.
func (p *CreatePlan) Relations(owners []Key) ([]Statement, error) {
	stmts, err := sqlplan.InsertRelations(p.dialect, p.req, owners)
	if err != nil {
		return nil, err
	}
	out := make([]Statement, len(stmts))
	for i, st := range stmts {
		out[i] = Statement{SQL: st.SQL, Args: st.Args}
	}
	return out, nil
}

// Reread is the statement that reads the rows of owners again after Relations.
func (p *CreatePlan) Reread(owners []Key) (*Statement, error) {
	stmt, err := sqlplan.RereadInserted(p.dialect, p.req, owners)
	if err != nil || stmt == nil {
		return nil, err
	}
	reread := new(Statement(*stmt))
	return reread, nil
}

// BuildCreate compiles a create of rows under scope s.
func (a *Resource) BuildCreate(ctx context.Context, rows []*CreateRequest, s Scope, opts ...CreateOption) (*CreatePlan, error) {
	r := a.Core
	composed, err := r.composeCreate(ctx, rows, s, opts)
	if err != nil {
		return nil, err
	}
	if composed.upsert != nil {
		err = fmt.Errorf("quarry: %s: quarryplan.Create: OnConflict composes an insert, a locked read and an update batch, each from the last's rows, which no plan of statements holds: %w", r.Table, quarryerr.ErrUnsupported)
		return nil, err
	}
	compiled, err := sqlplan.CompileInsert(r.dialect, composed.req, composed.form)
	if err != nil {
		return nil, err
	}
	plan := &CreatePlan{req: composed.req, dialect: r.dialect, table: r.Table}
	for _, chunk := range compiled.Chunks {
		plan.Inserts = append(plan.Inserts, CreateChunk{First: chunk.First, Rows: chunk.Rows, Statement: Statement(chunk.Statement)})
	}
	return plan, nil
}

// composedCreate is a create composed for the provider's executor: the
// insert, and each row's key as the database holds it, with its identity
// (keyColumns.identity), by which its returned row is told; nil when the
// database fills the keys, whose rows come back in the request's order.
// upsert is the conflict handling of a create with OnConflict, nil for
// none.
type composedCreate struct {
	req backend.InsertRequest
	// form is req's form where the resource keeps it (insertForm), nil
	// where the executor compiles it.
	form   *sqlplan.InsertForm
	keys   []Key
	ids    []string
	upsert *composedUpsert
}

// subset is the create of the rows at positions alone, in their order:
// an insert of those rows, their pairs and their identities.
func (c composedCreate) subset(positions []int) composedCreate {
	part := c
	part.req.Rows = pick(c.req.Rows, positions)
	part.req.Bodies = pick(c.req.Bodies, positions)
	part.req.Relations = make([]backend.InsertRelation, len(c.req.Relations))
	for i, rel := range c.req.Relations {
		rel.Targets = pick(rel.Targets, positions)
		part.req.Relations[i] = rel
	}
	if c.ids != nil {
		part.keys = pick(c.keys, positions)
		part.ids = pick(c.ids, positions)
	}
	if c.upsert != nil {
		upsert := *c.upsert
		upsert.identities = pick(c.upsert.identities, positions)
		upsert.values = pick(c.upsert.values, positions)
		if c.upsert.merges != nil {
			upsert.merges = pick(c.upsert.merges, positions)
		}
		part.upsert = &upsert
	}
	return part
}

// pick is the elements of s at positions, in their order.
func pick[E any](s []E, positions []int) []E {
	picked := make([]E, len(positions))
	for i, at := range positions {
		picked[i] = s[at]
	}
	return picked
}

// composeCreate composes rows under s (Create).
func (r *Core) composeCreate(ctx context.Context, rows []*CreateRequest, s Scope, opts []CreateOption) (composedCreate, error) {
	cfg := newCreateConfig(opts)
	limits, err := r.limits(cfg.limits)
	if err != nil {
		return composedCreate{}, err
	}
	if len(rows) > limits.MaxRows {
		err = quarryerr.NewError(quarryerr.CodeTooManyCreateRows, fmt.Sprintf("a create batch holds at most %d rows", limits.MaxRows),
			quarryerr.WithIndex(limits.MaxRows), quarryerr.WithCause(ErrTooManyRows))
		return composedCreate{}, err
	}
	for i, row := range rows {
		err = r.ownsCreate(row, i)
		if err != nil {
			return composedCreate{}, err
		}
	}
	var target conflictTarget
	if cfg.conflict != nil {
		target, err = r.checkConflict(*cfg.conflict, rows)
		if err != nil {
			return composedCreate{}, err
		}
	}
	now := r.Cfg.Now()
	scope, err := r.bindUpdateScope(s, now)
	if err != nil {
		return composedCreate{}, err
	}
	if cfg.conflict != nil {
		err = r.checkConflictArbiters(target)
		if err != nil {
			return composedCreate{}, err
		}
	}
	stamps, err := r.createStamps(cfg.stamps, now)
	if err != nil {
		return composedCreate{}, err
	}
	inWrite := withWriteTime(ctx, now)
	columns, form := r.insertForm(stamps, cfg.conflict != nil)
	req := backend.InsertRequest{
		Resource:      r.Desc,
		Columns:       columns,
		Rows:          make([][]any, len(rows)),
		Bodies:        make([]*patch.ParsedPatch, len(rows)),
		RelationScope: scope.relations(),
		MaxParameters: limits.MaxParameters,
		Catalog:       r.provider.typing(),
		Constraints:   r.provider.constraints(r.Table),
	}
	written := make([]map[string]any, len(rows))
	generated := make([]bool, len(rows))
	relations := newCreateRelations(len(rows))
	for i, row := range rows {
		var values createRow
		values, err = r.createValues(inWrite, row, scope.tenant, stamps)
		if err != nil {
			err = fmt.Errorf("quarry: %s: create row %d: %w", r.Table, i, err)
			return composedCreate{}, err
		}
		written[i] = values.columns
		generated[i] = values.generatedKey
		relations.add(i, values)
		req.Bodies[i] = row.body
		req.Rows[i] = make([]any, len(columns))
		for j, column := range columns {
			req.Rows[i][j] = values.columns[column]
		}
	}
	for _, stamp := range stamps {
		if stamp.SQL != "" {
			req.Stamps = append(req.Stamps, stamp)
		}
	}
	err = relations.checkPairs(r.Table, limits.MaxPairs)
	if err != nil {
		return composedCreate{}, err
	}
	req.Relations = relations.list
	if !scope.policy.IsEmpty() {
		// A create reads its rows back under the floor and the policy an
		// update selects its targets by, with no target.
		req.Admit, err = r.updateFilter(nil, nil, scope)
		if err != nil {
			return composedCreate{}, err
		}
	}
	keys, ids, err := r.createKeys(written, generated)
	if err != nil {
		return composedCreate{}, err
	}
	err = r.checkBatchUniques(written)
	if err != nil {
		return composedCreate{}, err
	}
	composed := composedCreate{req: req, form: form, keys: keys, ids: ids}
	if cfg.conflict == nil {
		return composed, nil
	}
	composed.upsert, err = r.composeUpsert(target, rows, written, composed, generated, cfg)
	if err != nil {
		return composedCreate{}, err
	}
	composed.req.SkipConflicts = composed.upsert.target.columns
	return composed, nil
}

// newCreateConfig is opts applied in order.
func newCreateConfig(opts []CreateOption) createConfig {
	var cfg createConfig
	for _, opt := range opts {
		opt.applyCreate(&cfg)
	}
	return cfg
}

// ownsCreate refuses row i of a create unless the resource's own parsers
// made it: its body validated by the create schema, its server members by
// the server patch schema.
func (r *Core) ownsCreate(row *CreateRequest, i int) error {
	owned := row != nil && row.body.ParsedFor(r.createSchema)
	if owned && row.server != nil {
		owned = row.server.ParsedFor(r.ServerPatchSchema)
	}
	if owned {
		return nil
	}
	err := fmt.Errorf("quarry: %s: create row %d: %w", r.Table, i, ErrForeign)
	return err
}

// createStamps are the stamps of a create at now: the declared CreatedAt
// column at now, then the declared UpdatedAt column, at now unless the call
// stamps it, then the call's other stamps (stamps).
func (r *Core) createStamps(calls []callStamp, now time.Time) ([]backend.Stamp, error) {
	var created []backend.Stamp
	createdAt := r.writes.createdAt
	if createdAt != "" {
		created = append(created, backend.Stamp{Column: createdAt, At: now})
	}
	stamps, err := r.stamps(calls, now)
	if err != nil {
		return nil, err
	}
	created = append(created, stamps...)
	return created, nil
}

// insertColumns are the columns a create writes a value of for every row,
// in field order: every column of T but a computed one, one the database
// fills (DatabaseKeys' key columns but the tenant's, DatabaseDefault's),
// and one stamped by an expression the database evaluates (StampSQL).
func (r *Core) insertColumns(stamps []backend.Stamp) []string {
	databaseKeys := r.writes.keys.kind() == KeySourceDatabase
	var columns []string
	for _, column := range r.columnOrder {
		if r.computed(column) {
			continue
		}
		if databaseKeys && column != r.tenant && slices.Contains(r.PK, column) {
			continue
		}
		def, defaulted := r.writes.defaults[column]
		if defaulted && def.kind == defaultDatabase {
			continue
		}
		stamped := slices.ContainsFunc(stamps, func(s backend.Stamp) bool {
			bySQL := s.Column == column && s.SQL != ""
			return bySQL
		})
		if stamped {
			continue
		}
		columns = append(columns, column)
	}
	return columns
}

// createRow is what one row of a create writes: the stored value of each
// column it sets, a column it leaves out NULL, and the targets of each
// relation it names, by field.
type createRow struct {
	columns   map[string]any
	relations map[string]patch.RelationPatchOp
	// named are the relation fields in the order the row's requests name
	// them.
	named []string
	// generatedKey marks a key the KeyGenerator made, not the request.
	generatedKey bool
}

// nullRow is a row that holds NULL in every column, which a create's
// members are applied to.
func nullRow(string) (any, bool) { return nil, true }

// createValues composes row: its members (the body's, then the server's),
// each written whole into a row of NULLs, then the defaults of the columns
// they leave out, then the key, the tenant and the stamps at a time. A
// create writes each member as a replace writes it, so the values are
// stored as an update stores them (patch.ComposedPatch.Apply).
func (r *Core) createValues(ctx context.Context, row *CreateRequest, tenant any, stamps []backend.Stamp) (createRow, error) {
	values := createRow{columns: map[string]any{}, relations: map[string]patch.RelationPatchOp{}}
	for _, p := range []*patch.ParsedPatch{row.body, row.server} {
		if p == nil {
			continue
		}
		err := values.apply(p, r.catalogColumns())
		if err != nil {
			return createRow{}, err
		}
	}
	err := r.applyDefaults(ctx, &values)
	if err != nil {
		return createRow{}, err
	}
	err = r.applyGeneratedKey(ctx, &values)
	if err != nil {
		return createRow{}, err
	}
	if r.tenant != "" {
		var stored driver.Value
		stored, err = corevalue.StorageValue(r.columnTypeInfo(r.tenant), tenant)
		if err != nil {
			err = fmt.Errorf("tenant column %s: %w", r.tenant, err)
			return createRow{}, err
		}
		values.columns[r.tenant] = stored
	}
	for _, stamp := range stamps {
		if stamp.SQL == "" {
			values.columns[stamp.Column] = corevalue.FormatTimestamp(stamp.At)
		}
	}
	version := r.writes.version
	if version != "" {
		var first driver.Value
		first, err = corevalue.StorageValue(r.columnTypeInfo(version), int64(1))
		if err != nil {
			err = fmt.Errorf("version column %s: %w", version, err)
			return createRow{}, err
		}
		values.columns[version] = first
	}
	return values, nil
}

// apply writes p's columns into the row, as the catalog declares them, and
// keeps its relation members' targets.
func (c *createRow) apply(p *patch.ParsedPatch, catalog map[string]core.CatalogColumn) error {
	composed, err := patch.ComposePatch(p, patch.WithCatalogColumns(catalog))
	if err != nil {
		return err
	}
	write, err := composed.Apply(nullRow)
	if err != nil {
		return err
	}
	for i, column := range composed.Columns() {
		c.columns[column] = write.Values[i]
	}
	for _, op := range composed.RelationOps() {
		_, seen := c.relations[op.Field]
		if !seen {
			c.named = append(c.named, op.Field)
		}
		c.relations[op.Field] = op
	}
	return nil
}

// applyDefaults writes the default of each column the row leaves out that
// declares one on create (Default, or GeneratedDefault's DefaultFunc called
// with ctx; DefaultOn), written whole as a server's create member is, so a document is
// stored as its type writes it, as a replace that resets the column stores
// it. A DefaultFunc that fails, or returns a value its field does not take,
// is the server's error, never a request's.
func (r *Core) applyDefaults(ctx context.Context, row *createRow) error {
	members := map[string]any{}
	for _, column := range r.columnOrder {
		def, ok := r.writes.defaults[column]
		if !ok || !def.appliesOn(core.WriteCreate) {
			continue
		}
		_, set := row.columns[column]
		if set {
			continue
		}
		value := def.value
		if def.kind == defaultGenerated {
			var err error
			fn := r.bindings.defaultFuncs[column]
			value, err = fn(ctx)
			if err != nil {
				err = fmt.Errorf("DefaultFunc of column %s: %w", column, err)
				return err
			}
		}
		members[def.member] = value
	}
	if len(members) == 0 {
		return nil
	}
	parsed, err := patch.ParseCreateMembers(members, r.ServerPatchSchema, r.Cfg)
	if err != nil {
		err = fmt.Errorf("a default is not a value its field takes: %s", err.Error())
		return err
	}
	err = row.apply(parsed, r.catalogColumns())
	return err
}

// applyGeneratedKey writes the row's key the KeyGenerator makes, under
// GeneratedKeys, and under ClientOrGeneratedKeys for a row whose request
// names no key column: the generator's values for the key columns but the
// tenant's, in key order, each held to its column's type
// (corevalue.NormalizeKey).
func (r *Core) applyGeneratedKey(ctx context.Context, row *createRow) error {
	if !r.writes.keys.generates() {
		return nil
	}
	columns := scopedKeyColumns(r.PK, r.tenant)
	named := slices.ContainsFunc(columns, func(column string) bool {
		_, set := row.columns[column]
		return set
	})
	if named {
		return nil
	}
	key, err := r.bindings.keys.NewKey(ctx)
	if err != nil {
		err = fmt.Errorf("KeyGenerator: %w", err)
		return err
	}
	if len(key) != len(columns) {
		err = fmt.Errorf("KeyGenerator returned %d values for the key columns %v", len(key), columns)
		return err
	}
	for i, column := range columns {
		info := r.columnTypeInfo(column)
		var normalized Key
		normalized, err = corevalue.NormalizeKey([]core.TypeInfo{info}, Key{key[i]})
		if err != nil {
			err = fmt.Errorf("KeyGenerator: key column %s: %w", column, err)
			return err
		}
		var stored driver.Value
		stored, err = corevalue.StorageValue(info, normalized[0])
		if err != nil {
			err = fmt.Errorf("KeyGenerator: key column %s: %w", column, err)
			return err
		}
		row.columns[column] = stored
	}
	row.generatedKey = true
	return nil
}

// createRelations are the relations a create's rows name targets of, in
// the order the rows first name them, each with every row's targets.
type createRelations struct {
	rows  int
	list  []backend.InsertRelation
	index map[string]int
}

func newCreateRelations(rows int) *createRelations {
	relations := &createRelations{rows: rows, index: map[string]int{}}
	return relations
}

// checkPairs refuses rows whose relation members name more than max pairs,
// over every row and relation: backend.TooManyPairs, indexed at the row
// and naming the relation whose members pass max.
func (c *createRelations) checkPairs(table string, max int) error {
	pairs := 0
	past := -1
	relation := ""
	for i := range c.rows {
		for _, rel := range c.list {
			pairs += len(rel.Targets[i])
			if past < 0 && pairs > max {
				past, relation = i, rel.Field
			}
		}
	}
	if past < 0 {
		return nil
	}
	err := backend.TooManyPairs(table, relation, pairs, max, quarryerr.WithIndex(past))
	return err
}

// add keeps row i's targets of each relation row names.
func (c *createRelations) add(i int, row createRow) {
	for _, field := range row.named {
		op := row.relations[field]
		at, ok := c.index[field]
		if !ok {
			at = len(c.list)
			c.index[field] = at
			c.list = append(c.list, backend.InsertRelation{Field: field, Schema: op.Schema, Targets: make([][]any, c.rows)})
		}
		c.list[at].Targets[i] = op.Values
	}
}

// createKeys are the rows' keys as the database holds them
// (keyColumns.stored) and their identities, refusing two rows of one key: E2097
// for keys the requests name, the server's error when its KeyGenerator gave one
// of them (generated); nil when the database fills the keys.
func (r *Core) createKeys(rows []map[string]any, generated []bool) ([]Key, []string, error) {
	source := r.writes.keys.kind()
	if source == KeySourceDatabase {
		return nil, nil, nil
	}
	kc := r.keyColumns()
	keys := make([]Key, len(rows))
	ids := make([]string, len(rows))
	first := make(map[string]int, len(rows))
	for i, row := range rows {
		key := make(Key, len(r.PK))
		for j, column := range r.PK {
			key[j] = row[column]
		}
		normalized, err := kc.requested(key)
		if err == nil {
			normalized, err = kc.stored(r.dialect, normalized)
		}
		if err != nil {
			err = fmt.Errorf("quarry: %s: create row %d key: %w", r.Table, i, err)
			return nil, nil, err
		}
		id, err := kc.normalizedIdentity(normalized)
		if err != nil {
			err = fmt.Errorf("quarry: %s: create row %d key: %w", r.Table, i, err)
			return nil, nil, err
		}
		earlier, dup := first[id]
		if dup {
			err = r.duplicateKey(earlier, i, generated)
			return nil, nil, err
		}
		first[id] = i
		keys[i], ids[i] = normalized, id
	}
	return keys, ids, nil
}

// duplicateKey is the error of create rows earlier and later sharing a
// key: E2097 when both requests name it, the server's error when its
// KeyGenerator gave either key (generated).
func (r *Core) duplicateKey(earlier, later int, generated []bool) error {
	switch {
	case generated[earlier] && generated[later]:
		err := fmt.Errorf("quarry: %s: KeyGenerator gave create rows %d and %d one key", r.Table, earlier, later)
		return err
	case generated[earlier]:
		err := fmt.Errorf("quarry: %s: KeyGenerator gave create row %d the key create row %d names", r.Table, earlier, later)
		return err
	case generated[later]:
		err := fmt.Errorf("quarry: %s: KeyGenerator gave create row %d the key create row %d names", r.Table, later, earlier)
		return err
	}
	err := duplicateRows(earlier, later, "")
	return err
}

// checkBatchUniques refuses two rows holding the values of one declared
// unique constraint (Unique) with E2097, each value compared in its
// canonical stored form (corevalue.StoredScalarOf). A row holding NULL in one
// of its columns holds none, unless NULLs conflict on the constraint
// (uniques).
func (r *Core) checkBatchUniques(rows []map[string]any) error {
	for _, u := range r.uniques() {
		first := make(map[string]int, len(rows))
		for i, row := range rows {
			id, held, err := r.uniqueIdentity(u, columnValues(row, u.columns))
			if err != nil {
				err = fmt.Errorf("quarry: %s: create row %d: %w", r.Table, i, err)
				return err
			}
			if !held {
				continue
			}
			earlier, dup := first[id]
			if dup {
				err = duplicateRows(earlier, i, u.name)
				return err
			}
			first[id] = i
		}
	}
	return nil
}

// columnValues are row's values of columns, in their order.
func columnValues(row map[string]any, columns []string) []any {
	values := make([]any, len(columns))
	for i, column := range columns {
		values[i] = row[column]
	}
	return values
}

// uniqueTexts are the canonical texts of values, a row's of u's columns, in
// their order; false when one is NULL and NULLs do not conflict on u, so the row
// conflicts with none.
func (r *Core) uniqueTexts(u uniqueConstraint, values []any) ([]columnText, bool, error) {
	texts := make([]columnText, len(u.columns))
	for i, column := range u.columns {
		info := r.columnTypeInfo(column)
		scalar, present, err := corevalue.StoredScalarOf(info, values[i])
		if err != nil {
			err = fmt.Errorf("unique constraint %s: column %s: %w", u.name, column, err)
			return nil, false, err
		}
		if !present && !u.nullsConflict {
			return nil, false, nil
		}
		if !present {
			texts[i].null = true
			continue
		}
		texts[i].text, err = scalar.CanonicalText(info)
		if err != nil {
			err = fmt.Errorf("unique constraint %s: column %s: %w", u.name, column, err)
			return nil, false, err
		}
	}
	return texts, true, nil
}

// uniqueIdentity is the identity of values, a row's of u's columns: their
// texts (uniqueTexts), encoded as one JSON array, a NULL as null; false when
// the row conflicts with none.
func (r *Core) uniqueIdentity(u uniqueConstraint, values []any) (string, bool, error) {
	texts, held, err := r.uniqueTexts(u, values)
	if err != nil || !held {
		return "", false, err
	}
	elements := make([]any, len(texts))
	for i, held := range texts {
		if !held.null {
			elements[i] = held.text
		}
	}
	encoded, err := json.Marshal(elements)
	if err != nil {
		return "", false, err
	}
	identity := string(encoded)
	return identity, true, nil
}

// duplicateRows is E2097 for rows earlier and later of one batch sharing a
// key, or the values of the unique constraint named constraint: its index
// the later row, and its details both rows and the constraint.
func duplicateRows(earlier, later int, constraint string) error {
	shared := "a key"
	opts := []quarryerr.ErrorOption{quarryerr.WithIndex(later), quarryerr.WithDetail(quarryerr.DetailRows, []int{earlier, later})}
	if constraint != "" {
		shared = fmt.Sprintf("the values of unique constraint %s", constraint)
		opts = append(opts, quarryerr.WithDetail(quarryerr.DetailConstraint, constraint))
	}
	err := quarryerr.NewError(quarryerr.CodeDuplicateBatchRows, fmt.Sprintf("rows %d and %d of the batch share %s", earlier, later, shared), opts...)
	return err
}

// createSink keeps a create's rows (backend.InsertSink), each in the
// position of its request: by the order of the parts under DatabaseKeys,
// whose rows the executor hands in the request's order, and by the key
// identity composeCreate gave its request otherwise. An insert that skips
// conflicts (OnConflict) leaves rows out of its parts, so under
// DatabaseKeys its rows are told by their values of the conflict target
// (byTarget), or, for a row that conflicts with none (composedUpsert.identities)
// and is never skipped, as the next such row (unheld): a
// database that returns its rows in order returns these in it, and one
// that does not inserts each row by a statement of its own.
type createSink struct {
	r       *Core
	keys    []Key
	byID    map[string]int
	created RowSlice
	filled  []bool
	reread  []bool
	// strays are the rows returned under a text no request gives, which a
	// column stored in a form of its own, until Pair tells whose they are.
	strays []reflect.Value
	// skips marks an insert that skips conflicts: a row it did not return
	// is one it skipped, which owns no pairs (backend.InsertSink.Keys).
	skips     bool
	target    conflictTarget
	values    []Key
	byTarget  map[string]int
	unheld    []int
	relations int64
}

func newCreateSink(r *Core, c composedCreate) *createSink {
	n := len(c.req.Rows)
	s := &createSink{r: r, created: newRowSlice(r.rowsType, n, n), filled: make([]bool, n), reread: make([]bool, n), skips: c.upsert != nil}
	if c.ids != nil {
		s.keys = c.keys
		s.byID = make(map[string]int, len(c.ids))
		for i, id := range c.ids {
			s.byID[id] = i
		}
		return s
	}
	if c.upsert == nil {
		return s
	}
	s.target, s.values = c.upsert.target, c.upsert.values
	s.byTarget = make(map[string]int, n)
	for i, id := range c.upsert.identities {
		if id == "" {
			s.unheld = append(s.unheld, i)
			continue
		}
		s.byTarget[id] = i
	}
	return s
}

func (s *createSink) Inserted(first int, rows backend.Rows) error {
	items, err := s.r.scanRowsOver(rows, nil, s.created.Len()-first)
	if err != nil {
		return err
	}
	for j := range items.Len() {
		item := items.at(j)
		at, told := first+j, true
		switch {
		case s.byID != nil:
			at, told, err = s.position(item)
		case s.byTarget != nil:
			at, told, err = s.targetPosition(item)
		}
		if err != nil {
			return err
		}
		if !told {
			s.strays = append(s.strays, item)
			continue
		}
		err = s.keep(at, item)
		if err != nil {
			return err
		}
	}
	return nil
}

// keep keeps item, a returned row, as the row of request at.
func (s *createSink) keep(at int, item reflect.Value) error {
	requested := s.created.Len()
	if at >= requested || s.filled[at] {
		err := fmt.Errorf("quarry: %s: the insert returned row %d twice or past its %d rows", s.r.Table, at, requested)
		return err
	}
	s.created.at(at).Set(item)
	s.filled[at] = true
	return nil
}

// targetPosition is the request item's values of the conflict target
// name (byTarget), false when none gives their texts, or the next request
// that conflicts with none (unheld).
func (s *createSink) targetPosition(item reflect.Value) (int, bool, error) {
	id, err := s.r.targetIdentity(s.target, item)
	if err != nil {
		return 0, false, err
	}
	if id != "" {
		at, ok := s.byTarget[id]
		return at, ok, nil
	}
	if len(s.unheld) == 0 {
		err = fmt.Errorf("quarry: %s: the insert returned more rows holding NULL in conflict target %s than it was asked to write", s.r.Table, s.target.name)
		return 0, false, err
	}
	at := s.unheld[0]
	s.unheld = s.unheld[1:]
	return at, true, nil
}

// position is the request item's key names (byID), false when none gives its
// texts.
func (s *createSink) position(item reflect.Value) (int, bool, error) {
	id, err := s.r.rowKey(item)
	if err != nil {
		return 0, false, err
	}
	at, ok := s.byID[id]
	return at, ok, nil
}

// Pair gives each stray the request the database holds equal to it, among those
// no row was told to: by its key, or by its values of the conflict target
// where the database fills the keys. Two such requests of one key, one of which
// the insert skipped by a conflict on another constraint, leave no telling
// which was written: E2097.
func (s *createSink) Pair(compare backend.CompareTexts) error {
	if len(s.strays) == 0 {
		return nil
	}
	target, requests := s.target, s.values
	if s.byID != nil {
		target, requests = conflictTarget{columns: s.r.PK}, s.keys
	}
	var open []int
	for at, values := range requests {
		if !s.filled[at] && values != nil {
			open = append(open, at)
		}
	}
	told, err := s.r.tellRows(target, requests, open, s.strays, compare)
	if err != nil {
		return err
	}
	for i, item := range s.strays {
		err = s.keep(told[i], item)
		if err != nil {
			return err
		}
	}
	s.strays = nil
	return nil
}

// Keys are the inserted rows' owner keys in the request's order, nil for
// a row an insert that skips conflicts skipped.
func (s *createSink) Keys() ([]core.Key, error) {
	if !s.skips {
		err := s.complete()
		if err != nil {
			return nil, err
		}
	}
	positions := make([]int, 0, s.created.Len())
	keys := make([]Key, 0, s.created.Len())
	for i, filled := range s.filled {
		if !filled {
			continue
		}
		k, err := s.r.KeyOf(s.created.at(i))
		if err != nil {
			return nil, err
		}
		positions = append(positions, i)
		keys = append(keys, k)
	}
	owners, err := s.r.ownerKeys(keys)
	if err != nil {
		return nil, err
	}
	aligned := make([]core.Key, s.created.Len())
	for j, at := range positions {
		aligned[at] = owners[j]
	}
	return aligned, nil
}

func (s *createSink) RelationRows(n int64) { s.relations += n }

// Reread replaces each inserted row by its key with the row read again.
func (s *createSink) Reread(rows backend.Rows) error {
	items, err := s.r.scanRowsOver(rows, nil, s.created.Len())
	if err != nil {
		return err
	}
	byID := make(map[string]int, s.created.Len())
	for i := range s.created.Len() {
		if !s.filled[i] {
			continue
		}
		var id string
		id, err = s.r.rowKey(s.created.at(i))
		if err != nil {
			return err
		}
		byID[id] = i
	}
	for j := range items.Len() {
		item := items.at(j)
		var id string
		id, err = s.r.rowKey(item)
		if err != nil {
			return err
		}
		at, ok := byID[id]
		if !ok {
			err = fmt.Errorf("quarry: %s: the reread returned a row the insert did not", s.r.Table)
			return err
		}
		s.created.at(at).Set(item)
		s.reread[at] = true
	}
	return nil
}

// Admitted refuses a create under a policy unless Reread returned every
// row it inserted: the first it did not is E2085.
func (s *createSink) Admitted() error {
	for i, filled := range s.filled {
		if !filled || s.reread[i] {
			continue
		}
		err := quarryerr.NewError(quarryerr.CodePatchPolicyValue, "the scope's policy does not admit the created row", quarryerr.WithIndex(i))
		return err
	}
	return nil
}

func (s *createSink) Reset() {
	s.created.V.Clear()
	clear(s.filled)
	clear(s.reread)
	s.strays = nil
	s.relations = 0
}

// complete refuses an insert that returned fewer rows than it was asked
// to write.
func (s *createSink) complete() error {
	missing := slices.Index(s.filled, false)
	if missing < 0 {
		return nil
	}
	err := fmt.Errorf("quarry: %s: the insert returned no row for create row %d", s.r.Table, missing)
	return err
}

func (s *createSink) result() (RowsCreate, error) {
	err := s.complete()
	if err != nil {
		return RowsCreate{}, err
	}
	created := RowsCreate{Created: s.created, RelationRows: s.relations}
	return created, nil
}
