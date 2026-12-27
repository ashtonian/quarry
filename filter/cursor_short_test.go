//go:build unit

package filter_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

type longRow struct {
	id   string
	name any
}

func longRowValue(row longRow, column string) (any, error) {
	if column == "id" {
		return row.id, nil
	}
	return row.name, nil
}

// longPlan orders by name, then id, on a list that reads a row back by id.
func longPlan(direction filter.SortDirection) filter.CursorPlan {
	plan := filter.CursorPlan{
		Keys: []filter.CursorKey{
			{Name: "title", Column: "name", DataType: core.FieldTypeString, Direction: direction, Nullable: true},
			{Name: "id", Column: "id", DataType: core.FieldTypeString, Direction: direction},
		},
		ReadBack: []string{"id"},
	}
	return plan
}

// shortToken is the token of a page of plan that ends on a row of name.
func shortToken(t *testing.T, plan filter.CursorPlan, name string) *filter.PageToken {
	t.Helper()
	page, err := filter.NewPage([]longRow{{"k1", name}, {"k2", name}}, 1, plan, longRowValue)
	require.NoError(t, err)
	require.LessOrEqual(t, len(page.PageInfo.EndCursor), 4096)
	token, err := filter.DecodeCursor(string(page.PageInfo.EndCursor))
	require.NoError(t, err)
	return token
}

func TestCursorPlan_CarriesALongValueShort(t *testing.T) {
	plan := longPlan(filter.SortAsc)
	long := strings.Repeat("a", 1<<20)
	token := shortToken(t, plan, long)
	require.True(t, token.Short())
	require.NoError(t, plan.Validate(token))
	assert.Equal(t, "k1", token.Fields[1].Value)

	err := filter.ValidateCursor(token, plan.Keys)
	require.ErrorIs(t, err, quarryerr.CodeInvalidCursor, "a list that reads no row back takes no short value")
	unread := plan
	unread.ReadBack = nil
	_, err = filter.NewPage([]longRow{{"k1", long}, {"k2", long}}, 1, unread, longRowValue)
	require.ErrorIs(t, err, quarryerr.CodeCursorTooLarge)

	encoded, err := filter.EncodeCursor(token)
	require.NoError(t, err)
	again, err := filter.DecodeCursor(encoded)
	require.NoError(t, err)
	assert.Equal(t, token, again)
}

func TestCursorPlan_CarriesAValueThatFitsWhole(t *testing.T) {
	token := shortToken(t, longPlan(filter.SortAsc), strings.Repeat("a", 2000))
	assert.False(t, token.Short())
	assert.False(t, (*filter.PageToken)(nil).Short())
}

func TestCursorPlan_RefusesAKeyTooLong(t *testing.T) {
	long := strings.Repeat("k", 3100)
	_, err := filter.NewPage([]longRow{{long, "x"}, {"z", "x"}}, 1, longPlan(filter.SortAsc), longRowValue)
	require.ErrorIs(t, err, quarryerr.CodeCursorTooLarge)
	assert.ErrorContains(t, err, "the key (id) of the row at this page boundary makes its cursor")
}

// The lists guide's bound on a text key, beside as many long values as a
// sort takes by default.
func TestCursorPlan_CarriesAKeyOfTheDocumentedLength(t *testing.T) {
	plan := longPlan(filter.SortAsc)
	key := plan.Keys[1]
	plan.Keys = []filter.CursorKey{plan.Keys[0], plan.Keys[0], plan.Keys[0], key}
	long := strings.Repeat("a", 1<<20)
	rows := []longRow{{strings.Repeat("k", 2000), long}, {"z", long}}
	page, err := filter.NewPage(rows, 1, plan, longRowValue)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(page.PageInfo.EndCursor), 4096)
}

// A short value is refused where no cursor of the plan carries one: for the
// key, and for a type whose values are never long.
func TestCursorPlan_RefusesAShortValueOutOfPlace(t *testing.T) {
	plan := longPlan(filter.SortAsc)
	short := shortToken(t, plan, strings.Repeat("a", 4000)).Fields[0].Value
	for name, dataType := range map[string]core.FieldType{"key": core.FieldTypeString, "int": core.FieldTypeInt, "uuid": core.FieldTypeUUID} {
		t.Run(name, func(t *testing.T) {
			held := longPlan(filter.SortAsc)
			held.Keys[0].DataType = dataType
			token := &filter.PageToken{Fields: []filter.CursorField{
				{Name: "title", Value: short, Direction: filter.SortAsc},
				{Name: "id", Value: "k1", Direction: filter.SortAsc},
			}}
			if name == "key" {
				token.Fields[0].Value, token.Fields[1].Value = "x", short
			}
			err := held.Validate(token)
			require.ErrorIs(t, err, quarryerr.CodeInvalidCursor)
		})
	}
}

