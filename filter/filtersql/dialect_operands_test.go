//go:build unit

package filtersql_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/sqlwrite"
)

// topLevelOr reports whether sql has an OR outside every parenthesis and
// quoted literal or identifier: an OR that an AND beside it would split.
func topLevelOr(sql string) bool {
	depth := 0
	var quote byte
	for i := 0; i < len(sql); i++ {
		c := sql[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case depth == 0 && i+4 <= len(sql) && sql[i:i+4] == " OR ":
			return true
		}
	}
	return false
}

// A changed condition is one operand, whatever the dialect and the type:
// ANDed with a tenant predicate it cannot widen the statement past the
// tenant.
func TestChangedCondition_IsOneOperandUnderAnd(t *testing.T) {
	types := []core.TypeInfo{
		{Type: core.FieldTypeString},
		{Type: core.FieldTypeInt},
		{Type: core.FieldTypeFloat},
		{Type: core.FieldTypeBool},
		{Type: core.FieldTypeDecimal},
		{Type: core.FieldTypeUUID},
		{Type: core.FieldTypeTimestamp},
		{Type: core.FieldTypeInterval},
		{Type: core.FieldTypeMACAddr},
		{Type: core.FieldTypeJSON},
		{Type: core.FieldTypeObject, Valuer: true},
		{Type: core.FieldTypeArray, Elem: core.FieldTypeString},
		{Type: core.FieldTypeArray, Elem: core.FieldTypeMACAddr},
		{},
	}
	for _, d := range []sqlwrite.Dialect{writing(t, filtersql.Postgres(filtersql.PostgresConfig{})), writing(t, filtersql.Cockroach(filtersql.CockroachConfig{})), writing(t, filtersql.SQLite())} {
		for _, typ := range types {
			t.Run(d.Name()+" "+string(typ.Type)+" "+string(typ.Elem), func(t *testing.T) {
				changed, err := d.ChangedCondition(`"name"`, d.Placeholder(2), typ)
				require.NoError(t, err)
				where := `"tenant_id" = ` + d.Placeholder(1) + " AND " + changed
				assert.False(t, topLevelOr(where), where)
			})
		}
		t.Run(d.Name()+" document members", func(t *testing.T) {
			changed, err := d.ChangedDocumentCondition(`"doc"`, d.Placeholder(2))
			require.NoError(t, err)
			where := `"tenant_id" = ` + d.Placeholder(1) + " AND " + changed
			assert.False(t, topLevelOr(where), where)
		})
	}
}

// A decimal operand no constructor built — the zero value, a member with
// no path, an empty column or placeholder — is ErrDecimalOperandInvalid
// from every dialect, never a panic; a built one renders.
func TestDecimalOperand_UnbuiltIsAnError(t *testing.T) {
	for _, d := range []filtersql.Dialect{filtersql.Postgres(filtersql.PostgresConfig{}), filtersql.Cockroach(filtersql.CockroachConfig{}), filtersql.SQLite()} {
		for _, tt := range []struct {
			name    string
			operand filtersql.DecimalOperand
		}{
			{"the zero value", filtersql.DecimalOperand{}},
			{"a member with no path", filtersql.DecimalMember(nil)},
			{"an empty column", filtersql.DecimalColumn("")},
			{"an empty placeholder", filtersql.DecimalParam("")},
		} {
			t.Run(d.Name()+" "+tt.name, func(t *testing.T) {
				_, err := d.DecimalValue(tt.operand)
				require.ErrorIs(t, err, filtersql.ErrDecimalOperandInvalid)
				_, err = d.DecimalOrder(tt.operand)
				require.ErrorIs(t, err, filtersql.ErrDecimalOperandInvalid)
			})
		}
		t.Run(d.Name()+" built", func(t *testing.T) {
			path := &filter.JSONPath{Column: "attrs", Segments: []string{"amount"}, Storage: filter.StorageText}
			for _, operand := range []filtersql.DecimalOperand{filtersql.DecimalColumn(`"amount"`), filtersql.DecimalMember(path), filtersql.DecimalParam(d.Placeholder(1))} {
				value, err := d.DecimalValue(operand)
				require.NoError(t, err)
				assert.NotEmpty(t, value)
				order, err := d.DecimalOrder(operand)
				require.NoError(t, err)
				assert.NotEmpty(t, order)
			}
		})
	}
}
