package engine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/quarryerr"
)

// A resource's check judges what it declares against a read of the
// catalog in pure functions of the two: checkSubjectOf describes what the
// check reads, and checkSubject.judge is the verdict a read gives it. The
// catalog's flights and claims (check.go) decide when to read and whom an
// answer reaches.

// checkSubject is what a resource's check reads and judges: the tables its
// statements name, the columns of them they name, the columns of its own
// table a create leaves to the database, the key and the unique
// constraints it declares of its own table, what deleting its rows does to
// its has-many relations' rows, and the rows its rows name.
type checkSubject struct {
	table string
	// key are the key columns the table must hold unique, declared by
	// keyOption; nil for a resource declared UnverifiedKey.
	key       []string
	keyOption string
	// tenant is the table's tenant column, "" for none.
	tenant  string
	tables  []checkedTable
	columns []checkedColumn
	filled  []backend.FilledColumn
	unique  []backend.Unique
	// children are the resource's has-many relations, by field, whose
	// OnDelete the foreign keys of their tables hold.
	children map[string]*core.RelationSchema
	// parents are its belongs-to relations, whose foreign keys its table
	// holds, or holds none of when Unenforced.
	parents []backend.Reference
}

// checkedTable is a table a resource's statements name: its own, or a
// relation's (relation names the field).
type checkedTable struct {
	name     string
	relation string
}

// checkedColumn is a column a resource's statements name, which its check
// finds and judges: one of its table's, or of the table of the relation
// field relation, and the enum the resource declares of it, nil for none.
// maxLen is the most characters field, the Go field of one of its table's,
// declares, nil for none.
type checkedColumn struct {
	relation string
	table    string
	column   string
	enum     *core.Enum
	field    string
	maxLen   *int
}

// checkSubjectOf is what the resource desc describes checks: its table's
// columns but for the ones it computes (ReadExpr), which it reads through
// an expression, and the key columns of each relation's pair or target
// table, which its statements compare and order by.
func checkSubjectOf(desc *backend.Resource) checkSubject {
	s := checkSubject{table: desc.Table, keyOption: desc.KeyOption, tenant: desc.Tenant, filled: desc.Filled, unique: desc.Unique, parents: desc.References}
	if !desc.KeyUnverified {
		s.key = desc.Key
	}
	computed := map[string]bool{}
	if desc.Schema != nil {
		for _, c := range desc.Schema.Computed {
			computed[c.Column] = true
		}
	}
	s.addTable(desc.Table, "")
	for _, c := range desc.TableColumns {
		if !computed[c.Name] {
			s.columns = append(s.columns, checkedColumn{table: desc.Table, column: c.Name, enum: c.Type.Enum, field: c.Field, maxLen: c.MaxLen})
		}
	}
	relations := maps.Collect(desc.Relations())
	for _, name := range corebase.SortedKeys(relations) {
		rel := relations[name]
		s.addRelation(name, rel)
		if rel.Kind == core.HasMany {
			if s.children == nil {
				s.children = map[string]*core.RelationSchema{}
			}
			s.children[name] = rel
		}
	}
	return s
}

// addRelation adds the tables rel's statements name, and their key
// columns, to s.
func (s *checkSubject) addRelation(name string, rel *core.RelationSchema) {
	s.addTable(rel.JoinTable, name)
	for i, c := range rel.SourceColumns {
		s.columns = append(s.columns, checkedColumn{relation: name, table: rel.JoinTable, column: c, enum: rel.SourceTypes[i].Enum})
	}
	for i, c := range rel.TargetColumns {
		s.columns = append(s.columns, checkedColumn{relation: name, table: rel.JoinTable, column: c, enum: rel.TargetTypes[i].Enum})
	}
	if rel.TargetTable == "" {
		return
	}
	s.addTable(rel.TargetTable, name)
	for i, c := range rel.TargetKeys {
		s.columns = append(s.columns, checkedColumn{relation: name, table: rel.TargetTable, column: c, enum: rel.TargetTypes[i].Enum})
	}
}

