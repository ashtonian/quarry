package filter

// IncludeRows is an include's result: the related IDs grouped by owner key,
// and the owners whose IDs were cut at the limit. Every key is its text
// (corevalue.KeyText): a one-column key's value, a longer key the JSON array of
// its values' texts.
type IncludeRows struct {
	IDs       map[string][]string
	Truncated []string
}

// SetInclude replaces a field's related IDs and truncated owners. Empty
// projections are omitted. The page retains the supplied maps and slices.
func (p *Page[T]) SetInclude(field string, rows IncludeRows) {
	if len(rows.IDs) > 0 {
		if p.Relations == nil {
			p.Relations = map[string]map[string][]string{}
		}
		p.Relations[field] = rows.IDs
	} else {
		delete(p.Relations, field)
	}
	if len(rows.Truncated) > 0 {
		if p.Truncated == nil {
			p.Truncated = map[string][]string{}
		}
		p.Truncated[field] = rows.Truncated
	} else {
		delete(p.Truncated, field)
	}
}

// SetExpanded replaces a field's expanded rows, by key text; no rows are
// omitted. The page retains the supplied map.
func (p *Page[T]) SetExpanded(field string, rows map[string]any) {
	if len(rows) == 0 {
		delete(p.Expanded, field)
		return
	}
	if p.Expanded == nil {
		p.Expanded = map[string]map[string]any{}
	}
	p.Expanded[field] = rows
}
