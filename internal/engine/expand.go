package engine

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/quarryerr"
)

// The expansions below are a list's related rows beside their keys
// (Expandable): the relation's include, capped per owner, and the rows of
// the target resource its keys name, scanned into the target's row type
// under the relation's own field mask. A path (commands.receipts) expands
// its last relation for the rows of the expansion one relation shorter, so
// each path is one expansion and one statement.

// expandedSet are the rows an expansion read: each row once, by the text
// the page names it by, and what a longer path, whose rows these own, needs
// of them: their normalized keys, in the order read, and the page's name of
// each by the text of its whole key, which the path's statement names its
// owners by.
type expandedSet struct {
	rows  map[string]any
	keys  []core.Key
	names map[string]string
}

// expandedRows scans rows of columns (every column the resource reads
// when nil), each a *Partial of the resource's row type under mask
// (Declared.PartialRow), by its key's text, name of its normalized key:
// the rows of the target of an expansion.
func (r *Core) expandedRows(rows backend.Rows, columns []string, mask *FieldMask, name func(core.Key) (string, error)) (expandedSet, error) {
	items, err := r.scanRowsOver(rows, columns, 0)
	if err != nil {
		return expandedSet{}, err
	}
	kc := r.keyColumns()
	keys, err := r.keys(items)
	if err != nil {
		return expandedSet{}, err
	}
	// The keys kept take the places of those read, so the list is made once.
	read := expandedSet{rows: make(map[string]any, items.Len()), keys: keys[:0], names: make(map[string]string, items.Len())}
	for i, key := range keys {
		row := items.at(i)
		var normalized Key
		normalized, err = corevalue.NormalizeKey(kc.types, key)
		if err != nil {
			err = kc.keyError(ErrKeyInvalid, err)
			return expandedSet{}, err
		}
		copy(key, normalized)
		var text string
		text, err = name(key)
		if err != nil {
			return expandedSet{}, err
		}
		// Several owners may name one row, which comes back once for each.
		_, seen := read.rows[text]
		if seen {
			continue
		}
		read.keys = append(read.keys, key)
		read.names[corevalue.KeyText(key)] = text
		read.rows[text] = r.PartialRow(row, mask)
	}
	return read, nil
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
	// toOne is a belongs-to, whose owner has at most one related row.
	toOne bool
}

// checkExpandable refuses an expansion its relation cannot carry: a limit
// without Expandable or below one, a has-many or many-to-many that does
// not correlate on the owner's key, which its rows are grouped by, a
// belongs-to whose foreign key holds another of the target's columns than
// its key, which its rows are named by, and a target declared
// UnverifiedKey, whose key may name several rows.
func (r *Declared) checkExpandable(name string, rel Relation, rs *core.RelationSchema, target *Declared) error {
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
	toOne := field.Relation.Kind == core.BelongsTo
	e := &expansion{relation: &read, target: target, limit: field.ExpandLimit, toOne: toOne}
	return e
}

// listExpansion is one path a list request expands: the expansion of its
// last relation, its rows' field mask, the target's columns the mask reads,
// and the most related rows an owner carries.
type listExpansion struct {
	// path is the path's relations joined by ".", as the request and the
	// page name the expansion.
	path string
	// parent is the index of the path one relation shorter, whose rows own
	// this one's, and -1 for a relation of the list's resource, whose owners
	// are the page's rows. A path follows its parent.
	parent int
	exp    *expansion
	// fields are the mask's names, as the request gave them; nil carries
	// every field, and mask and columns are then nil.
	fields   []string
	mask     *FieldMask
	columns  []string
	perOwner int
}

// expansionAt is the index in expand of path, -1 when it expands no such
// path.
func expansionAt(expand []listExpansion, path string) int {
	at := slices.IndexFunc(expand, func(e listExpansion) bool {
		ok := e.path == path
		return ok
	})
	return at
}

// pathSeparator joins the relations of a path. A relation is named by an
// identifier, which holds none.
const pathSeparator = "."

// isPath reports whether name, a key of a page's relations, is a path's and
// not a relation's.
func isPath(name string) bool {
	ok := strings.Contains(name, pathSeparator)
	return ok
}

// pathSegments are the relations of path: the whole of it on a resource
// that expands no path (ExpandDepth), where a name with a "." is no field.
func (r *Core) pathSegments(path string) []string {
	if r.expandDepth == 1 {
		segments := []string{path}
		return segments
	}
	segments := strings.Split(path, pathSeparator)
	return segments
}