// addTable adds table, named by relation's statements ("" for the
// resource's own), to s once.
func (s *checkSubject) addTable(table, relation string) {
	named := slices.ContainsFunc(s.tables, func(t checkedTable) bool {
		same := t.name == table
		return same
	})
	if !named {
		s.tables = append(s.tables, checkedTable{name: table, relation: relation})
	}
}

// judge is the verdict read, the catalog, gives the check of resource's
// subject s; or, when the catalog lacks a table or a column s names, why
// it gives none: a migration may yet create it.
func (s checkSubject) judge(resource string, read backend.CatalogRead) (*checkVerdict, error) {
	var missing []error
	for _, t := range s.tables {
		_, ok := read.Columns[t.name]
		if ok {
			continue
		}
		missing = append(missing, tableNotFound(resource, t))
	}
	if len(missing) > 0 {
		notFound := errors.Join(missing...)
		return nil, notFound
	}
	var refusals []error
	for _, c := range s.columns {
		declared, ok := read.Column(c.table, c.column)
		if !ok {
			missing = append(missing, c.notFound(resource))
			continue
		}
		mismatch := c.mismatch(resource, declared)
		if mismatch != nil {
			refusals = append(refusals, mismatch)
		}
		tooLong := c.lengthRefusal(resource, declared)
		if tooLong != nil {
			refusals = append(refusals, tooLong)
		}
	}
	if len(missing) > 0 {
		notFound := errors.Join(missing...)
		return nil, notFound
	}
	for _, f := range s.filled {
		refusal := s.unfilledRefusal(resource, f, read)
		if refusal != nil {
			refusals = append(refusals, refusal)
		}
	}
	constraints, judged := read.Constraints[s.table]
	if judged {
		unproven := s.keyRefusal(resource, constraints.Unique, read.FoldName)
		if unproven != nil {
			refusals = append(refusals, unproven)
		}
		for _, u := range s.unique {
			refusal := uniqueRefusal(resource, s.table, u, constraints.Unique, read.FoldName)
			if refusal != nil {
				refusals = append(refusals, refusal)
			}
		}
	}
	for _, field := range corebase.SortedKeys(s.children) {
		refusal := onDeleteRefusal(resource, s.table, s.tenant, field, s.children[field], read)
		if refusal != nil {
			refusals = append(refusals, refusal)
		}
	}
	for _, ref := range s.parents {
		refusal := referenceRefusal(resource, s.table, s.tenant, ref, read)
		if refusal != nil {
			refusals = append(refusals, refusal)
		}
	}
	verdict := &checkVerdict{refusal: errors.Join(refusals...)}
	return verdict, nil
}

// unfilledRefusal is the *quarryerr.DeclarationError of f, a column of s's table
// a create leaves to the database, that read found no default, identity or
// generation expression of: an insert would store NULL in it, or fail on a
// NOT NULL. nil when the database fills it.
func (s checkSubject) unfilledRefusal(resource string, f backend.FilledColumn, read backend.CatalogRead) error {
	declared, _ := read.Column(s.table, f.Column)
	if declared.HasDefault {
		return nil
	}
	database := "column " + f.Column + " has no default, identity or generation expression"
	err := &quarryerr.DeclarationError{Resource: resource, Table: s.table, Declared: f.Option, Database: database}
	return err
}

