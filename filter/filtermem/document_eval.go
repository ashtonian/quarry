package filtermem

import (
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/jsondoc"
)

// typedMember reports a member of type t is compared, keyed and sorted by
// its Scalar alone (jsondoc.ReadPathScalar), which every reading of it holds
// exactly. A timestamp member is not: its shape is checked as it is read,
// but an instant that does not exist ("2026-02-30T00:00:00Z") is refused
// only where it is compared, as PostgreSQL refuses the cast, so a filter
// checks its instant as it compares it (checkedInstant), a sort key as it
// reads it (filter.KeyValueOrder.Read), and FacetKeys reads it boxed.
func typedMember(t core.FieldType) bool {
	ok := t != core.FieldTypeTimestamp
	return ok
}

// documentTruth is op's truth on doc, a document column's present value,
// as jsonb decides it: decoded JSON as corevalue.JSONEqual, JSONContains and
// JSONHasKey read it, a Document on its entries alike. lit is the filter's
// document, key a `$has_key`'s key.
func documentTruth(op filter.FilterOperator, lit any, key string, doc any) Truth {
	d, held := jsondoc.AsDocument(doc)
	if held {
		top := jsondoc.Top(d)
		switch op {
		case filter.OpEq:
			truth := truthOf(jsondoc.Equal(d, top, lit))
			return truth
		case filter.OpNe:
			truth := truthOf(!jsondoc.Equal(d, top, lit))
			return truth
		case filter.OpContains:
			truth := truthOf(jsondoc.ContainsDocument(d, top, lit))
			return truth
		}
		truth := truthOf(jsondoc.HasKey(d, top, key))
		return truth
	}
	switch op {
	case filter.OpEq:
		truth := truthOf(corevalue.JSONEqual(doc, lit))
		return truth
	case filter.OpNe:
		truth := truthOf(!corevalue.JSONEqual(doc, lit))
		return truth
	case filter.OpContains:
		truth := truthOf(jsondoc.JSONContains(doc, lit))
		return truth
	}
	truth := truthOf(jsondoc.JSONHasKey(doc, key))
	return truth
}