// expandPath refuses a name expand may not hold: a relation of the resource,
// or a path of at most ExpandDepth relations joined by ".", each Expandable
// on the resource the one before it reaches. A first name of no field is
// E2071; every other refusal is E2083, which a client can tell from the
// schema document alone.
func (r *Core) expandPath(path string) error {
	segments := r.pathSegments(path)
	if len(segments) > r.expandDepth {
		err := quarryerr.NewError(quarryerr.CodeInvalidRelation, fmt.Sprintf("%s expands paths of at most %d relations, got %q", r.Table, r.expandDepth, path),
			quarryerr.WithField(path))
		return err
	}
	_, ok := r.FilterSchema.RequestField(segments[0])
	if !ok {
		err := unknownListField(fmt.Sprintf("expand field '%s' does not exist", segments[0]), segments[0])
		return err
	}
	owner := r
	for i, name := range segments {
		exp, ok := owner.expansions[name]
		if !ok {
			prefix := strings.Join(segments[:i+1], pathSeparator)
			err := quarryerr.NewError(quarryerr.CodeInvalidRelation, fmt.Sprintf("field '%s' is not an expandable relation", prefix), quarryerr.WithField(prefix))
			return err
		}
		owner = exp.target
	}
	return nil
}

// expandTree are the expansions of paths, which expandPath admitted: each
// path and every shorter one it runs through, once, a parent before its
// paths.
func (r *Core) expandTree(paths []string) []listExpansion {
	var out []listExpansion
	for depth := 1; depth <= r.expandDepth; depth++ {
		for _, path := range paths {
			segments := r.pathSegments(path)
			if len(segments) < depth {
				continue
			}
			prefix := strings.Join(segments[:depth], pathSeparator)
			at := expansionAt(out, prefix)
			if at >= 0 {
				continue
			}
			parent, owner := -1, r
			if depth > 1 {
				parent = expansionAt(out, strings.Join(segments[:depth-1], pathSeparator))
				owner = out[parent].exp.target
			}
			exp := owner.expansions[segments[depth-1]]
			out = append(out, listExpansion{path: prefix, parent: parent, exp: exp})
		}
	}
	return out
}

// parseExpand validates a list's expansions (ListInput.Expand,
// ExpandFields) for a page of pageSize rows that includes include: each an
// expandable relation or path (E2071 for no field, E2083 for another field
// or a path longer than ExpandDepth), each mask naming the target's response
// fields (E2071) of a path the list expands (E2067), and at most
// filtersql.MaxIncludes relations included and expanded together, each
// relation of a path counting once (E2083). The expansions share
// MaxExpandRows (shareRows); a page too large to carry one row per owner is
// E2067.
func (r *Core) parseExpand(names []string, masks map[string][]string, include []string, pageSize int) ([]listExpansion, error) {
	paths, err := listNames(names, r.expandPath)
	if err != nil {
		return nil, err
	}
	expand := r.expandTree(paths)
	for _, path := range corebase.SortedKeys(masks) {
		at := expansionAt(expand, path)
		if at < 0 {
			param := filter.ExpandFieldsParam(path)
			err = listParamError(param, fmt.Sprintf("%s masks the rows of a relation the list does not expand", param))
			return nil, err
		}
	}
	if len(expand) == 0 {
		return nil, nil
	}
	relations := len(expand)
	for _, name := range include {
		at := expansionAt(expand, name)
		if at < 0 {
			relations++
		}
	}
	if relations > filtersql.MaxIncludes {
		err = quarryerr.NewError(quarryerr.CodeInvalidRelation, fmt.Sprintf("a list includes and expands at most %d relations, got %d", filtersql.MaxIncludes, relations),
			quarryerr.WithParameter(filter.ParamExpand))
		return nil, err
	}
	shared := r.shareRows(expand, pageSize)
	if !shared {
		share := r.maxExpand / len(expand)
		err = listParamError(filter.ParamPageSize, fmt.Sprintf("a page expanding %d relations holds at most %d rows, its share of the %d related rows a page expands; got page_size %d",
			len(expand), share, r.maxExpand, pageSize))
		return nil, err
	}
	for i := range expand {
		e := &expand[i]
		e.fields, err = listNames(masks[e.path], expandMaskName(e.path, e.exp.target))
		if err != nil {
			return nil, err
		}
		if len(e.fields) == 0 {
			continue
		}
		var members []string
		for _, field := range e.fields {
			member := e.exp.target.maskable[field].member
			if member != "" {
				members = append(members, member)
			}
		}
		e.mask = NewFieldMask(e.fields, members)
		e.columns = e.exp.target.maskColumns(e.fields, filter.CursorPlan{})
	}
	return expand, nil
}