// onDeleteRefusal is the *quarryerr.DeclarationError of rel's OnDelete, the rule
// of resource's has-many field on table owner, declared or the default,
// that the foreign keys read found of rel's JoinTable do not carry out; nil
// when they do, or when read judged no constraint of the table. A key the
// database does not enforce (backend.ForeignKey.Unenforced) carries out none.
// A foreign key references the owner when it references owner's
// rel.OwnerColumns from rel.SourceColumns, paired in any order, and, when both
// tables are tenant-scoped, may pair the related table's tenant column with
// the owner's (ownerTenant) beside them. Restrict, Cascade and SetNull need
// one, on a connection that enforces it, whose ON DELETE is the rule's: NO
// ACTION or RESTRICT, CASCADE, SET NULL of no other columns than the rule
// may clear (core.RelationSchema.SetNull). Orphan needs none the connection
// enforces from the relation's columns, whatever else it pairs, since any
// would act on the rows.
func onDeleteRefusal(resource, owner, ownerTenant, field string, rel *core.RelationSchema, read backend.CatalogRead) error {
	constraints, judged := read.Constraints[rel.JoinTable]
	if !judged {
		return nil
	}
	fold := foldingOf(read)
	ownerColumns := rel.OwnerColumns()
	tenantColumns, tenantReferenced := fold.withTenantPair(rel.SourceColumns, ownerColumns, rel.TenantColumn, ownerTenant)
	var references, covering, idle []backend.ForeignKey
	for _, fk := range constraints.Foreign {
		if fk.Referenced != owner || !fold.coversPairs(fk.Columns, fk.ReferencedColumns, rel.SourceColumns, ownerColumns) {
			continue
		}
		declared := fold.samePairs(fk.Columns, fk.ReferencedColumns, rel.SourceColumns, ownerColumns)
		tenanted := fold.samePairs(fk.Columns, fk.ReferencedColumns, tenantColumns, tenantReferenced)
		if fk.Unenforced {
			if declared || tenanted {
				idle = append(idle, fk)
			}
			continue
		}
		covering = append(covering, fk)
		if declared || tenanted {
			references = append(references, fk)
		}
	}
	declared := fmt.Sprintf("OnDelete(%s) of relation %q", deleteRuleName(rel.OnDelete), field)
	if !rel.OnDeleteDeclared {
		declared += " (the default)"
	}
	refusal := &quarryerr.DeclarationError{Resource: resource, Table: rel.JoinTable, Declared: declared}
	orphans := rel.OnDelete == core.DeleteOrphan
	switch {
	case orphans && (len(covering) == 0 || read.ForeignKeysUnenforced):
		return nil
	case orphans:
		refusal.Database = "its foreign key " + describeForeignKeys(covering)
		return refusal
	case len(references) == 0 && len(idle) > 0:
		refusal.Database = describeIdleKeys(idle)
		return refusal
	case len(references) == 0:
		refusal.Database = fmt.Sprintf("no foreign key of its references %s (%s) from (%s); OnDelete(Orphan) declares a relation the schema enforces none of",
			owner, strings.Join(ownerColumns, ", "), strings.Join(rel.SourceColumns, ", "))
		return refusal
	case read.ForeignKeysUnenforced:
		refusal.Database = "the connection enforces no foreign key (PRAGMA foreign_keys is off)"
		return refusal
	}
	for _, fk := range references {
		kept := fold.keptColumns(rel, fk)
		if carriesOut(rel.OnDelete, fk.OnDelete) && len(kept) == 0 {
			return nil
		}
	}
	refusal.Database = "its foreign key " + describeForeignKeys(references)
	for _, fk := range references {
		kept := fold.keptColumns(rel, fk)
		if len(kept) > 0 {
			refusal.Database += fmt.Sprintf("; SetNull clears (%s) alone, and the key clears (%s) too", strings.Join(rel.SetNull, ", "), strings.Join(kept, ", "))
			break
		}
	}
	return refusal
}

