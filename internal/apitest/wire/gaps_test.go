//go:build unit

package wire_test

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/internal/doctable"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/internal/quarrytest"
)

// gapDevice is the resource the grammar mapping's gaps are sent to: four
// sortable fields, a searchable one, two whose JSON Patch operations
// include those SQL cannot run (Spare nullable, so a move may remove it), and a has-many relation with one of its
// own, two hops from the page.
type gapDevice struct {
	ID     string   `json:"id"     quarry:"filter,sort"`
	Name   string   `json:"name"   quarry:"filter,sort,search" filter_ops:"eq,ne,like"`
	Count  int      `json:"count"  quarry:"filter,sort,patch"  filter_ops:"eq,gte" patch_ops:"replace,move,copy,test"`
	Spare  *int     `json:"spare"  quarry:"patch"              patch_ops:"replace,remove,move,copy,test"`
	Status string   `json:"status" quarry:"filter,sort"`
	Tags   []string `json:"tags"   quarry:"filter"`
}

// gapCommand is a device's related row, one hop from the page.
type gapCommand struct {
	ID       string `json:"id" quarry:"filter"`
	DeviceID string `json:"-"  db:"device_id"`
}

// gapReceipt is a command's related row, two hops from the page.
type gapReceipt struct {
	ID        string `json:"id" quarry:"filter"`
	CommandID string `json:"-"  db:"command_id"`
}

// gapRequest is a request the grammar mapping lists as a gap, as a client
// sends it: Label is the page's cell, the rest the route and request.
type gapRequest struct {
	Label  string
	Method string
	Path   string
	Params []string
	Query  url.Values
	Media  string
	Body   string
}

// gapRequests are the page's gaps in the order its list gives them, each
// a request quarry refuses.
func gapRequests() []gapRequest {
	filterParam := func(doc string) url.Values {
		q := url.Values{"filter": {doc}}
		return q
	}
	jsonPatch := func(label, body string) gapRequest {
		req := gapRequest{Label: label, Method: "PATCH", Path: "{id}", Params: []string{"d1"}, Media: "application/json-patch+json", Body: body}
		return req
	}
	requests := []gapRequest{
		{Label: "`GET ?offset=10`", Method: "GET", Query: url.Values{"offset": {"10"}}},
		{Label: "`GET ?limit=10`", Method: "GET", Query: url.Values{"limit": {"10"}}},
		{Label: "`GET ?page=2`", Method: "GET", Query: url.Values{"page": {"2"}}},
		{Label: "`GET ?sort=name.nullsfirst`", Method: "GET", Query: url.Values{"sort": {"name.nullsfirst"}}},
		{Label: "`GET ?sort=commands`, a relation", Method: "GET", Query: url.Values{"sort": {"commands"}}},
		{Label: "`GET ?sort=id,name,count,status`", Method: "GET", Query: url.Values{"sort": {"id,name,count,status"}}},
		{Label: "`GET ?filter={\"name\":{\"$regex\":\"^a\"}}`", Method: "GET", Query: filterParam(`{"name":{"$regex":"^a"}}`)},
		{Label: "`GET ?filter={\"name\":{\"$isdistinct\":\"a\"}}`", Method: "GET", Query: filterParam(`{"name":{"$isdistinct":"a"}}`)},
		{Label: "`GET ?filter={\"tags\":{\"$contained_by\":[\"a\"]}}`", Method: "GET", Query: filterParam(`{"tags":{"$contained_by":["a"]}}`)},
		{Label: "`GET ?filter={\"tags\":{\"$len\":1}}`", Method: "GET", Query: filterParam(`{"tags":{"$len":1}}`)},
		{Label: "`GET ?secret=1`, an undeclared field", Method: "GET", Query: url.Values{"secret": {"1"}}},
		{Label: "`GET ?filter={\"name\":null}`", Method: "GET", Query: filterParam(`{"name":null}`)},
		{Label: "`GET ?sort=name&sort=id`", Method: "GET", Query: url.Values{"sort": {"name", "id"}}},
		{Label: "`GET ?count_gte=1&count_gte=2`", Method: "GET", Query: url.Values{"count_gte": {"1", "2"}}},
		{Label: "`GET ?search=a&search_language=french`", Method: "GET", Query: url.Values{"search": {"a"}, "search_language": {"french"}}},
		{Label: "`GET ?expand=commands.receipts`", Method: "GET", Query: url.Values{"expand": {"commands.receipts"}}},
		{Label: "`DELETE ?status=offline`", Method: "DELETE", Query: url.Values{"status": {"offline"}}},
		jsonPatch("`PATCH` of a row with `move`", `[{"op":"move","from":"/spare","path":"/count"}]`),
		jsonPatch("`PATCH` of a row with `copy`", `[{"op":"copy","from":"/spare","path":"/count"}]`),
		jsonPatch("`PATCH` of a row with `test`", `[{"op":"test","path":"/count","value":1},{"op":"replace","path":"/spare","value":2}]`),
	}
	return requests
}

// mappingGapRows sends each gap request through the routes of a resource
// on a provider without a database and renders the problem it is answered
// with. A request that reaches the database is one quarry answers now, and
// fails here until it leaves gapRequests and the page.
func mappingGapRows(t *testing.T, _ doctable.Kept) [][]string {
	devices, err := quarry.Define[gapDevice]("gap_devices")
	require.NoError(t, err)
	commands, err := quarry.Define[gapCommand]("gap_commands")
	require.NoError(t, err)
	receipts, err := quarry.Define[gapReceipt]("gap_receipts")
	require.NoError(t, err)
	model, err := quarry.NewModel(
		quarry.Related(devices, "commands", quarry.HasMany(commands, "device_id", quarry.Indexed(), quarry.Includable(), quarry.Expandable())),
		quarry.Related(commands, "receipts", quarry.HasMany(receipts, "command_id", quarry.Indexed(), quarry.Includable(), quarry.Expandable())),
	)
	require.NoError(t, err)
	bound := quarrytest.BindModel(t, model, fixture.OnSQLite)
	unscoped := func(context.Context, exchange.Request) (quarry.Scope, error) {
		return quarry.Scope{}, nil
	}
	routes, err := exchange.Routes(quarry.Of(bound, devices), unscoped)
	require.NoError(t, err)
	var rows [][]string
	for _, gap := range gapRequests() {
		at := slices.IndexFunc(routes, func(r exchange.Route) bool {
			matched := r.Method == gap.Method && r.Path == gap.Path
			return matched
		})
		require.GreaterOrEqual(t, at, 0, "%s: no route %s %q", gap.Label, gap.Method, gap.Path)
		req := exchange.Request{Method: gap.Method, Params: gap.Params, Query: gap.Query, Media: gap.Media}
		if gap.Body != "" {
			req.Body = strings.NewReader(gap.Body)
		}
		res, err := routes[at].Serve(t.Context(), req)
		if errors.Is(err, providertest.ErrNoDatabase) {
			t.Fatalf("%s reaches the database, so quarry answers it now: take it out of gapRequests and its gap out of docs/grammar-mapping.md", gap.Label)
		}
		require.NoError(t, err, gap.Label)
		problem, ok := res.Body.(client.Error)
		require.True(t, ok, "%s: answered %d with %#v, not a problem", gap.Label, res.Status, res.Body)
		answer := strconv.Itoa(res.Status) + " " + string(problem.Code)
		rows = append(rows, []string{gap.Label, answer})
	}
	return rows
}
