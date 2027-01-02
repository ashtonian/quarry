package violation

import (
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/coretext"
	"github.com/ashtonian/quarry/patch"
)

// Written is what a statement of a write sent, by which a violation it
// raises is told (Error).
type Written struct {
	// Constraints are what the catalog declares of the tables the statement
	// wrote (backend.UpdateRequest.Constraints).
	Constraints backend.Constraints
	// Index is the row of the write's batch the statement wrote, -1 for one
	// that wrote several, or for a write of no batch.
	Index int
	// Nullable are the members a body of the write may leave without a value,
	// by column (backend.WriteMembers); nil for a statement no body gives values to.
	Nullable map[string]string
	// Rows are the rows the statement wrote.
	Rows []Row
}

// Row is a row a statement of a write wrote, or tried to.
type Row struct {
	Table string
	// Index is the row's position in the write's batch, -1 for a write of no
	// batch.
	Index  int
	Values []Value
}

// Value is what a statement gave one column of a row.
type Value struct {
	Column string
	// Declared is what the catalog declares of Column, zero where it says
	// nothing.
	Declared core.CatalogColumn
	// Stored is the value in its storage form (corevalue.StorageValue), nil
	// for NULL.
	Stored any
	// Member is the JSON name of the member the write's body gave the value
	// by; empty for a value the server filled.
	Member string
	// Part marks a value written into the document the column holds: a
	// member's, or a merge's object.
	Part bool
	// Evaluated marks a value Stored does not hold, such as a counter's, which
	// the database computes.
	Evaluated bool
}

// Members are the members that gave the values the statement wrote into
// columns of table, in their order: of the first row whose body gave one,
// where the rows differ. A column the server filled names none.
func (w Written) Members(table string, columns []string) []string {
	var members []string
	for _, column := range columns {
		for _, row := range w.Rows {
			if row.Table != table {
				continue
			}
			member := row.member(column)
			if member != "" {
				members = appendNew(members, member)
				break
			}
		}
	}
	return members
}

// member is the member that gave the row's value of column, "" for none.
func (r Row) member(column string) string {
	for _, value := range r.Values {
		if value.Column == column && value.Member != "" {
			return value.Member
		}
	}
	return ""
}

// OfInsert is what r's statement of count rows from first sent. A
// value is the body's where the row's body names its member
// (backend.InsertRequest.Bodies), and the server's otherwise: a default, a generated
// key, the tenant or a stamp.
func OfInsert(r backend.InsertRequest, first, count int) Written {
	w := Written{Constraints: r.Constraints, Index: -1, Nullable: r.Resource.Members.Create}
	if count == 1 {
		w.Index = first
	}
	columns := r.Catalog[r.Resource.Table]
	for i := first; i < first+count; i++ {
		given := map[string]string{}
		if i < len(r.Bodies) {
			given = membersGiven(r.Resource.Members.Create, r.Bodies[i])
		}
		row := Row{Table: r.Resource.Table, Index: i}
		for j, column := range r.Columns {
			row.Values = append(row.Values, Value{Column: column, Declared: columns[column], Stored: r.Rows[i][j], Member: given[column]})
		}
		for _, stamp := range r.Stamps {
			row.Values = append(row.Values, Value{Column: stamp.Column, Declared: columns[stamp.Column], Evaluated: true})
		}
		w.Rows = append(w.Rows, row)
	}
	return w
}

// OfInsertRelations is what r's statements of its rows' pairs sent: the targets
// each row's body names.
func OfInsertRelations(r backend.InsertRequest) Written {
	w := Written{Constraints: r.Constraints, Index: -1}
	for i := range r.Rows {
		for _, rel := range r.Relations {
			values := targetValues(rel.Field, rel.Schema, rel.Targets[i], r.Catalog)
			w.Rows = append(w.Rows, Row{Table: rel.Schema.JoinTable, Index: i, Values: values})
		}
	}
	return w
}

// OfUpdate is what r's owner statement sent.
func OfUpdate(r backend.UpdateRequest) Written {
	row := Row{Table: r.Resource.Table, Index: -1, Values: updateValues(r.Resource, r.Patch, r.Options, r.Catalog)}
	w := Written{Constraints: r.Constraints, Index: -1, Nullable: r.Resource.Members.Patched(r.Patch), Rows: []Row{row}}
	return w
}

// OfUpdateRelations is what r's statements of its membership changes sent, and
// the touch that stamps and counts the rows they moved.
func OfUpdateRelations(r backend.UpdateRequest) Written {
	w := Written{Constraints: r.Constraints, Index: -1, Rows: pairRows(r.Patch, -1, r.Catalog)}
	touched := Row{Table: r.Resource.Table, Index: -1, Values: countedValues(r.Resource, r.Options, r.Catalog)}
	w.Rows = append(w.Rows, touched)
	return w
}

// OfBatchRelations is what r's statements of its rows' pairs sent, and the touch
// that stamps and counts the rows they moved.
func OfBatchRelations(r backend.UpdateBatchRequest) Written {
	w := Written{Constraints: r.Constraints, Index: -1}
	related := 0
	for _, row := range r.Rows {
		pairs := pairRows(row.Patch, row.At, r.Catalog)
		if len(pairs) == 0 {
			continue
		}
		related++
		w.Index, w.Rows = row.At, append(w.Rows, pairs...)
	}
	if related != 1 {
		w.Index = -1
	}
	touched := Row{Table: r.Resource.Table, Index: -1, Values: countedValues(r.Resource, r.Options, r.Catalog)}
	w.Rows = append(w.Rows, touched)
	return w
}