// referenceRefusal is the *quarryerr.DeclarationError of ref, a belongs-to of
// resource's table owner, whose tenant column is ownerTenant, that the
// foreign keys read found of owner do not hold; nil when they do, or when
// read judged no constraint of the table. An enforced reference needs a
// foreign key the connection enforces that references ref.Table's
// Referenced columns from its Columns, paired in any order, and pairs the
// tenant columns too when the reference holds the tenant (ref.Tenant),
// so the schema refuses a row naming another tenant's; without the
// inverse has-many, whose OnDelete judges its ON DELETE, it must restrict
// a delete. An Unenforced reference needs none the connection enforces
// from its columns, whatever else it pairs, since any would refuse a
// write.
func referenceRefusal(resource, owner, ownerTenant string, ref backend.Reference, read backend.CatalogRead) error {
	constraints, judged := read.Constraints[owner]
	if !judged {
		return nil
	}
	fold := foldingOf(read)
	columns, referenced := fold.withTenantPair(ref.Columns, ref.Referenced, ownerTenant, ref.Tenant)
	var references, covering, toTable, idle []backend.ForeignKey
	for _, fk := range constraints.Foreign {
		if fk.Referenced != ref.Table {
			continue
		}
		toTable = append(toTable, fk)
		if !fold.coversPairs(fk.Columns, fk.ReferencedColumns, ref.Columns, ref.Referenced) {
			continue
		}
		same := fold.samePairs(fk.Columns, fk.ReferencedColumns, columns, referenced)
		if fk.Unenforced {
			if same {
				idle = append(idle, fk)
			}
			continue
		}
		covering = append(covering, fk)
		if same {
			references = append(references, fk)
		}
	}
	declared := fmt.Sprintf("BelongsTo(%s, %s) of relation %q", ref.Table, quotedList(ref.Columns), ref.Relation)
	if !ref.Enforced {
		declared = fmt.Sprintf("BelongsTo(%s, %s, Unenforced()) of relation %q", ref.Table, quotedList(ref.Columns), ref.Relation)
	}
	refusal := &quarryerr.DeclarationError{Resource: resource, Table: owner, Declared: declared}
	switch {
	case !ref.Enforced && (len(covering) == 0 || read.ForeignKeysUnenforced):
		return nil
	case !ref.Enforced:
		refusal.Database = "its foreign key " + describeForeignKeys(covering) + "; Unenforced declares a relation the schema enforces no foreign key of"
		return refusal
	case len(references) == 0 && len(idle) > 0:
		refusal.Database = describeIdleKeys(idle)
		return refusal
	case len(references) == 0:
		refusal.Database = fmt.Sprintf("no foreign key of it references %s (%s) from (%s)", ref.Table, strings.Join(referenced, ", "), strings.Join(columns, ", "))
		if len(toTable) > 0 {
			refusal.Database += "; its foreign key " + describeForeignKeys(toTable)
		}
		return refusal
	case read.ForeignKeysUnenforced:
		refusal.Database = "the connection enforces no foreign key (PRAGMA foreign_keys is off)"
		return refusal
	case ref.Inverse:
		return nil
	}
	for _, fk := range references {
		if carriesOut(core.DeleteRestrict, fk.OnDelete) {
			return nil
		}
	}
	refusal.Database = "its foreign key " + describeForeignKeys(references) + "; a delete of a row it names is restricted unless a has-many over its columns declares the OnDelete the key carries out"
	return refusal
}

// folding is how a database compares the names of a foreign key's columns
// (backend.CatalogRead.FoldName): two it folds to one text are one column.
type folding func(string) string

// asWritten is the folding under which two names are one column only where
// they are written alike: two declarations', and those of a database that
// folds none.
func asWritten(name string) string { return name }

// foldingOf is the folding of the database read is of.
func foldingOf(read backend.CatalogRead) folding {
	if read.FoldName == nil {
		return asWritten
	}
	return read.FoldName
}

// same reports whether a and b name one column.
func (f folding) same(a, b string) bool {
	same := f(a) == f(b)
	return same
}

// pairs are columns paired with referenced, each name folded.
func (f folding) pairs(columns, referenced []string) map[[2]string]bool {
	pairs := make(map[[2]string]bool, len(columns))
	for i, c := range columns {
		pair := [2]string{f(c), f(referenced[i])}
		pairs[pair] = true
	}
	return pairs
}

// withTenantPair is columns paired with referenced, and tenant with
// referencedTenant when both are set and not paired already: a foreign
// key that holds a reference within one tenant.
func (f folding) withTenantPair(columns, referenced []string, tenant, referencedTenant string) ([]string, []string) {
	if tenant == "" || referencedTenant == "" {
		return columns, referenced
	}
	for i, c := range columns {
		if f.same(c, tenant) && f.same(referenced[i], referencedTenant) {
			return columns, referenced
		}
	}
	withColumns := append(slices.Clone(columns), tenant)
	withReferenced := append(slices.Clone(referenced), referencedTenant)
	return withColumns, withReferenced
}

// coversPairs reports whether columns paired with referenced, a foreign
// key's, hold every pair of from and to, in any order, and perhaps others.
func (f folding) coversPairs(columns, referenced, from, to []string) bool {
	if len(columns) != len(referenced) {
		return false
	}
	pairs := f.pairs(columns, referenced)
	for pair := range f.pairs(from, to) {
		if !pairs[pair] {
			return false
		}
	}
	return true
}

