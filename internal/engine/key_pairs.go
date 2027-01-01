package engine

import (
	"slices"

	"github.com/ashtonian/quarry/internal/backend"
)

// keyPairs pairs the rows a request reached with the keys it names them by.
// The database selected each row under its key column's comparison, which may
// hold two texts equal ("abc" and "ABC" under NOCASE), so a row and its key
// need not have one text: pair asks the database where the texts leave a key
// without a row. A nil keyPairs is a request's that names no key.
type keyPairs struct {
	r      *Core
	kc     keyColumns
	target keyTarget
	// compared is how the database compares the texts of the keys and the
	// rows, nil until it was asked.
	compared *comparedTexts
}

func (r *Core) newKeyPairs(target keyTarget) *keyPairs {
	if len(target.Keys) == 0 {
		return nil
	}
	pairs := &keyPairs{r: r, kc: r.keyColumns(), target: target}
	return pairs
}

// targetPairs are the pairs of a write of target, whose keys are keys: nil
// for a filter's, which names no key, and for a walk's group of one, whose
// keys no caller named.
func (r *Core) targetPairs(target Target, keys keyTarget) *keyPairs {
	if target.filter != nil {
		return nil
	}
	pairs := r.newKeyPairs(keys)
	return pairs
}

// keyMatch is what the rows of a request gave each of its keys
// (keyTarget.Keys, in order).
type keyMatch struct {
	// row is the position of the row each key selected, unmatched for a key
	// of no row.
	row []int
	// again marks a key the database holds equal to an earlier one: the two
	// are one key, spelled twice.
	again []bool
	// doubled is the first key two of the rows have, unmatched for none.
	doubled int
}

const unmatched = -1

// reached reports, for each key target's caller gave, whether it selected a
// row.
func (m keyMatch) reached(target keyTarget) []bool {
	reached := make([]bool, len(target.of))
	for given, i := range target.of {
		reached[given] = m.row[i] != unmatched
	}
	return reached
}

// missing are the target's keys that selected no row, by index, one key
// spelled twice once.
func (m keyMatch) missing() []int {
	var missing []int
	for i, at := range m.row {
		if at == unmatched && !m.again[i] {
			missing = append(missing, i)
		}
	}
	return missing
}

// missed are the keys of target that selected no row, as its caller gave
// them, each once.
func (m keyMatch) missed(target keyTarget) []Key {
	var missed []Key
	for _, i := range m.missing() {
		missed = append(missed, target.given[target.named[i]])
	}
	return missed
}

// pair gives each of the target's keys its row of rows, the keys of the rows
// the request reached. When a key has no row under its own text and a key
// column may hold two texts equal (Core.loose), it asks compare, once, which
// of the texts are.
func (p *keyPairs) pair(rows []Key, compare backend.CompareTexts) (keyMatch, error) {
	m, err := p.match(rows)
	if err != nil {
		return keyMatch{}, err
	}
	missing := m.missing()
	if p.compared != nil || len(missing) == 0 {
		return m, nil
	}
	err = p.ask(rows, compare)
	if err != nil || p.compared == nil {
		return m, err
	}
	m, err = p.match(rows)
	return m, err
}

// match pairs rows by what is known of the texts: each its own, until the
// database was asked.
func (p *keyPairs) match(rows []Key) (keyMatch, error) {
	keys := p.target.Keys
	m := keyMatch{row: make([]int, len(keys)), again: make([]bool, len(keys)), doubled: unmatched}
	if len(keys) == 1 {
		// Every row is the one key's, whatever its text.
		m.row[0] = unmatched
		if len(rows) > 0 {
			m.row[0] = 0
		}
		if len(rows) > 1 {
			m.doubled = 0
		}
		return m, nil
	}
	first := make(map[string]int, len(keys))
	firstOf := make([]int, len(keys))
	for i, key := range keys {
		m.row[i] = unmatched
		id := p.target.ids[i]
		if p.compared != nil {
			var err error
			id, err = p.id(key)
			if err != nil {
				return keyMatch{}, err
			}
		}
		earlier, again := first[id]
		if again {
			m.again[i], firstOf[i] = true, earlier
			continue
		}
		first[id], firstOf[i] = i, i
	}
	for at, key := range rows {
		id, err := p.id(key)
		if err != nil {
			return keyMatch{}, err
		}
		i, named := first[id]
		if !named {
			continue
		}
		if m.row[i] == unmatched {
			m.row[i] = at
			continue
		}
		if m.doubled == unmatched {
			m.doubled = i
		}
	}
	for i, earlier := range firstOf {
		m.row[i] = m.row[earlier]
	}
	return m, nil
}

// id is key's identity, as the database compares the keys' texts once it was
// asked, and by its own texts until then (keyColumns.identity).
func (p *keyPairs) id(key Key) (string, error) {
	if p.compared == nil {
		id, err := p.kc.identity(key)
		return id, err
	}
	texts, err := p.kc.texts(key)
	if err != nil {
		return "", err
	}
	id := p.compared.identity(texts)
	return id, nil
}

// ask asks compare how the database compares the texts of the target's keys
// and of rows.
func (p *keyPairs) ask(rows []Key, compare backend.CompareTexts) error {
	named := slices.Concat(p.target.Keys, rows)
	texts := make([][]columnText, len(named))
	for i, key := range named {
		var err error
		texts[i], err = p.kc.texts(key)
		if err != nil {
			return err
		}
	}
	var err error
	p.compared, err = p.r.compareTexts(p.kc.names, texts, compare)
	return err
}
