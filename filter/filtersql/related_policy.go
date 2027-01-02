package filtersql

import (
	"errors"
	"fmt"
	"time"

	"github.com/ashtonian/quarry/filter"
)

// relatedPolicies is the server's policy for each policy-scoped relation's
// target table (RelationScope.Related), compiled at one instant: however
// often a statement names a table, its relative-time tokens admit the same
// related rows, and the same as the statement's own policy.
type relatedPolicies struct {
	byTable map[string]*filter.PolicyConstraints
	// now is the instant the policies' relative-time tokens resolve against.
	now time.Time
}

// check refuses policies with no instant to resolve at: each statement of a
// request would have to choose its own.
func (r relatedPolicies) check() error {
	if len(r.byTable) > 0 && r.now.IsZero() {
		err := errors.New("filter: RelationScope.Related holds policies and RelationScope.Now no instant: set it to the request's")
		return err
	}
	return nil
}

// at is r resolved at now, a list's own instant, unless r already holds the
// instant its scope named (RelationScope.Now).
func (r relatedPolicies) at(now time.Time) relatedPolicies {
	if r.now.IsZero() {
		r.now = now
	}
	return r
}

// on is nested, the filter a relation predicate on f holds its target's
// rows to, ANDed with the policy for f's target table; nil nested is the
// policy alone. A scope holding no policy for the table is
// ErrRelatedPolicyRequired.
func (r relatedPolicies) on(f *filter.FieldSchema, nested *filter.FilterNode) (*filter.FilterNode, error) {
	table := f.Relation.RelatedTable()
	pc, ok := r.byTable[table]
	if !ok {
		err := fmt.Errorf("relation %s on %s: %w", f.ExternalName, table, ErrRelatedPolicyRequired)
		return nil, err
	}
	ast, err := filter.ApplyPolicyConstraintsAnchored(f.Related, &filter.FilterAST{Root: nested}, pc, r.now)
	if err != nil {
		err = fmt.Errorf("relation %s: %w", f.ExternalName, err)
		return nil, err
	}
	return ast.Root, nil
}
