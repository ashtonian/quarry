package filtersql

import (
	"errors"
	"fmt"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corebase"
)

// CheckFacets refuses each facetable field of schema whose facet d does not
// count as the other dialects do (Dialect.checkTermsFacet), naming the
// field, wrapping ErrUnsupportedDialect: a resource checks its schema
// when it is built, so a provider's refusal comes before any request.
// BuildFacetQuery refuses the same facets.
func CheckFacets(schema *filter.ResourceSchema, d Dialect) error {
	var errs []error
	for _, name := range corebase.SortedKeys(schema.Fields) {
		f := schema.Fields[name]
		if f.Facetable {
			errs = append(errs, checkDialectFacet(d, name, f, f.FacetConfig()))
		}
	}
	err := errors.Join(errs...)
	return err
}

// checkDialectFacet refuses field name's facet cfg where d does not count
// it as the other dialects do.
func checkDialectFacet(d Dialect, name string, f *filter.FieldSchema, cfg *filter.FacetSchema) error {
	if cfg.Type != filter.FacetTerms {
		return nil
	}
	err := d.checkTermsFacet(f)
	if err != nil {
		err = fmt.Errorf("facet %s: %w", name, err)
		return err
	}
	return nil
}