// shareRows sets the most related rows each owner carries of each expansion
// of a page of rows rows, and reports whether each carries at least one.
//
// The expansions share MaxExpandRows evenly. The owners of a path are at
// most the rows its parent's expansion carries, so what a to-many relation's
// share leaves per owner is split with the to-many relations after it: each
// carries the nth root, n counting the to-many relations from it to the end
// of the longest path through it. A relation that ends its paths, and so
// every relation of a list without one, carries its share over its owners.
// A relation carries no more than its ExpandLimit. A page therefore expands
// at most MaxExpandRows rows whatever the rows hold.
func (r *Core) shareRows(expand []listExpansion, rows int) bool {
	share := r.maxExpand / len(expand)
	// A path follows its parent, so the walk back sees every longer path
	// before the one it runs through.
	toMany := make([]int, len(expand))
	for i := len(expand) - 1; i >= 0; i-- {
		if !expand[i].exp.toOne {
			toMany[i]++
		}
		parent := expand[i].parent
		if parent >= 0 {
			toMany[parent] = max(toMany[parent], toMany[i])
		}
	}
	// carried are the most rows each expansion reads.
	carried := make([]int, len(expand))
	for i := range expand {
		e := &expand[i]
		owners := rows
		if e.parent >= 0 {
			owners = carried[e.parent]
		}
		perOwner := share / owners
		if perOwner == 0 {
			return false
		}
		carried[i] = owners
		if e.exp.toOne {
			e.perOwner = min(perOwner, e.exp.limit)
			continue
		}
		e.perOwner = min(integerRoot(perOwner, toMany[i]), e.exp.limit)
		carried[i] = owners * e.perOwner
	}
	return true
}

// integerRoot is the largest number whose nth power is at most v; v and n
// are positive.
func integerRoot(v, n int) int {
	if n == 1 {
		return v
	}
	root := int(math.Pow(float64(v), 1/float64(n)))
	// The float estimate may be off by one either way.
	for !powerFits(root, n, v) {
		root--
	}
	for powerFits(root+1, n, v) {
		root++
	}
	return root
}

// powerFits reports whether the nth power of base, positive, is at most v,
// without computing a power that would overflow.
func powerFits(base, n, v int) bool {
	for range n {
		v /= base
	}
	ok := v >= 1
	return ok
}

// expandMaskName refuses a name of relation's field mask that is no
// response field of its target, as the list's own mask refuses one
// (maskName), naming the parameter.
func expandMaskName(relation string, target *Core) func(string) error {
	named := func(name string) error {
		err := maskName(target.maskable, name)
		if err == nil {
			return nil
		}
		err = quarryerr.NewError(quarryerr.CodeUnknownField, fmt.Sprintf("response field '%s' of relation '%s' does not exist", name, relation),
			quarryerr.WithField(name), quarryerr.WithParameter(filter.ExpandFieldsParam(relation)))
		return err
	}
	return named
}

// backendExpansions are the request's expansions as its executor reads
// them (backend.ListRequest.Expand).
func backendExpansions(expand []listExpansion) []backend.Expansion {
	if len(expand) == 0 {
		return nil
	}
	out := make([]backend.Expansion, len(expand))
	for i, e := range expand {
		out[i] = backend.Expansion{Path: e.path, Parent: e.parent, Relation: e.exp.relation, Target: e.exp.target.Desc, Columns: e.columns, PerOwner: e.perOwner}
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

// disown drops from page the keys of path whose owner is no row of owners,
// the rows of its parent.
func disown[T any](page *filter.Page[T], path string, owners map[string]any) {
	gone := func(owner string) bool {
		_, ok := owners[owner]
		missing := !ok
		return missing
	}
	related := page.Relations[path]
	for owner := range related {
		unowned := gone(owner)
		if unowned {
			delete(related, owner)
		}
	}
	if related != nil && len(related) == 0 {
		delete(page.Relations, path)
	}
	cut := slices.DeleteFunc(page.Truncated[path], gone)
	if len(cut) == 0 {
		delete(page.Truncated, path)
		return
	}
	page.Truncated[path] = cut
}

// followRowTenants holds each expansion of out, the backend's of expand, to
// the tenant of the row that owns it, for a list whose rows span tenants: the
// related rows of a row are its own tenant's. A path running through a
// resource without a tenant column, whose rows tenants share, has no tenant
// to hold the next relation's rows to where that relation's are a tenant's:
// it is E2083.
func (r *Core) followRowTenants(out []backend.Expansion, expand []listExpansion) error {
	for i, e := range expand {
		owner := r
		if e.parent >= 0 {
			owner = expand[e.parent].exp.target
		}
		relation := e.exp.relation.Relation
		scoped := relation.TenantColumn != "" || relation.TargetTenant != ""
		if owner.tenant == "" && scoped {
			err := quarryerr.NewError(quarryerr.CodeInvalidRelation, fmt.Sprintf("this list spans tenants and %s holds none: it cannot expand %q, whose rows are a tenant's", owner.Table, e.path),
				quarryerr.WithField(e.path), quarryerr.WithParameter(filter.ParamExpand))
			return err
		}
		out[i].RowTenant = owner.tenant
	}
	return nil
}