// describeForeignKeys are fks as a quarryerr.DeclarationError names them,
// joined.
func describeForeignKeys(fks []backend.ForeignKey) string {
	described := make([]string, len(fks))
	for i, fk := range fks {
		described[i] = describeForeignKey(fk)
	}
	joined := strings.Join(described, ", its foreign key ")
	return joined
}

// describeIdleKeys are fks, the foreign keys of a relation the database does
// not enforce (backend.ForeignKey.Unenforced), as a refusal names them.
func describeIdleKeys(fks []backend.ForeignKey) string {
	described := "its foreign key " + describeForeignKeys(fks) + "; the database acts on no foreign key that is NOT ENFORCED"
	return described
}

// keptColumns are the columns fk sets to NULL on a delete that rel's SetNull
// rule keeps: the rows' tenant column, or one that holds no NULL. Nil for a
// foreign key or a rule of another kind.
func (f folding) keptColumns(rel *core.RelationSchema, fk backend.ForeignKey) []string {
	if rel.OnDelete != core.DeleteSetNull || fk.OnDelete != "SET NULL" {
		return nil
	}
	cleared := fk.SetColumns
	if len(cleared) == 0 {
		cleared = fk.Columns
	}
	var kept []string
	for _, c := range cleared {
		clears := slices.ContainsFunc(rel.SetNull, func(column string) bool {
			same := f.same(column, c)
			return same
		})
		if !clears {
			kept = append(kept, c)
		}
	}
	return kept
}

// deleteRuleName is rule as OnDelete's argument is written.
func deleteRuleName(rule core.DeleteRule) string {
	switch rule {
	case core.DeleteRestrict:
		return "Restrict"
	case core.DeleteCascade:
		return "Cascade"
	case core.DeleteSetNull:
		return "SetNull"
	case core.DeleteOrphan:
		return "Orphan"
	}
	name := rule.String()
	return name
}

// carriesOut reports whether a foreign key ON DELETE action, its SQL
// words, does what rule declares. No action leaves the rows as Orphan
// does.
func carriesOut(rule core.DeleteRule, action string) bool {
	switch rule {
	case core.DeleteRestrict:
		restricts := action == "NO ACTION" || action == "RESTRICT"
		return restricts
	case core.DeleteCascade:
		cascades := action == "CASCADE"
		return cascades
	case core.DeleteSetNull:
		setsNull := action == "SET NULL"
		return setsNull
	}
	return false
}

// samePairs reports whether columns paired with referenced, a foreign
// key's, are the pairs of from and to, in any order.
func (f folding) samePairs(columns, referenced, from, to []string) bool {
	if len(columns) != len(from) || len(referenced) != len(to) || len(columns) != len(referenced) {
		return false
	}
	pairs := f.pairs(columns, referenced)
	for pair := range f.pairs(from, to) {
		if !pairs[pair] {
			return false
		}
	}
	same := len(pairs) == len(from)
	return same
}

// describeForeignKey is a foreign key as a quarryerr.DeclarationError names it:
// its name, when it has one, its columns, what it references, its ON DELETE
// action, with the columns the action names, and that it is not enforced.
func describeForeignKey(fk backend.ForeignKey) string {
	described := "(" + strings.Join(fk.Columns, ", ") + ") REFERENCES " + fk.Referenced + " (" + strings.Join(fk.ReferencedColumns, ", ") + ") ON DELETE " + fk.OnDelete
	if len(fk.SetColumns) > 0 {
		described += " (" + strings.Join(fk.SetColumns, ", ") + ")"
	}
	if fk.Unenforced {
		described += " NOT ENFORCED"
	}
	if fk.Name != "" {
		described = fk.Name + " " + described
	}
	return described
}

