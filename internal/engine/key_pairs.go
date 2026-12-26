package engine

import (
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/dialect"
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
	// folded is, by key column, the text that stands for each text the
	// database was asked of: the first of those it holds equal. It is nil
	// until it was asked, and for a column it was not asked of.
	folded []map[string]string
}

func (r *Core) newKeyPairs(target keyTarget) *keyPairs {
	if len(target.Keys) == 0 {
		return nil
	}
	pairs := &keyPairs{r: r, kc: r.keyColumns(), target: target}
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

// pair gives each of the target's keys its row of rows, the keys of the rows
// the request reached. When a key has no row under its own text and a key
// column may hold two texts equal (loose), it asks same, once, which of the
// texts are.
func (p *keyPairs) pair(rows []Key, same backend.SameTexts) (keyMatch, error) {
	m, err := p.match(rows)
	if err != nil {
		return keyMatch{}, err
	}
	missing := m.missing()
	if p.folded != nil || len(missing) == 0 {
		return m, nil
	}
	err = p.ask(rows, same)
	if err != nil || p.folded == nil {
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
		if p.folded != nil {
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

// id is key's identity (keyColumns.identity), each text the database was
// asked of read as the one that stands for it.
func (p *keyPairs) id(key Key) (string, error) {
	if p.folded == nil {
		id, err := p.kc.identity(key)
		return id, err
	}
	normalized, err := p.kc.normalize(key)
	if err != nil {
		return "", err
	}
	folded := slices.Clone(normalized)
	for i, texts := range p.folded {
		if texts == nil {
			continue
		}
		var text string
		text, err = corevalue.CanonicalText(p.kc.types[i], normalized[i])
		if err != nil {
			return "", err
		}
		standing, asked := texts[text]
		if asked {
			folded[i] = standing
		}
	}
	id, err := p.kc.normalizedIdentity(folded)
	return id, err
}

// ask asks same which of the texts of the target's keys and of rows the
// database holds equal, in each key column that may hold two equal.
func (p *keyPairs) ask(rows []Key, same backend.SameTexts) error {
	named := slices.Concat(p.target.Keys, rows)
	for column := range p.r.PK {
		if !p.r.loose(column) {
			continue
		}
		var texts []string
		stands := map[string]string{}
		for _, key := range named {
			normalized, err := p.kc.normalize(key)
			if err != nil {
				return err
			}
			text, err := corevalue.CanonicalText(p.kc.types[column], normalized[column])
			if err != nil {
				return err
			}
			_, seen := stands[text]
			if !seen {
				stands[text] = text
				texts = append(texts, text)
			}
		}
		if len(texts) == 1 {
			continue
		}
		first, err := same(column, texts)
		if err != nil {
			return err
		}
		for i, text := range texts {
			stands[text] = texts[first[i]]
		}
		if p.folded == nil {
			p.folded = make([]map[string]string, len(p.r.PK))
		}
		p.folded[column] = stands
	}
	return nil
}

// loose reports whether key column i may hold two different texts equal: a
// text column the catalog does not say compares byte for byte
// (core.CatalogColumn.Bytewise). A value of any other type is compared by
// its canonical text (keyColumns.identity).
func (r *Core) loose(i int) bool {
	kc := r.keyColumns()
	if kc.types[i].Type != core.FieldTypeString {
		return false
	}
	name := kc.names[i]
	kind := dialect.KindOf(r.dialect)
	if kind == dialect.KindSQLite {
		// SQLite's catalog is read by folded name (backend.CatalogRead.FoldName).
		name = dialect.SQLite{}.FoldIdent(name)
	}
	column := r.catalogColumns()[name]
	loose := !column.Bytewise
	return loose
}
