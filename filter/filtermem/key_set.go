package filtermem

import (
	"github.com/ashtonian/quarry/filter"
)

// expandKeySet is the OR, over the keys, of the AND of each field's equality:
// what the set means, for a backend that evaluates rows one at a time.
func expandKeySet(ks *filter.KeySet) *filter.FilterNode {
	branches := make([]*filter.FilterNode, len(ks.Keys))
	for i, k := range ks.Keys {
		terms := make([]*filter.FilterNode, len(ks.Fields))
		for j, f := range ks.Fields {
			terms[j] = &filter.FilterNode{Field: f, Op: filter.OpEq, Value: k[j]}
		}
		branches[i] = &filter.FilterNode{Op: filter.OpAnd, Children: terms}
	}
	disjunction := &filter.FilterNode{Op: filter.OpOr, Children: branches}
	return disjunction
}
