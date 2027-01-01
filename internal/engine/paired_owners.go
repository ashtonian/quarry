package engine

import (
	"fmt"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
)

// pairedOwners are the owners of the pairs an update removed or wrote of one
// relation, each once for each text a pair names it by.
type pairedOwners struct {
	r        *Core
	relation *core.RelationSchema
	// keys are the owners' keys as the pair table holds them, and seen their
	// identities (keyColumns.identity).
	keys []Key
	seen map[string]bool
}

func newPairedOwners(r *Core, relation *core.RelationSchema) *pairedOwners {
	p := &pairedOwners{r: r, relation: relation, seen: map[string]bool{}}
	return p
}

// scan reads rows, each the source columns of a pair, as the key columns they
// hold the values of, and returns how many there are. It keeps each owner
// once, however many pairs name it.
func (p *pairedOwners) scan(rows backend.Rows) (int64, error) {
	var (
		n    int64
		scan *RowScan
		kc   = p.r.keyColumns()
	)
	row := newRowSlice(p.r.rowsType, 1, 1).at(0)
	key := make(Key, len(p.r.PK))
	for rows.Next() {
		if scan == nil {
			rules, err := p.r.rulesFor(p.r.PK, rows.Documents(p.r.textDocuments))
			if err != nil {
				return n, err
			}
			scan = NewRowScan(rules)
		}
		row.SetZero()
		err := scan.Row(row, rows.Scan)
		if err != nil {
			return n, err
		}
		n++
		_, err = p.r.storedKeyInto(key, row)
		if err != nil {
			return n, err
		}
		id, err := kc.identity(key)
		if err != nil {
			err = fmt.Errorf("quarry: %s: the owner of a pair of %s: %w", p.r.Table, p.relation.JoinTable, err)
			return n, err
		}
		if p.seen[id] {
			continue
		}
		p.seen[id] = true
		owner := slices.Clone(key)
		p.keys = append(p.keys, owner)
	}
	err := rows.Err()
	return n, err
}

// mark sets marked at each of owners, the keys of the rows the statements
// changed the pairs of, that a pair names. The database selected the pairs by
// the pair table's comparison, which may hold two texts equal, so where a pair
// names no owner by its own text, mark asks compare which owners it does.
func (p *pairedOwners) mark(owners []core.Key, marked []bool, compare func(table string) backend.CompareTexts) error {
	kc := p.r.keyColumns()
	named := make(map[string]bool, len(owners))
	for i, owner := range owners {
		id, err := kc.normalizedIdentity(owner)
		if err != nil {
			return err
		}
		if p.seen[id] {
			marked[i], named[id] = true, true
		}
	}
	if len(named) == len(p.seen) {
		return nil
	}
	var strays []Key
	for _, key := range p.keys {
		id, err := kc.identity(key)
		if err != nil {
			return err
		}
		if !named[id] {
			strays = append(strays, key)
		}
	}
	err := p.markCompared(owners, strays, marked, compare)
	return err
}

// markCompared is mark of strays, the keys of pairs that spell an owner's key
// otherwise than its row does, as the pair table's source columns compare the
// texts. A stray that is no owner's is an error.
func (p *pairedOwners) markCompared(owners, strays []Key, marked []bool, compare func(table string) backend.CompareTexts) error {
	kc := p.r.keyColumns()
	texts := make([][]columnText, 0, len(owners)+len(strays))
	for _, key := range slices.Concat(owners, strays) {
		keyTexts, err := kc.texts(key)
		if err != nil {
			return err
		}
		texts = append(texts, keyTexts)
	}
	pairs := p.relation
	compared, err := compareTextsOf(pairs.SourceColumns, func(i int) bool {
		text := kc.types[i].Type == core.FieldTypeString
		return text
	}, texts, compare(pairs.JoinTable))
	if err != nil {
		return err
	}
	stray := make(map[string]bool, len(strays))
	for _, keyTexts := range texts[len(owners):] {
		stray[compared.identity(keyTexts)] = false
	}
	for i, keyTexts := range texts[:len(owners)] {
		id := compared.identity(keyTexts)
		_, named := stray[id]
		if named {
			marked[i], stray[id] = true, true
		}
	}
	for i, keyTexts := range texts[len(owners):] {
		id := compared.identity(keyTexts)
		if !stray[id] {
			err = fmt.Errorf("quarry: %s: a pair of %s names the owner %v, which is none of the rows updated", p.r.Table, pairs.JoinTable, strays[i])
			return err
		}
	}
	return nil
}
