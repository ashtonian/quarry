//go:build unit

package read_test

import (
	"math"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

func offsetWidgets(t *testing.T, opts ...quarry.Option) *quarry.Resource[fixture.Widget] {
	t.Helper()
	r, err := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", opts...)
	require.NoError(t, err)
	return r
}

// A request names the rows it skips in every form, and the plan's page
// skips them after reading one row past the page.
func TestOffsetPaging_EveryParserReadsTheOffset(t *testing.T) {
	r := offsetWidgets(t, quarry.OffsetPaging(0), quarry.PageSize(2, 3))
	for name, parse := range map[string]func() (*quarry.ListRequest, error){
		"a query string": func() (*quarry.ListRequest, error) {
			req, err := r.Table().ParseList(url.Values{"offset": {"4"}})
			return req, err
		},
		"a body": func() (*quarry.ListRequest, error) {
			req, err := r.Table().ParseListBody(strings.NewReader(`{"offset":4}`))
			return req, err
		},
		"an input": func() (*quarry.ListRequest, error) {
			req, err := r.Table().ParseListInput(quarry.ListInput{Offset: 4})
			return req, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			req, err := parse()
			require.NoError(t, err)
			assert.Equal(t, 4, req.Offset())
			plan, err := quarryplan.List(r.Table(), req, quarry.Scope{})
			require.NoError(t, err)
			assert.Contains(t, plan.Page.SQL, "LIMIT 3 OFFSET 4")
			assert.Equal(t, 4, plan.Keyset.Offset)
		})
	}

	none, err := r.Table().ParseList(url.Values{"offset": {"0"}, "cursor": {"abc"}})
	require.NoError(t, err, "an offset of 0 is no offset, beside a cursor too")
	assert.Zero(t, none.Offset())
	atBound, err := r.Table().ParseListInput(quarry.ListInput{Offset: quarry.DefaultMaxOffset})
	require.NoError(t, err)
	assert.Equal(t, quarry.DefaultMaxOffset, atBound.Offset())

	cursorOnly := offsetWidgets(t)
	skipsNone, err := cursorOnly.Table().ParseList(url.Values{"offset": {"0"}})
	require.NoError(t, err, "skipping no rows is no offset paging")
	assert.Zero(t, skipsNone.Offset())
}

func TestOffsetPaging_Refusals(t *testing.T) {
	offered := offsetWidgets(t, quarry.OffsetPaging(100))
	cursorOnly := offsetWidgets(t)
	query := func(r *quarry.Resource[fixture.Widget], text string) error {
		values, err := url.ParseQuery(text)
		require.NoError(t, err)
		_, err = r.Table().ParseList(values)
		return err
	}
	body := func(r *quarry.Resource[fixture.Widget], doc string) error {
		_, err := r.Table().ParseListBody(strings.NewReader(doc))
		return err
	}
	input := func(r *quarry.Resource[fixture.Widget], in quarry.ListInput) error {
		_, err := r.Table().ParseListInput(in)
		return err
	}
	const notOffered = "widgets does not offer offset paging: page by cursor"
	for name, tc := range map[string]struct {
		err     error
		message string
	}{
		"not offered, a query":  {query(cursorOnly, "offset=10"), notOffered},
		"not offered, a body":   {body(cursorOnly, `{"offset":10}`), notOffered},
		"not offered, an input": {input(cursorOnly, quarry.ListInput{Offset: 10}), notOffered},
		"not offered, no rows":  {query(cursorOnly, "offset=10&page_size=0&include_total=exact"), "page_size=0 asks for no rows, and offset shapes rows"},
		"past the bound":        {query(offered, "offset=101"), "offset must be at most 100, got 101: page past it by cursor"},
		"negative":              {query(offered, "offset=-1"), `offset must be a non-negative integer, got "-1"`},
		"negative, a body":      {body(offered, `{"offset":-1}`), "offset must be a non-negative integer, got -1"},
		"negative, an input":    {input(offered, quarry.ListInput{Offset: -1}), "offset must not be negative, got -1"},
		"not a number":          {query(offered, "offset=ten"), `offset must be a non-negative integer, got "ten"`},
		"beside a cursor":       {query(offered, "offset=1&cursor=abc"), "offset and cursor both say where the page starts; give one"},
		"beside page_size=0":    {query(offered, "offset=1&page_size=0&include_total=exact"), "page_size=0 asks for no rows, and offset shapes rows"},
		"given twice":           {query(offered, "offset=1&offset=2"), ""},
		"a string in a body":    {body(offered, `{"offset":"1"}`), ""},
		"a fraction in a body":  {body(offered, `{"offset":1.5}`), ""},
	} {
		t.Run(name, func(t *testing.T) {
			var pe *quarryerr.Error
			require.ErrorAs(t, tc.err, &pe)
			assert.Equal(t, quarryerr.CodeInvalidListParam.String(), pe.Code)
			assert.Equal(t, filter.ParamOffset, pe.Details[quarryerr.DetailParameter])
			if tc.message != "" {
				assert.Equal(t, tc.message, pe.Message)
			}
		})
	}
	var pe *quarryerr.Error
	require.ErrorAs(t, query(offered, "offset=101"), &pe)
	assert.Equal(t, 100, pe.Details[quarryerr.DetailLimit])
}

func TestOffsetPaging_TakesTheNameOnlyWhereItIsOffered(t *testing.T) {
	type page struct {
		ID     string `db:"id" quarry:"filter,sort"`
		Offset int64  `db:"offset" json:"offset" quarry:"filter,sort"`
	}
	plain, err := quarry.New[page](fixture.OnSQLite, "pages")
	require.NoError(t, err)
	req, err := plain.Table().ParseList(url.Values{"offset": {"3"}})
	require.NoError(t, err, "without offset paging, offset is a field's filter")
	assert.Equal(t, 1, req.Filter().ConditionCount())
	assert.Zero(t, req.Offset())

	_, err = quarry.New[page](fixture.OnSQLite, "pages", quarry.OffsetPaging(0))
	require.ErrorContains(t, err, "offset paging's parameter")

	for name, opts := range map[string][]quarry.Option{
		"an accepted parameter": {quarry.OffsetPaging(0), quarry.AcceptParams("offset")},
		"a negative bound":      {quarry.OffsetPaging(-1)},
		"set twice":             {quarry.OffsetPaging(1), quarry.OffsetPaging(2)},
	} {
		t.Run(name, func(t *testing.T) {
			_, newErr := quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", opts...)
			assert.Error(t, newErr)
		})
	}
	if strconv.IntSize == 64 {
		past := int64(math.MaxInt32) + 1
		_, err = quarry.New[fixture.Widget](fixture.OnSQLite, "widgets", quarry.OffsetPaging(int(past)))
		assert.ErrorContains(t, err, "the largest offset")
	}
}