// keyRefusal is the *quarryerr.DeclarationError of the key resource declares of
// its table when no index of indexes, the table's unique indexes, proves it
// unique (backend.UniqueIndex.ProvesKey), or each that does compares a column
// as quarry pairs no key with its row in (backend.UniqueIndex.Unpaired); nil
// when one does neither, or when the resource declares UnverifiedKey.
func (s checkSubject) keyRefusal(resource string, indexes []backend.UniqueIndex, fold func(string) string) error {
	if len(s.key) == 0 {
		return nil
	}
	var unpaired []string
	for _, index := range indexes {
		if !index.ProvesKey(s.key, fold) {
			continue
		}
		if len(index.Unpaired) == 0 {
			return nil
		}
		unpaired = index.Unpaired
	}
	if len(unpaired) > 0 {
		database := "its key column is declared " + strings.Join(unpaired, ", ") + ", under which quarry does not pair a key with its row: declare the column BINARY (the default) or NOCASE"
		err := &quarryerr.DeclarationError{Resource: resource, Table: s.table, Declared: s.keyOption, Database: database}
		return err
	}
	database := "no primary key or unique constraint of its holds (" + strings.Join(s.key, ", ") + ") unique"
	held := make([]string, len(indexes))
	for i, index := range indexes {
		held[i] = describeKeyProof(index)
	}
	if len(held) > 0 {
		database += "; it holds " + strings.Join(held, ", ")
	}
	database += "; declare a key it holds unique, or UnverifiedKey for a resource that only reads"
	err := &quarryerr.DeclarationError{Resource: resource, Table: s.table, Declared: s.keyOption, Database: database}
	return err
}

// describeKeyProof is a unique index as describeIndex names it, with why it
// proves no key at all, where it proves none.
func describeKeyProof(index backend.UniqueIndex) string {
	described := describeIndex(index)
	if len(index.Nullable) > 0 && !index.Primary {
		described += " (" + strings.Join(index.Nullable, ", ") + " may be NULL)"
	}
	if len(index.Finer) > 0 {
		described += " (which compares " + strings.Join(index.Finer, ", ") + " by a collation of its own, and may hold two rows the column holds equal)"
	}
	if index.Invalid {
		described += " (not a valid index)"
	}
	return described
}

// uniqueRefusal is the *quarryerr.DeclarationError of u, a unique constraint
// resource declares of table, when no index of indexes, table's unique
// indexes, holds it: one over its columns, in any order, named as it is or
// unnamed (UniqueIndex.Name), over every row for a constraint over every
// row, and partial on its deleted column being NULL for one among the live
// rows (Unique.LiveOn), each column's name folded by fold, where the
// database folds names (backend.CatalogRead.FoldName); nil when one does.
func uniqueRefusal(resource, table string, u backend.Unique, indexes []backend.UniqueIndex, fold func(string) string) error {
	if fold == nil {
		fold = func(name string) string { return name }
	}
	sameColumns := func(index backend.UniqueIndex) bool {
		same := backend.SameColumns(foldNames(index.Columns, fold), foldNames(u.Columns, fold))
		return same
	}
	sameRows := func(index backend.UniqueIndex) bool {
		same := fold(index.LiveOn) == fold(u.LiveOn)
		return same
	}
	for _, index := range indexes {
		named := index.Name == "" || index.Name == u.Name
		if named && sameColumns(index) && sameRows(index) {
			return nil
		}
	}
	option := "Unique"
	if u.LiveOn != "" {
		option = "LiveUnique"
	}
	declared := fmt.Sprintf("%s(%q, %s)", option, u.Name, quotedList(u.Columns))
	held := make([]string, len(indexes))
	var database string
	for i, index := range indexes {
		held[i] = describeIndex(index)
		over := index.Name == u.Name || index.Name == "" && sameColumns(index)
		if index.Name != "" && index.Name == u.Name && !sameColumns(index) {
			database = "its unique index " + u.Name + " is over (" + strings.Join(index.Columns, ", ") + ")"
			continue
		}
		if !over || database != "" {
			continue
		}
		switch {
		case u.LiveOn == "" && index.LiveOn != "":
			database = "its unique index " + held[i] + " holds among the rows " + index.LiveOn + " is NULL in alone: declare it with LiveUnique"
		case u.LiveOn != "" && index.LiveOn == "":
			database = "its unique index " + held[i] + " holds over every row: a constraint among the live rows alone is a unique index partial on " + u.LiveOn + " IS NULL"
		case u.LiveOn != "":
			database = "its unique index " + held[i] + " is partial on another column than the deleted column " + u.LiveOn
		}
	}
	if database == "" && len(held) == 0 {
		database = "it holds no unique index"
	}
	if database == "" {
		database = "no unique index of its holds it; it holds " + strings.Join(held, ", ")
	}
	err := &quarryerr.DeclarationError{Resource: resource, Table: table, Declared: declared, Database: database}
	return err
}

