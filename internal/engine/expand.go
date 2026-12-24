package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/quarryerr"
)

// The expansions below are a list's related rows beside their keys
// (Expandable): the relation's include, capped per owner, and the rows of
// the target resource its keys name, scanned into the target's row type
// under the relation's own field mask.

// expandedRows scans rows of columns (every column the resource reads
// when nil), each a *Partial of the resource's row type under mask
// (Declaration.PartialRow), by its key's text, name of its normalized key:
// the rows of the target of an expansion.
func (r *Core) expandedRows(rows backend.Rows, columns []string, mask *FieldMask, name func(core.Key) (string, error)) (map[string]any, error) {
	items, err := r.scanRowsOver(rows, columns, 0)
	if err != nil {
		return nil, err
	}
	kc := r.keyColumns()
	out := make(map[string]any, items.Len())
	for i := range items.Len() {
		row := items.at(i)
		var key Key
		key, err = r.KeyOf(row)
		if err != nil {
			return nil, err
		}
		var normalized Key
		normalized, err = kc.normalize(key)
		if err != nil {
			return nil, err
		}
		var text string
		text, err = name(normalized)
		if err != nil {
			return nil, err
		}
		out[text] = r.PartialRow(row, mask)
	}
	return out, nil
}

// expansion is an Expandable relation of a resource: the relation as its
// include reads it, its target and the most related rows it carries per
// owner.
type expansion struct {
	// relation is the field an include of the relation reads
	// (backend.Expansion.Relation).
	relation *filter.FieldSchema
	target   *Core
	limit    int
}

// checkExpandable refuses an expansion its relation cannot carry: a limit
// without Expandable or below one, a has-many or many-to-many that does
// not correlate on the owner's key, which its rows are grouped by, a
// belongs-to whose foreign key holds another of the target's columns than
// its key, which its rows are named by, and a target declared
// UnverifiedKey, whose key may name several rows.
func (r *Declaration) checkExpandable(name string, rel Relation, rs *core.RelationSchema, target *Declaration) error {
	switch {
	case !rel.expandable && rel.expandLimit != nil:
		err := fmt.Errorf("quarry: %s: relation %q: ExpandLimit caps an expansion, and the relation is not Expandable", r.Table, name)
		return err
	case !rel.expandable:
		return nil
	case rel.expandLimit != nil && *rel.expandLimit < 1:
		err := fmt.Errorf("quarry: %s: relation %q: ExpandLimit %d is not positive", r.Table, name, *rel.expandLimit)
		return err
	case target.keyUnverified:
		err := fmt.Errorf("quarry: %s: relation %q: an expansion names each row of %s by its key, and %s is declared UnverifiedKey, whose key several rows may have",
			r.Table, name, target.Table, target.Table)
		return err
	case rel.kind == core.BelongsTo && !slices.Equal(rs.SourceColumns, target.PK):
		err := fmt.Errorf("quarry: %s: relation %q: an expansion names a belongs-to's target by its key (%s), and the foreign key references %s",
			r.Table, name, strings.Join(target.PK, ", "), strings.Join(rs.SourceColumns, ", "))
		return err
	case rel.kind != core.BelongsTo && !slices.Equal(rs.OwnerColumns(), r.PK):
		err := fmt.Errorf("quarry: %s: relation %q: an expansion groups related rows by the owner's key (%s), and the relation correlates on %s",
			r.Table, name, strings.Join(r.PK, ", "), strings.Join(rs.OwnerColumns(), ", "))
		return err
	}
	return nil
}

// limitOfExpansion is the most related rows an expansion of rel carries
// per owner (ExpandLimit, DefaultExpandLimit unset); 0 for a relation that
// is not Expandable.
func (rel Relation) limitOfExpansion() int {
	switch {
	case !rel.expandable:
		return 0
	case rel.expandLimit != nil:
		return *rel.expandLimit
	}
	return DefaultExpandLimit
}

// newExpansion is the expansion of field, an Expandable relation
// (checkExpandable admitted it) to target, bound on r's provider. A has-many or many-to-many is
// read as its include is read. A belongs-to has no include: its related
// key is the owner's foreign key, so it is read as a many-to-many through
// the owner's own table, from the page's keys to the target's key the
// foreign key holds, joined to the target as visible to the request, and
// grouped by the owner's key as every include is.
func (r *Core) newExpansion(field *filter.FieldSchema, target *Core) *expansion {
	read := *field
	if field.Relation.Kind == core.BelongsTo {
		rs := field.Relation
		kc := r.keyColumns()
		read.Relation = &core.RelationSchema{
			Kind: core.ManyToMany, JoinTable: r.Table,
			SourceColumns: slices.Clone(r.PK), OwnerKey: slices.Clone(r.PK), SourceTypes: kc.types,
			TargetColumns: slices.Clone(rs.OwnerKey), TargetTypes: rs.TargetTypes,
			TargetTable: target.Table, TargetKeys: rs.TargetColumns,
			TargetTenant: rs.TenantColumn, TargetDeleted: rs.DeletedColumn, Policy: rs.Policy,
		}
		if rs.TargetKeyTenant != "" {
			// The owner's column holding the target's tenant is the pair's.
			at := slices.Index(rs.TargetColumns, rs.TargetKeyTenant)
			read.Relation.TargetKeyTenant = rs.OwnerKey[at]
		}
		read.RelatedBy = r.correlationFields(r.PK)
	}
	e := &expansion{relation: &read, target: target, limit: field.ExpandLimit}
	return e
}

