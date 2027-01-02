package filtersql

import (
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/filter"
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
//
// A transaction holds several sets of keys at once, each by its name (Named).
type HandedKeys struct {
	d     postgresFamily
	table string
	key   []string
	name  string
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
	k := &HandedKeys{d: d, table: table, key: key, name: "keys", types: make([]string, len(key))}
	for i, c := range key {
		declared, err := d.catalogColumn(table, c)
		if err != nil || declared.Base == "" || collates(d, declared) {
			return nil, false
		}
		k.types[i] = handedType(d, declared.Base)
	}
	return k, true
}

// Named is the set of keys called name, a lower-case word, apart from k's.
func (k *HandedKeys) Named(name string) *HandedKeys {
	named := new(*k)
	named.name = name
	return named
}

// StoresAsSent reports whether each of table's columns holds a value as the
// statement that writes it gives it, by the type dialect's catalog declares it of:
// not where the column rounds, pads or cuts one, and not where the catalog does
// not say. A key of such columns is known before its row is written.
func StoresAsSent(dialect Dialect, table string, columns []string) bool {
	d, ok := dialect.(postgresFamily)
	if !ok {
		return false
	}
	for _, c := range columns {
		declared, err := d.catalogColumn(table, c)
		if err != nil {
			return false
		}
		switch declared.Base {
		case "uuid", "text", "citext", "smallint", "integer", "bigint", "boolean":
		case "character varying":
			cuts := strings.Contains(declared.Type, "(") || declared.Domain
			if cuts {
				return false
			}
		default:
			return false
		}
	}
	return true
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
	setting := "'quarry." + k.name + "_" + strconv.Itoa(i+1) + "'"
	return setting
}

// Hand is query, a statement that returns columns, the key's among them, handing
// on the keys of the rows it returns in place of any handed before: none of more than
// max rows, where max is not 0. It leaves each of empties without a key. Its rows
// and its parameters are query's.
func (k *HandedKeys) Hand(query string, columns []string, max int, empties ...*HandedKeys) string {
	sets := make([]string, len(k.key), len(k.key)*(1+len(empties)))
	for i, c := range k.key {
		// An array of text, as CockroachDB aggregates no citext.
		array := "array_agg(" + qualified(k.d, handedName, c) + "::text)::text"
		if max > 0 {
			array = "CASE WHEN count(*) <= " + strconv.Itoa(max) + " THEN " + array + " END"
		}
		sets[i] = "set_config(" + k.setting(i) + ", COALESCE(" + array + ", '{}'), true)"
	}
	for _, empty := range empties {
		sets = append(sets, empty.emptied()...)
	}
	handing := k.over(query, columns, "(SELECT "+strings.Join(sets, " || ")+" FROM "+k.d.QuoteIdent(handedName)+")")
	return handing
}

// Gather is query, a statement that returns columns, the key's among them, adding
// the keys of the rows it returns to those handed.
func (k *HandedKeys) Gather(query string, columns []string) string {
	sets := make([]string, len(k.key))
	for i, c := range k.key {
		gathered := "COALESCE(array_agg(" + qualified(k.d, handedName, c) + "::text), '{}')"
		sets[i] = "set_config(" + k.setting(i) + ", (current_setting(" + k.setting(i) + ", true)::text[] || " + gathered + ")::text, true)"
	}
	gathering := k.over(query, columns, "(SELECT "+strings.Join(sets, " || ")+" FROM "+k.d.QuoteIdent(handedName)+")")
	return gathering
}

// Withhold is query, a statement that returns columns, taking the handed keys back
// once it returns a row, so that the statements after it reach none.
func (k *HandedKeys) Withhold(query string, columns []string) string {
	withholding := k.over(query, columns, strings.Join(k.emptied(), " || "))
	return withholding
}

// emptied are the calls that leave no key handed.
func (k *HandedKeys) emptied() []string {
	emptied := make([]string, len(k.key))
	for i := range k.key {
		emptied[i] = "set_config(" + k.setting(i) + ", '{}', true)"
	}
	return emptied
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

// array is the i'th key column of the handed rows, as an array of its type.
func (k *HandedKeys) array(i int) string {
	array := "current_setting(" + k.setting(i) + ", true)::" + k.types[i] + "[]"
	return array
}

// OwnersOf is a query of the handed keys as the owners of field's relation, each
// of the type its pairs are compared with. It binds nothing. It reports false where
// the pair table's columns are of other types than the key's, which it could not
// compare as bound keys are (OwnedByPage).
//
// With positions a column leads them, a key's 0-based place among those handed:
// in the order of the rows the statement returned.
func (k *HandedKeys) OwnersOf(field *filter.FieldSchema, positions bool) (string, bool) {
	if field == nil || field.Relation == nil || len(k.key) != len(field.Relation.SourceColumns) {
		return "", false
	}
	casts, ok := ownerCasts(k.d, k.table, k.key, field.Relation)
	if !ok {
		return "", false
	}
	position := k.d.QuoteIdent(handedName + "_at")
	var selected, arrays, names []string
	if positions {
		selected = append(selected, position+" - 1")
	}
	for i, c := range k.key {
		name := k.d.QuoteIdent(c)
		owner := name
		if casts[i] != "" {
			owner += "::" + casts[i]
		}
		selected, arrays, names = append(selected, owner), append(arrays, k.array(i)), append(names, name)
	}
	from := " FROM unnest(" + strings.Join(arrays, ", ") + ")"
	if positions {
		from += " WITH ORDINALITY"
		names = append(names, position)
	}
	owners := "SELECT " + strings.Join(selected, ", ") + from + " AS " + k.d.QuoteIdent(handedName) + "(" + strings.Join(names, ", ") + ")"
	return owners, true
}

// Condition is that a row of table, as the statement names it, holds one of the
// handed keys: false of every row where none is handed.
func (k *HandedKeys) Condition(table string) string {
	arrays, columns, names := make([]string, len(k.key)), make([]string, len(k.key)), make([]string, len(k.key))
	for i, c := range k.key {
		arrays[i] = k.array(i)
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