// foldNames are names, each folded by fold.
func foldNames(names []string, fold func(string) string) []string {
	folded := make([]string, len(names))
	for i, name := range names {
		folded[i] = fold(name)
	}
	return folded
}

// describeIndex is a unique index as a quarryerr.DeclarationError names it: its
// name, when it has one, and its columns, the key's marked.
func describeIndex(index backend.UniqueIndex) string {
	columns := "(" + strings.Join(index.Columns, ", ") + ")"
	described := columns
	if index.Name != "" {
		described = index.Name + " " + columns
	}
	if index.Primary {
		described += ", the key"
	}
	if index.LiveOn != "" {
		described += " where " + index.LiveOn + " IS NULL"
	}
	return described
}

// quotedList is names as Go writes them in a call's arguments.
func quotedList(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = strconv.Quote(name)
	}
	joined := strings.Join(quoted, ", ")
	return joined
}

// tableNotFound is ErrTableNotFound for t, a table resource's statements
// name.
func tableNotFound(resource string, t checkedTable) error {
	if t.relation == "" {
		err := fmt.Errorf("quarry: %s: table %s: %w", resource, t.name, ErrTableNotFound)
		return err
	}
	err := fmt.Errorf("quarry: %s: relation %s: table %s: %w", resource, t.relation, t.name, ErrTableNotFound)
	return err
}

// notFound is ErrColumnNotFound for c, a column resource's statements
// name.
func (c checkedColumn) notFound(resource string) error {
	if c.relation == "" {
		err := fmt.Errorf("quarry: %s: table %s: column %s: %w", resource, c.table, c.column, ErrColumnNotFound)
		return err
	}
	err := fmt.Errorf("quarry: %s: relation %s: table %s: column %s: %w", resource, c.relation, c.table, c.column, ErrColumnNotFound)
	return err
}

// mismatch is the *quarryerr.EnumMismatchError of c, a column of resource's,
// when what the resource declares of it disagrees with declared, the
// catalog's type of it; nil when they agree, or when the catalog declares
// no type a resource could contradict (SQLite's).
func (c checkedColumn) mismatch(resource string, declared core.CatalogColumn) error {
	if declared.Type == "" {
		return nil
	}
	if c.enum == nil && !declared.Enum {
		return nil
	}
	agreed := c.enum != nil && declared.Enum && slices.Equal(c.enum.Labels(), declared.Labels)
	if agreed {
		return nil
	}
	mismatch := &quarryerr.EnumMismatchError{
		Resource: resource, Relation: c.relation, Table: c.table, Column: c.column,
		Type: declared.Base, Enum: declared.Enum, Labels: declared.Labels,
	}
	if c.enum != nil {
		mismatch.Declared = c.enum.Labels()
	}
	return mismatch
}

// lengthRefusal is the *quarryerr.DeclarationError of c, a column of
// resource's whose field declares more characters than declared, the
// catalog's type of it, holds: a value the field's bound passes would fail at
// the database. nil when the column holds as many, or declares no length, and
// for a field that declares no bound, whose values the database judges.
func (c checkedColumn) lengthRefusal(resource string, declared core.CatalogColumn) error {
	if c.maxLen == nil || declared.Length == 0 || *c.maxLen <= declared.Length {
		return nil
	}
	err := &quarryerr.DeclarationError{
		Resource: resource, Table: c.table,
		Declared: fmt.Sprintf("maxlen %d on field %s", *c.maxLen, c.field),
		Database: fmt.Sprintf("column %s is %s of length %d", c.column, declared.Base, declared.Length),
	}
	return err
}