// listExpansion is one relation a list request expands: its expansion,
// its rows' field mask, the target's columns the mask reads, and the most
// related rows an owner carries.
type listExpansion struct {
	name string
	exp  *expansion
	// fields are the mask's names, as the request gave them; nil carries
	// every field, and mask and columns are then nil.
	fields   []string
	mask     *FieldMask
	columns  []string
	perOwner int
}

func (r *Core) expandName(name string) error {
	_, ok := r.FilterSchema.RequestField(name)
	if !ok {
		err := unknownListField(fmt.Sprintf("expand field '%s' does not exist", name), name)
		return err
	}
	_, ok = r.expansions[name]
	if !ok {
		err := quarryerr.NewError(quarryerr.CodeInvalidRelation, fmt.Sprintf("field '%s' is not an expandable relation", name), quarryerr.WithField(name))
		return err
	}
	return nil
}

// parseExpand validates a list's expansions (ListInput.Expand,
// ExpandFields) for a page of pageSize rows that includes include: each
// an expandable relation (E2071 for no field, E2083 for another field),
// each mask naming the target's response fields (E2071) of a relation the
// list expands (E2067), and at most filtersql.MaxIncludes relations included
// and expanded together (E2083). The page's rows share MaxExpandRows
// evenly among its expansions, and each owner carries at most its share
// over the page size, at most the relation's ExpandLimit; a page too large
// to carry one row per owner is E2067.
func (r *Core) parseExpand(names []string, masks map[string][]string, include []string, pageSize int) ([]listExpansion, error) {
	expanded, err := listNames(names, r.expandName)
	if err != nil {
		return nil, err
	}
	for _, relation := range slices.Sorted(maps.Keys(masks)) {
		if !slices.Contains(expanded, relation) {
			param := filter.ExpandFieldsParam(relation)
			err = listParamError(param, fmt.Sprintf("%s masks the rows of a relation the list does not expand", param))
			return nil, err
		}
	}
	if len(expanded) == 0 {
		return nil, nil
	}
	relations := len(expanded)
	for _, name := range include {
		if !slices.Contains(expanded, name) {
			relations++
		}
	}
	if relations > filtersql.MaxIncludes {
		err = quarryerr.NewError(quarryerr.CodeInvalidRelation, fmt.Sprintf("a list includes and expands at most %d relations, got %d", filtersql.MaxIncludes, relations),
			quarryerr.WithParameter(filter.ParamExpand))
		return nil, err
	}
	perOwner := r.expandShare(len(expanded), pageSize)
	if perOwner == 0 {
		share := r.maxExpand / len(expanded)
		err = listParamError(filter.ParamPageSize, fmt.Sprintf("a page expanding %d relations holds at most %d rows, its share of the %d related rows a page expands; got page_size %d",
			len(expanded), share, r.maxExpand, pageSize))
		return nil, err
	}
	out := make([]listExpansion, len(expanded))
	for i, name := range expanded {
		exp := r.expansions[name]
		e := listExpansion{name: name, exp: exp, perOwner: min(exp.limit, perOwner)}
		e.fields, err = listNames(masks[name], expandMaskName(name, exp.target))
		if err != nil {
			return nil, err
		}
		if len(e.fields) > 0 {
			var members []string
			for _, field := range e.fields {
				member := exp.target.maskable[field].member
				if member != "" {
					members = append(members, member)
				}
			}
			e.mask = NewFieldMask(e.fields, members)
			e.columns = exp.target.maskColumns(e.fields, filter.CursorPlan{})
		}
		out[i] = e
	}
	return out, nil
}

// expandShare is the most related rows each of rows owners carries of
// each of expanded relations: the page's rows (MaxExpandRows) shared
// evenly among its expansions, and each expansion's share evenly among
// the page's rows. Zero when the share holds no row an owner.
func (r *Core) expandShare(expanded, rows int) int {
	share := r.maxExpand / expanded
	perOwner := share / rows
	return perOwner
}

// expandMaskName refuses a name of relation's field mask that is no
// response field of its target, as the list's own mask refuses one
// (maskName), naming the parameter.
func expandMaskName(relation string, target *Core) func(string) error {
	maskName := func(name string) error {
		err := target.maskName(name)
		if err == nil {
			return nil
		}
		err = quarryerr.NewError(quarryerr.CodeUnknownField, fmt.Sprintf("response field '%s' of relation '%s' does not exist", name, relation),
			quarryerr.WithField(name), quarryerr.WithParameter(filter.ExpandFieldsParam(relation)))
		return err
	}
	return maskName
}

// backendExpansions are the request's expansions as its executor reads
// them (backend.ListRequest.Expand).
func backendExpansions(expand []listExpansion) []backend.Expansion {
	if len(expand) == 0 {
		return nil
	}
	out := make([]backend.Expansion, len(expand))
	for i, e := range expand {
		out[i] = backend.Expansion{Relation: e.exp.relation, Target: e.exp.target.Desc, Columns: e.columns, PerOwner: e.perOwner}
	}
	return out
}

// agree holds an expansion's keys on page and its rows to each other: a
// store that reads a key's row after the key can find none. The page drops
// such a key, and any row no key names, so every key it names for the
// relation has its row and every row is named.
func agree[T any](page *filter.Page[T], field string, rows map[string]any) {
	named := make(map[string]bool, len(rows))
	owners := page.Relations[field]
	for owner, keys := range owners {
		kept := keys[:0]
		for _, key := range keys {
			_, ok := rows[key]
			if ok {
				kept = append(kept, key)
				named[key] = true
			}
		}
		if len(kept) == 0 {
			delete(owners, owner)
			continue
		}
		owners[owner] = kept
	}
	if owners != nil && len(owners) == 0 {
		delete(page.Relations, field)
	}
	for key := range rows {
		if !named[key] {
			delete(rows, key)
		}
	}
}
