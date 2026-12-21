package engine

import (
	"context"
)

// Population is req, checked as its list would be under scope, as the
// request of its totals alone (populationRequest).
func (r *Core) Population(ctx context.Context, req *ListRequest, scope Scope) (*ListRequest, error) {
	err := r.ready(ctx, scope)
	if err != nil {
		return nil, err
	}
	_, err = r.composeList(req, scope)
	if err != nil {
		return nil, err
	}
	input := ListInput{NoRows: true, IncludeTotal: req.total, Facets: req.facets}
	population, err := r.parseListInputAt(input, req.now)
	if err != nil {
		return nil, err
	}
	population.filter = req.filter
	return population, nil
}
