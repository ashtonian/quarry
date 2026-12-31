//go:build unit

package wire_test

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/quarryerr"
)

// Each expression the client can encode from the grammar corpus takes both
// paths. The wire fixtures are independently checked against the corpus ASTs.
func TestQueryConformance(t *testing.T) {
	res := confResources(t).entities
	wire := readClientRequests(t).Filters
	conditions := client.ConformanceFilters[confEntity]()
	require.Len(t, conditions, len(wire))
	for name, cond := range conditions {
		t.Run(name, func(t *testing.T) {
			raw, ok := wire[name]
			require.True(t, ok)
			values := url.Values{}
			if !client.Filter(cond).IsZero() {
				values.Set("filter", string(raw))
			}
			want, wireErr := res.Table().ParseList(values)
			q := res.Query().Where(cond)
			got, err := q.Request()
			if wireErr != nil {
				require.EqualError(t, err, wireErr.Error())
				return
			}
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}
}

// A typed query is the server's own list: the limits that hold a client's
// request to a size refuse the request it encodes, and take the query, while
// those on a filter's depth and its patterns refuse both.
func TestQueryParserLimits(t *testing.T) {
	id := client.NewText[confEntity]("id")
	name := client.NewText[confEntity]("name")
	nested := client.Not(client.Not(client.Not(name.Eq("abc"))))
	for _, tt := range []struct {
		name   string
		config core.Option
		cond   client.Cond[confEntity]
		code   quarryerr.Code
		// server is whether the limit holds the server's lists too.
		server bool
	}{
		{"filter budget", core.WithMaxCost(1), name.Like("%needle%"), quarryerr.CodeQueryTooExpensive, false},
		{"condition bound", core.WithMaxConditions(1), client.And(name.Eq("abc"), name.Eq("def")), quarryerr.CodeMaxConditions, false},
		{"set bound", core.WithMaxArraySize(1), id.In("abc", "def"), quarryerr.CodeArrayTooLarge, false},
		{"input bound", core.WithMaxInputSize(8), name.Eq("abc"), quarryerr.CodeInputTooLarge, false},
		{"depth bound", core.WithMaxDepth(1), nested, quarryerr.CodeDepthExceeded, true},
		{"pattern bound", core.WithMaxPatternLength(3), name.Like("%needle%"), quarryerr.CodeValueTypeMismatch, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := quarry.New[confEntity](fixture.OnSQLite, confEntities, quarry.ParserOptions(tt.config))
			require.NoError(t, err)
			params := client.ListParams[confEntity]{Filter: tt.cond}
			values, err := params.Untyped().Values()
			require.NoError(t, err)
			_, wireErr := r.Table().ParseList(values)
			var parsed *quarryerr.Error
			require.ErrorAs(t, wireErr, &parsed)
			require.Equal(t, tt.code.String(), parsed.Code)

			_, err = r.Query().Where(tt.cond).Request()
			if !tt.server {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, wireErr.Error())
		})
	}
}