// pairRows are the pairs p's relation changes name, a row of each pair table, of
// the request's row index.
func pairRows(p *patch.ParsedPatch, index int, catalog core.Catalog) []Row {
	var rows []Row
	for _, op := range p.Operations() {
		rel := op.Schema.Relation
		if rel == nil {
			continue
		}
		targets, _ := corevalue.AnySlice(op.Value)
		values := targetValues(memberOf(op), rel, targets, catalog)
		rows = append(rows, Row{Table: rel.JoinTable, Index: index, Values: values})
	}
	return rows
}

// OfUpdateBatch is what r's owner statements sent.
func OfUpdateBatch(r backend.UpdateBatchRequest) Written {
	patches := make([]*patch.ParsedPatch, len(r.Rows))
	w := Written{Constraints: r.Constraints, Index: -1}
	for i, row := range r.Rows {
		patches[i] = row.Patch
		w.Rows = append(w.Rows, Row{Table: r.Resource.Table, Index: row.At, Values: updateValues(r.Resource, row.Patch, r.Options, r.Catalog)})
	}
	w.Nullable = r.Resource.Members.Patched(patches...)
	return w
}

// membersGiven are the ones of members, by column, that body names.
func membersGiven(members map[string]string, body *patch.ParsedPatch) map[string]string {
	named := backend.WriteMembers{Update: members}
	given := named.Patched(body)
	return given
}

// updateValues are what an update of p gives the columns of res's table: each
// operation's value, and what the server writes beside them (options).
func updateValues(res *backend.Resource, p *patch.ParsedPatch, options backend.UpdateOptions, catalog core.Catalog) []Value {
	columns := catalog[res.Table]
	types := make(map[string]core.TypeInfo, len(res.TableColumns))
	for _, c := range res.TableColumns {
		types[c.Name] = c.Type
	}
	var values []Value
	for _, op := range p.Operations() {
		column := op.Schema.SQLColumn
		if column == "" || op.Op == patch.PatchOpTest {
			continue
		}
		value := operationValue(op, types[column].StoredIn(columns[column]))
		value.Column, value.Declared = column, columns[column]
		value.Member = res.Members.Update[column]
		values = append(values, value)
	}
	values = append(values, countedValues(res, options, catalog)...)
	return values
}

// operationValue is what op, an operation on a column of type t, writes
// there: the value of a column it writes whole, the element it appends to an
// array as a list of it, or the part of a document it writes. A value that
// has no storage form is one the database computes.
func operationValue(op *patch.PatchOperation, t core.TypeInfo) Value {
	computed := Value{Evaluated: true}
	tokens, err := core.ParsePointer(op.Path)
	if err != nil {
		return computed
	}
	below := len(tokens) > 1
	appends := op.Op == patch.PatchOpArrayAppend || below && t.Type == core.FieldTypeArray
	if !below && !appends && !op.Merge {
		stored, storageErr := corevalue.StorageValue(t, op.Value)
		value := Value{Stored: stored, Evaluated: storageErr != nil}
		return value
	}
	part := op.Value
	if appends {
		part = []any{op.Value}
	}
	text, err := coretext.Marshal(part)
	value := Value{Stored: string(text), Part: !appends, Evaluated: err != nil}
	return value
}

// countedValues are the columns of res's table an update of options counts or
// stamps by an expression.
func countedValues(res *backend.Resource, options backend.UpdateOptions, catalog core.Catalog) []Value {
	columns := catalog[res.Table]
	var values []Value
	for _, column := range options.Increments {
		values = append(values, Value{Column: column, Declared: columns[column], Evaluated: true})
	}
	for _, stamp := range options.Stamps {
		if stamp.SQL != "" {
			values = append(values, Value{Column: stamp.Column, Declared: columns[stamp.Column], Evaluated: true})
		}
	}
	return values
}

// targetValues are targets, the keys member, a relation's, names, as the
// columns of the relation's table hold them.
func targetValues(member string, rel *core.RelationSchema, targets []any, catalog core.Catalog) []Value {
	named := rel.NamedKey()
	columns := catalog[rel.JoinTable]
	var values []Value
	for _, target := range targets {
		key, composite := target.(core.Key)
		if !composite {
			key = core.Key{target}
		}
		for i, at := range named {
			if i >= len(key) {
				break
			}
			column := rel.TargetColumns[at]
			stored, err := corevalue.StorageValue(rel.TargetTypes[at], key[i])
			values = append(values, Value{Column: column, Declared: columns[column], Stored: stored, Member: member, Evaluated: err != nil})
		}
	}
	return values
}

// memberOf is the JSON name of the member op writes.
func memberOf(op *patch.PatchOperation) string {
	tokens, err := core.ParsePointer(op.Path)
	if err != nil || len(tokens) == 0 {
		return ""
	}
	member := tokens[0]
	return member
}

// appendNew is list with value, once.
func appendNew(list []string, value string) []string {
	if slices.Contains(list, value) {
		return list
	}
	list = append(list, value)
	return list
}
