package filtersql

import (
	"fmt"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/filterkit"
)

// buildKeySet compiles a filter.OpKeyIn node: the row value of its columns
// IN the set, bound as one parameter whatever its length (Dialect.KeyIn).
func (b *SQLBuilder) buildKeySet(s *buildState, node *filter.FilterNode) (string, error) {
	ks := node.Keys
	err := filterkit.CheckKeySet(ks)
	if err != nil {
		return "", err
	}
	columns := make([]string, len(ks.Fields))
	types := make([]core.TypeInfo, len(ks.Fields))
	for i, f := range ks.Fields {
		if b.exprs.computes(f) {
			err = fmt.Errorf("%w: key set column %s is computed", filter.ErrPolicyInvalid, f.ExternalName)
			return "", err
		}
		columns[i], types[i] = f.Column, core.TypeInfo{Type: f.DataType, NumberKind: f.NumberKind}
	}
	keySet, err := b.dialect.KeyIn(ks.Table, ks.Fields[0].Table, columns, types, ks.Keys, true, s.binder(b.dialect))
	return keySet, err
}

// keyText is the compact JSON array of the expressions' texts, the text
// corevalue.KeyText gives a key of several columns.
func (d PostgresDialect) keyText(exprs []string) string {
	keyText := pgKeyText(d, exprs)
	return keyText
}

func pgKeyText(d postgresFamily, exprs []string) string {
	texts := make([]string, len(exprs))
	for i, e := range exprs {
		texts[i] = d.textKey(e)
	}
	keyText := "array_to_json(ARRAY[" + strings.Join(texts, ", ") + "])::text"
	return keyText
}

// keyText is the compact JSON array of the expressions' texts, the text
// corevalue.KeyText gives a key of several columns.
func (d SQLiteDialect) keyText(exprs []string) string {
	texts := make([]string, len(exprs))
	for i, e := range exprs {
		texts[i] = d.textKey(e)
	}
	keyText := "json_array(" + strings.Join(texts, ", ") + ")"
	return keyText
}
