package filtersql

import (
	"strconv"
	"strings"
)

// HandedKeys hands the keys of the rows one statement of a transaction returned to
// the statements after it, on the server: the first leaves them in settings that
// last as long as the transaction (Hand), and a later one reads them there
// (Condition). So the later statements need not wait for the application to read
// the keys and send them back, and can be sent with the first.
//
// A condition the application would have checked between the two is the first
// statement's to hold: it hands on no key where the later statements may write no
// row (Hand's max, Withhold).
type HandedKeys struct {
	d   postgresFamily
	key []string
	// types are the key columns', which the handed texts are read as.
	types []string
}

// handedName names a statement's rows while it hands their keys on, and the keys
// while a later one reads them.
const handedName = ComputedColumnPrefix + "handed"

// NewHandedKeys are the handed keys of table's rows, by its columns key. It reports
// false where they cannot be handed on: in a dialect that is not PostgreSQL's or
// CockroachDB's, or for a column whose type its catalog does not say whole
// (collates).
func NewHandedKeys(dialect Dialect, table string, key []string) (*HandedKeys, bool) {
	d, ok := dialect.(postgresFamily)
	if !ok {
		return nil, false
	}
	k := &HandedKeys{d: d, key: key, types: make([]string, len(key))}
	for i, c := range key {
		declared, err := d.catalogColumn(table, c)
		if err != nil || declared.Base == "" || collates(d, declared) {
			return nil, false
		}
		k.types[i] = handedType(d, declared.Base)
	}
	return k, true
}

// handedType is base, a column's type as the catalog names it, as the texts of its
// values are read: whole, and on PostgreSQL as a char(n), whose index a text
// would not use.
func handedType(d postgresFamily, base string) string {
	_, postgres := d.(postgresDialect)
	if postgres && base == "character" {
		return "bpchar"
	}
	whole := castable(base)
	return whole
}

// setting names the setting that holds the i'th key column of the handed rows, an
// array's text.
func (k *HandedKeys) setting(i int) string {
	setting := "'quarry.keys_" + strconv.Itoa(i+1) + "'"
	return setting
}

// Hand is query, a statement that returns columns, the key's among them, handing
// on the keys of the rows it returns in place of any handed before: none of more than
// max rows, where max is not 0. Its rows and its parameters are query's.
func (k *HandedKeys) Hand(query string, columns []string, max int) string {
	handed := make([]string, len(k.key))
	for i, c := range k.key {
		// An array of text, as CockroachDB aggregates no citext.
		array := "array_agg(" + qualified(k.d, handedName, c) + "::text)::text"
		if max > 0 {
			array = "CASE WHEN count(*) <= " + strconv.Itoa(max) + " THEN " + array + " END"
		}
		handed[i] = "set_config(" + k.setting(i) + ", COALESCE(" + array + ", '{}'), true)"
	}
	handing := k.over(query, columns, "(SELECT "+strings.Join(handed, " || ")+" FROM "+k.d.QuoteIdent(handedName)+")")
	return handing
}

// Withhold is query, a statement that returns columns, taking the handed keys back
// once it returns a row, so that the statements after it reach none.
func (k *HandedKeys) Withhold(query string, columns []string) string {
	withheld := make([]string, len(k.key))
	for i := range k.key {
		withheld[i] = "set_config(" + k.setting(i) + ", '{}', true)"
	}
	withholding := k.over(query, columns, strings.Join(withheld, " || "))
	return withholding
}

// over is query, a statement that returns columns, whose rows are read where
// sets, which sets the handed keys, has run.
func (k *HandedKeys) over(query string, columns []string, sets string) string {
	quoted := make([]string, len(columns))
	for i, c := range columns {
		quoted[i] = k.d.QuoteIdent(c)
	}
	selected := strings.Join(quoted, ", ")
	name := k.d.QuoteIdent(handedName)
	over := "WITH " + name + "(" + selected + ") AS MATERIALIZED (" + query + ") SELECT " + selected + " FROM " + name + " WHERE " + sets + " IS NOT NULL"
	return over
}

// Condition is that a row of table, as the statement names it, holds one of the
// handed keys: false of every row where none is handed.
func (k *HandedKeys) Condition(table string) string {
	arrays, columns, names := make([]string, len(k.key)), make([]string, len(k.key)), make([]string, len(k.key))
	for i, c := range k.key {
		arrays[i] = "current_setting(" + k.setting(i) + ", true)::" + k.types[i] + "[]"
		columns[i] = qualified(k.d, table, c)
		names[i] = k.d.QuoteIdent(c)
	}
	if len(k.key) == 1 {
		condition := columns[0] + " = ANY (" + arrays[0] + ")"
		return condition
	}
	condition := "(" + strings.Join(columns, ", ") + ") IN (SELECT * FROM unnest(" + strings.Join(arrays, ", ") + ") AS " +
		k.d.QuoteIdent(handedName) + "(" + strings.Join(names, ", ") + "))"
	return condition
}
