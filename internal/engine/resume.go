package engine

import (
	"context"
	"fmt"
	"slices"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/sqlexec"
)

// resume is list positioned at its cursor's row where the cursor carries
// sort values cut short (filter.PageToken.Short): it reads them back from
// the row the cursor's key names, under the list's own scope s, so a cursor
// tells nothing of a row the caller may not read. Any other list is
// returned as it is, and reads nothing.
func (r *Core) resume(ctx context.Context, reads sqlexec.Executor, list *filtersql.ComposedList, s Scope) (*filtersql.ComposedList, error) {
	token := list.Cursor()
	if !token.Short() {
		return list, nil
	}
	plan := list.Plan()
	key := make(Key, len(r.PK))
	for i, column := range r.PK {
		at := slices.IndexFunc(plan.Keys, func(k filter.CursorKey) bool {
			isKey := k.Column == column
			return isKey
		})
		key[i] = token.Fields[at].Value
	}
	req := &ListRequest{pageSize: 1, now: r.Cfg.Now(), schema: r.FilterSchema}
	edge, err := r.composeListOf(req, s, &filter.PolicyConstraint{Fields: r.PK, Operator: filter.OpEq, Value: key})
	if err != nil {
		err = fmt.Errorf("quarry: %s: reading a cursor's row: %w", r.Table, err)
		return nil, err
	}
	edge.Op = OperationGet
	edge.Columns = r.maskColumns(nil, plan)
	page, err := r.list(ctx, reads, edge, nil)
	if err != nil {
		return nil, err
	}
	var row *filter.PageToken
	rows := page.Rows.Len()
	if rows > 0 {
		row, err = plan.Token(token.Reverse, func(column string) (any, error) {
			value, err := r.ColumnValue(page.Rows.at(0), column)
			return value, err
		})
		if err != nil {
			return nil, err
		}
	}
	resumed, err := list.Resume(row)
	return resumed, err
}
