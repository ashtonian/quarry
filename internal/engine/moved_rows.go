package engine

import (
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
)

// movedRows are what an update's or an update batch's sink keeps of its relation
// changes: the owners of the pairs they moved, and its rows as the statements after
// them left them (backend.UpdateSink).
type movedRows struct {
	// paired are the owners of the pairs moved, by relation.
	paired []*pairedOwners
	// pairs counts them.
	pairs int64
	// reread are the rows read again, in the order they were.
	reread RowSlice
}

// scanPaired keeps the owner key of each pair rows holds (pairedOwners), of
// relation, and counts the pairs.
func (m *movedRows) scanPaired(r *Core, relation *core.RelationSchema, rows backend.Rows) error {
	i := slices.IndexFunc(m.paired, func(p *pairedOwners) bool {
		same := p.relation == relation
		return same
	})
	if i < 0 {
		i = len(m.paired)
		m.paired = append(m.paired, newPairedOwners(r, relation))
	}
	n, err := m.paired[i].scan(rows)
	m.pairs += n
	return err
}

// mark sets marked at each of owners whose pairs moved.
func (m *movedRows) mark(owners []core.Key, marked []bool, compare func(table string) backend.CompareTexts) error {
	for _, p := range m.paired {
		err := p.mark(owners, marked, compare)
		if err != nil {
			return err
		}
	}
	return nil
}

// scanReread keeps rows, about most of them, rows of r's read again.
func (m *movedRows) scanReread(r *Core, rows backend.Rows, most int) error {
	items, err := r.scanRowsOver(rows, nil, most)
	held := m.reread.Len()
	if held == 0 {
		m.reread = items
		return err
	}
	m.reread.pushAll(items)
	return err
}

// settle replaces each row of sides, r's, with the last read again of its key.
func (m *movedRows) settle(r *Core, sides ...RowSlice) error {
	held := m.reread.Len()
	if held == 0 {
		return nil
	}
	last := make(map[string]int, held)
	for i := range held {
		id, err := r.rowKey(m.reread.at(i))
		if err != nil {
			return err
		}
		last[id] = i
	}
	for _, side := range sides {
		for i := range side.Len() {
			row := side.at(i)
			id, err := r.rowKey(row)
			if err != nil {
				return err
			}
			at, ok := last[id]
			if ok {
				row.Set(m.reread.at(at))
			}
		}
	}
	return nil
}
