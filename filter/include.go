package filter

// IncludeRows is an include's result: the related IDs grouped by owner key,
// and the owners whose IDs were cut at the limit. Every key is its text
// (corevalue.KeyText): a one-column key's value, a longer key the JSON array of
// its values' texts.
type IncludeRows struct {
	IDs       map[string][]string
	Truncated []string
}

// SetInclude replaces a field's related IDs and truncated owners on p.
// Empty projections are omitted. The page retains the supplied maps and
// slices.
//
// It is a function, and SetExpanded is: a method of Page would be compiled
// for every item type a program lists, and these only where they are
// called.
func SetInclude[T any](p *Page[T], field string, rows IncludeRows) {
	setInclude(&p.Relations, &p.Truncated, field, rows)
}

// SetExpanded replaces a field's expanded rows on p, by key text; no rows
// are omitted. The page retains the supplied map.
func SetExpanded[T any](p *Page[T], field string, rows map[string]any) {
	setExpanded(&p.Expanded, field, rows)
}

// setInclude is SetInclude on a page's Relations and Truncated, which
// need no item type.
func setInclude(relations *map[string]map[string][]string, truncated *map[string][]string, field string, rows IncludeRows) {
	if len(rows.IDs) > 0 {
		if *relations == nil {
			*relations = map[string]map[string][]string{}
		}
		(*relations)[field] = rows.IDs
	} else {
		delete(*relations, field)
	}
	if len(rows.Truncated) > 0 {
		if *truncated == nil {
			*truncated = map[string][]string{}
		}
		(*truncated)[field] = rows.Truncated
	} else {
		delete(*truncated, field)
	}
}

// setExpanded is SetExpanded on a page's Expanded, as setInclude is
// SetInclude.
func setExpanded(expanded *map[string]map[string]any, field string, rows map[string]any) {
	if len(rows) == 0 {
		delete(*expanded, field)
		return
	}
	if *expanded == nil {
		*expanded = map[string]map[string]any{}
	}
	(*expanded)[field] = rows
}