func TestCursorPlan_Resume(t *testing.T) {
	const kept = 128
	pad := func(end string) string {
		text := strings.Repeat("a", kept-len(end)) + end
		return text
	}
	tail := strings.Repeat("z", 4000)
	for _, tt := range []struct {
		name      string
		direction filter.SortDirection
		reverse   bool
		start     string
		want      any
	}{
		{"ascending", filter.SortAsc, false, pad("b"), pad("b")},
		{"ascending, backwards", filter.SortAsc, true, pad("b"), pad("c")},
		{"descending", filter.SortDesc, false, pad("b"), pad("c")},
		{"descending, backwards", filter.SortDesc, true, pad("b"), pad("b")},
		{"a character the cut falls in", filter.SortAsc, false, strings.Repeat("a", kept-1) + "é", strings.Repeat("a", kept-1)},
		{"the last character before the surrogates", filter.SortDesc, false, pad("\uD7FF"), pad("\uE000")},
		{"the last character there is", filter.SortDesc, false, pad("b\U0010FFFF"), strings.Repeat("a", kept-5) + "c"},
		{"nothing but the last character", filter.SortDesc, false, strings.Repeat("\U0010FFFF", kept/4), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			plan := longPlan(tt.direction)
			name := tt.start + tail
			token := shortToken(t, plan, name)
			token.Reverse = tt.reverse
			row := func(name any) *filter.PageToken {
				row, err := plan.Token(tt.reverse, func(column string) (any, error) {
					value, err := longRowValue(longRow{"k1", name}, column)
					return value, err
				})
				require.NoError(t, err)
				return row
			}
			held := plan.Resume(token, row(name))
			assert.Equal(t, row(name), held)

			for change, now := range map[string]*filter.PageToken{"gone": nil, "changed": row(name + "z"), "null": row(nil)} {
				moved := plan.Resume(token, now)
				if tt.want == nil {
					assert.Nil(t, moved, change)
					continue
				}
				require.NotNil(t, moved, change)
				assert.Equal(t, tt.want, moved.Fields[0].Value, change)
				assert.Equal(t, tt.reverse, moved.Reverse, change)
				assert.NoError(t, filter.ValidateCursor(moved, plan.Keys), change)
			}
		})
	}
}

// A row that keeps one long value of two places the page by it, whatever the
// type of the one it keeps.
func TestCursorPlan_ResumeFromTheFirstValueARowLost(t *testing.T) {
	plan := filter.CursorPlan{
		Keys: []filter.CursorKey{
			{Name: "ratio", Column: "ratio", DataType: core.FieldTypeDecimal, Direction: filter.SortAsc},
			{Name: "title", Column: "name", DataType: core.FieldTypeString, Direction: filter.SortAsc},
			{Name: "id", Column: "id", DataType: core.FieldTypeString, Direction: filter.SortAsc},
		},
		ReadBack: []string{"id"},
	}
	number := strings.Repeat("7", 900)
	name := strings.Repeat("a", 3000)
	position := func(number, name string) *filter.PageToken {
		token, err := plan.Token(false, func(column string) (any, error) {
			value := map[string]any{"ratio": number, "name": name, "id": "k1"}[column]
			return value, nil
		})
		require.NoError(t, err)
		return token
	}
	page, err := filter.NewPage([]string{number, number}, 1, plan, func(row, column string) (any, error) {
		value := map[string]any{"ratio": row, "name": name, "id": "k1"}[column]
		return value, nil
	})
	require.NoError(t, err)
	token, err := filter.DecodeCursor(string(page.PageInfo.EndCursor))
	require.NoError(t, err)

	renamed := plan.Resume(token, position(number, name+"z"))
	require.NotNil(t, renamed)
	assert.Equal(t, number, renamed.Fields[0].Value)
	assert.Equal(t, name[:128], renamed.Fields[1].Value)
	recounted := plan.Resume(token, position(number+"7", name))
	assert.Nil(t, recounted, "a number's start places nothing")
}
