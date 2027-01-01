package engine

import (
	"cmp"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/dialect"
)

// columnText is what a row holds in a column, as two rows are compared by it: a
// value's canonical text, or NULL, which is equal to NULL alone.
type columnText struct {
	text string
	null bool
}

// comparedTexts is how the database compares the texts some rows hold in some
// columns. Go cannot reproduce it: a column may hold two texts equal ("abc"
// and "ABC" under NOCASE), and sorts them by its collation. A nil one compares
// every text byte for byte.
type comparedTexts struct {
	// ranks are, by column, the rank the database gave each text
	// (backend.CompareTexts); nil for a column it was not asked of.
	ranks []map[string]int
}

// compareTexts asks compare of the texts rows hold in columns, each row's
// canonical texts in the columns' order: once for each column that may hold two
// texts equal (loose), where the rows hold two. It is nil when no column is
// asked of.
func (r *Core) compareTexts(columns []string, rows [][]columnText, compare backend.CompareTexts) (*comparedTexts, error) {
	compared, err := compareTextsOf(columns, func(i int) bool {
		loose := r.loose(columns[i])
		return loose
	}, rows, compare)
	return compared, err
}

// compareTextsOf is compareTexts of columns of any one table, loose reporting
// which of them, by position, may hold two texts equal.
func compareTextsOf(columns []string, loose func(i int) bool, rows [][]columnText, compare backend.CompareTexts) (*comparedTexts, error) {
	var compared *comparedTexts
	for i, column := range columns {
		if !loose(i) {
			continue
		}
		ranks := map[string]int{}
		var texts []string
		for _, row := range rows {
			held := row[i]
			_, seen := ranks[held.text]
			if held.null || seen {
				continue
			}
			ranks[held.text] = 0
			texts = append(texts, held.text)
		}
		if len(texts) < 2 {
			continue
		}
		answer, err := compare(column, texts)
		if err != nil {
			return nil, err
		}
		for j, text := range texts {
			ranks[text] = answer[j]
		}
		if compared == nil {
			compared = &comparedTexts{ranks: make([]map[string]int, len(columns))}
		}
		compared.ranks[i] = ranks
	}
	return compared, nil
}

// rank is the rank of held in column i, false where the database was not asked
// of it.
func (c *comparedTexts) rank(i int, held columnText) (int, bool) {
	if c == nil || held.null {
		return 0, false
	}
	rank, asked := c.ranks[i][held.text]
	return rank, asked
}

// identity is row, its texts in the columns' order, as a map key: equal for two
// rows the database holds equal.
func (c *comparedTexts) identity(row []columnText) string {
	var id strings.Builder
	for i, held := range row {
		part := "=" + held.text
		rank, asked := c.rank(i, held)
		switch {
		case held.null:
			part = "NULL"
		case asked:
			part = "#" + strconv.Itoa(rank)
		}
		// The length keeps two rows apart whatever their texts hold.
		id.WriteString(strconv.Itoa(len(part)))
		id.WriteString(part)
	}
	identity := id.String()
	return identity
}

// compare orders two rows column by column, as the database sorts the texts it
// was asked of, and any other byte for byte, a NULL after every text.
func (c *comparedTexts) compare(a, b []columnText) int {
	for i := range a {
		order := compareColumnTexts(a[i], b[i])
		rankA, askedA := c.rank(i, a[i])
		rankB, askedB := c.rank(i, b[i])
		if askedA && askedB {
			order = cmp.Compare(rankA, rankB)
		}
		if order != 0 {
			return order
		}
	}
	return 0
}

// compareColumnTexts orders two texts byte for byte, a NULL after every text.
func compareColumnTexts(a, b columnText) int {
	if a.null == b.null {
		order := strings.Compare(a.text, b.text)
		return order
	}
	if a.null {
		return 1
	}
	return -1
}

// tellRows tells whose each of rows is, rows of one insert or read whose texts
// of target's columns are none a create row gives: the position, among open, of
// the create row the database holds equal to it by those columns, values being
// the create rows' values of them. The rows of one open position are its own,
// and nothing is asked. A row equal to none is an error, and one equal to two
// is E2097.
func (r *Core) tellRows(target conflictTarget, values []Key, open []int, rows []reflect.Value, compare backend.CompareTexts) ([]int, error) {
	told := make([]int, len(rows))
	if len(open) == 1 {
		for i := range told {
			told[i] = open[0]
		}
		return told, nil
	}
	texts := make([][]columnText, 0, len(open)+len(rows))
	for _, at := range open {
		given, err := r.targetTexts(target, values[at])
		if err != nil {
			return nil, err
		}
		texts = append(texts, given)
	}
	for _, row := range rows {
		stored, err := r.storedTargetTexts(target, row)
		if err != nil {
			return nil, err
		}
		texts = append(texts, stored)
	}
	compared, err := r.compareTexts(target.columns, texts, compare)
	if err != nil {
		return nil, err
	}
	asked := make(map[string][]int, len(open))
	for i, at := range open {
		id := compared.identity(texts[i])
		asked[id] = append(asked[id], at)
	}
	for i := range rows {
		id := compared.identity(texts[len(open)+i])
		at := asked[id]
		switch len(at) {
		case 0:
			err = fmt.Errorf("quarry: %s: the database returned a row whose %s no create row names", r.Table, strings.Join(target.columns, ", "))
			return nil, err
		case 1:
			told[i] = at[0]
		default:
			err = duplicateRows(at[0], at[1], "")
			return nil, err
		}
	}
	return told, nil
}

// loose reports whether column may hold two different texts equal: a text
// column the catalog does not say compares byte for byte
// (core.CatalogColumn.Bytewise). A value of any other type is compared by its
// canonical text.
func (r *Core) loose(column string) bool {
	info := r.storedTypeInfo(column)
	if info.Type != core.FieldTypeString {
		return false
	}
	name := column
	kind := dialect.KindOf(r.dialect)
	if kind == dialect.KindSQLite {
		// SQLite's catalog is read by folded name (backend.CatalogRead.FoldName).
		name = dialect.SQLite{}.FoldIdent(column)
	}
	catalogued := r.catalogColumns()[name]
	loose := !catalogued.Bytewise
	return loose
}
