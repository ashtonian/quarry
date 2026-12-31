//go:build unit

package engine_test

import (
	"encoding/json"
	"errors"
	"flag"
	"maps"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/quarryerr"
)

type capOwner struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
}

type capItem struct {
	ID      string `json:"id"       db:"id"       quarry:"filter,sort"`
	OwnerID string `json:"owner_id" db:"owner_id" quarry:"filter"`
}

type capSub struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	ItemID   string `json:"item_id"   db:"item_id"   quarry:"filter"`
	ParentID string `json:"parent_id" db:"parent_id" quarry:"filter"`
}

// subLimit is the ExpandLimit of the items' and the subs' own has-many
// relations, "subs".
const subLimit = 4

// expandConformancePath records the server's verdict on a table of list
// expansions, each as the GET a client sends of it reads, which
// quarry/client (Schema.ExpandPerItem) and the TypeScript client
// (expandPerItem, and the lists it checks before sending) read and must
// agree with.
// Regenerate it after an intentional change to how a page's expanded rows
// are shared:
//
//	go test -tags=unit -run TestEmitExpandConformance ./internal/engine/ -update
const expandConformancePath = "../../testdata/expand_conformance.json"

var updateRecorded = flag.Bool("update", false, "rewrite the recorded files the run tests compare with: testdata/expand_conformance.json, internal/engine/testdata/statements.json") //nolint:gochecknoglobals // a test flag

// expandList is a resource's list bounds, as its schema document states
// them.
type expandList struct {
	DefaultPageSize int                                `json:"default_page_size"`
	MaxPageSize     int                                `json:"max_page_size"`
	MaxExpandRows   int                                `json:"max_expand_rows"`
	ExpandDepth     int                                `json:"expand_depth,omitempty"`
	ExpandPaths     map[string]client.ExpandPathSchema `json:"expand_paths,omitempty"`
}

// expandBounds are the PageBounds of the endpoint a list is sent to, which
// the resource's schema document does not state.
type expandBounds struct {
	Default int `json:"default"`
	Max     int `json:"max"`
}

// expandRefusal is the Error a list's expansions are refused with,
// and the field or the parameter it names.
type expandRefusal struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Field     string `json:"field,omitempty"`
	Parameter string `json:"parameter,omitempty"`
}

// expandCase is one case of expandConformancePath: a resource's list
// bounds and relations, each expandable under its ExpandLimit, has-many
// but for those BelongsTo names, beside the key "id", a field that is no
// relation. The rows of a has-many have "subs", a has-many of subLimit whose
// rows have the same, and "owner", a belongs-to, which a path runs through
// where the list's ExpandDepth is past one; a list's expansions,
// as a client's list parameters hold them, and page size, zero for the
// default; the page bounds of the endpoint it is sent to, nil for one that
// keeps the resource's; and the server's answer, the rows of the page it
// reads, and the most rows each owner of each expansion carries or the
// refusal.
type expandCase struct {
	Name       string         `json:"name"`
	List       expandList     `json:"list"`
	PageBounds *expandBounds  `json:"page_bounds,omitempty"`
	Relations  map[string]int `json:"relations"`
	BelongsTo  []string       `json:"belongs_to,omitempty"`
	Expand     []string       `json:"expand"`
	PageSize   int            `json:"page_size"`
	PageRows   int            `json:"page_rows"`
	PerItem    map[string]int `json:"per_item,omitempty"`
	Error      *expandRefusal `json:"error,omitempty"`
}

// expandInputs are the table's cases, at the extremes of both caps: page
// size 1, the largest page size, fewer rows a page than items, names the
// server refuses before it shares the page's rows, names one element lists
// apart by commas, as the query a client sends lists every name, and
// endpoints whose own page sizes turn the resource's verdict either way.
func expandInputs() []expandCase {
	small := expandList{DefaultPageSize: 50, MaxPageSize: 200, MaxExpandRows: 500}
	mixed := map[string]int{"children": 20, "parent": 1, "tags": 20}
	one := map[string]int{"a": quarry.DefaultExpandLimit}
	three := map[string]int{"a": quarry.DefaultExpandLimit, "b": quarry.DefaultExpandLimit, "c": quarry.DefaultExpandLimit}
	bounds := func(maxPage, maxRows int) expandList {
		l := expandList{DefaultPageSize: 1, MaxPageSize: maxPage, MaxExpandRows: maxRows}
		return l
	}
	wide := expandList{DefaultPageSize: 200, MaxPageSize: 1000, MaxExpandRows: quarry.DefaultMaxExpandRows}
	usual := expandList{DefaultPageSize: 50, MaxPageSize: 1000, MaxExpandRows: quarry.DefaultMaxExpandRows}
	cases := []expandCase{
		{Name: "page size 1", List: bounds(1000, quarry.DefaultMaxExpandRows), Relations: one, Expand: []string{"a"}, PageSize: 1},
		{Name: "page size 1 over three relations", List: bounds(1000, quarry.DefaultMaxExpandRows), Relations: three, Expand: []string{"a", "b", "c"}, PageSize: 1},
		{Name: "the default page size", List: small, Relations: mixed, Expand: []string{"children"}},
		{Name: "the relation's limit below the share", List: small, Relations: mixed, Expand: []string{"children"}, PageSize: 10},
		{Name: "a share of two, the names read as the server reads them", List: small, Relations: mixed, Expand: []string{" children ", "tags", "tags", ""}, PageSize: 50},
		{Name: "a share of two, one element listing both names", List: small, Relations: mixed, Expand: []string{"children,tags"}, PageSize: 50},
		{Name: "each relation's own limit", List: small, Relations: mixed, Expand: []string{"children", "parent"}, PageSize: 10},
		{Name: "a page clamped to the maximum", List: small, Relations: mixed, Expand: []string{"children", "parent"}, PageSize: 1000},
		{Name: "the largest page at one row an item", List: bounds(500, quarry.DefaultMaxExpandRows), Relations: one, Expand: []string{"a"}, PageSize: 500},
		{Name: "the largest page at one row an item of three relations", List: bounds(166, quarry.DefaultMaxExpandRows), Relations: three, Expand: []string{"a", "b", "c"}, PageSize: 166},
		{Name: "the largest page clamping a larger request", List: bounds(250, quarry.DefaultMaxExpandRows), Relations: one, Expand: []string{"a"}, PageSize: 4000},
		{Name: "as many expanded rows as items", List: bounds(1000, 10), Relations: one, Expand: []string{"a"}, PageSize: 10},
		{Name: "page size 1 under fewer expanded rows than the limit", List: bounds(1000, 3), Relations: one, Expand: []string{"a"}, PageSize: 1},
		{Name: "the largest page, past one row an item", List: bounds(1000, quarry.DefaultMaxExpandRows), Relations: one, Expand: []string{"a"}, PageSize: 1000},
		{Name: "fewer expanded rows than items", List: bounds(1000, 10), Relations: one, Expand: []string{"a"}, PageSize: 50},
		{Name: "a clamped page too large for three relations", List: small, Relations: mixed, Expand: []string{"children", "parent", "tags"}, PageSize: 1000},
		{Name: "a field of no name", List: small, Relations: mixed, Expand: []string{"children", "nope"}, PageSize: 50},
		{Name: "a field that is no relation", List: small, Relations: mixed, Expand: []string{"children", "id"}, PageSize: 50},
		{Name: "a refused name before a page too large", List: small, Relations: mixed, Expand: []string{"children", "parent", "nope"}, PageSize: 1000},
		{Name: "a field of no name beside an expandable one in one element", List: small, Relations: mixed, Expand: []string{"children, nope"}, PageSize: 50},
		{Name: "an endpoint clamping a page too large for the resource", List: usual, PageBounds: &expandBounds{25, 100}, Relations: one, Expand: []string{"a"}, PageSize: 600},
		{Name: "an endpoint's default below a resource's too large", List: wide, PageBounds: &expandBounds{25, 100}, Relations: three, Expand: []string{"a", "b", "c"}},
		{Name: "an endpoint's default above the resource's", List: usual, PageBounds: &expandBounds{100, 1000}, Relations: one, Expand: []string{"a"}},
		{Name: "an endpoint's default too large", List: usual, PageBounds: &expandBounds{600, 1000}, Relations: one, Expand: []string{"a"}},
		{Name: "a path where the resource expands none", List: small, Relations: mixed, Expand: []string{"children.subs"}, PageSize: 10},
		{Name: "a path splitting the share with the relation it runs through", List: deep(small, 2), Relations: mixed, Expand: []string{"children.subs"}, PageSize: 50},
		{Name: "a path beside the shorter one it runs through", List: deep(small, 2), Relations: mixed, Expand: []string{"children.subs", "children"}, PageSize: 10},
		{Name: "a path beside a relation", List: deep(small, 2), Relations: mixed, Expand: []string{"children.subs", "tags"}, PageSize: 10},
		{Name: "a path through a belongs-to", List: deep(small, 2), Relations: mixed, Expand: []string{"children.owner"}, PageSize: 50},
		{Name: "a path of three", List: deep(small, 3), Relations: mixed, Expand: []string{"children.subs.subs"}, PageSize: 4},
		{Name: "a page of one over a path of three", List: deep(small, 3), Relations: mixed, Expand: []string{"children.subs.subs"}, PageSize: 1},
		{Name: "a belongs-to before a to-many", List: deep(small, 2), Relations: map[string]int{"boss": quarry.DefaultExpandLimit}, BelongsTo: []string{"boss"}, Expand: []string{"boss.subs"}, PageSize: 50},
		{Name: "two paths of one relation", List: deep(small, 2), Relations: mixed, Expand: []string{"children.subs", "children.owner"}, PageSize: 20},
		{Name: "a path of as many rows as items", List: deep(bounds(1000, 20), 2), Relations: one, Expand: []string{"a.subs"}, PageSize: 10},
		{Name: "fewer expanded rows than a path's items", List: deep(bounds(1000, 10), 2), Relations: one, Expand: []string{"a.subs"}, PageSize: 6},
		{Name: "a path past the depth", List: deep(small, 2), Relations: mixed, Expand: []string{"children.subs.subs"}, PageSize: 10},
		{Name: "a path of no relation", List: deep(small, 2), Relations: mixed, Expand: []string{"children.nope"}, PageSize: 10},
		{Name: "a path of a field that is no relation", List: deep(small, 2), Relations: mixed, Expand: []string{"children.id"}, PageSize: 10},
		{Name: "a path from a field of no name", List: deep(small, 2), Relations: mixed, Expand: []string{"nope.subs"}, PageSize: 10},
		{Name: "a path from a field that is no relation", List: deep(small, 2), Relations: mixed, Expand: []string{"id.subs"}, PageSize: 10},
	}
	return cases
}

// deep is l for a resource whose lists expand paths of depth relations.
func deep(l expandList, depth int) expandList {
	l.ExpandDepth = depth
	return l
}

// verdict is the server's answer to the GET of c's list, its names joined
// by commas in one expand parameter as the clients send them: the rows
// each expanded relation's items carry, or the Error its expansions are
// refused with. Each item carries at most its relation's ExpandLimit, and
// the page's expansions together at most MaxExpandRows. The case's list
// then states the paths as the server's schema document does.
func (c expandCase) verdict(t *testing.T) expandCase {
	t.Helper()
	p := compiling(t, filtersql.Postgres(filtersql.PostgresConfig{}))
	options := []quarry.ResourceOption{quarry.PageSize(c.List.DefaultPageSize, c.List.MaxPageSize), quarry.MaxExpandRows(c.List.MaxExpandRows)}
	if c.List.ExpandDepth > 1 {
		options = append(options, quarry.ExpandDepth(c.List.ExpandDepth))
	}
	ownersDef := quarry.MustDefine[capOwner]("cap_owners", options...)
	items := quarry.MustDefine[capItem]("cap_items")
	subs := quarry.MustDefine[capSub]("cap_subs")
	relations := []quarry.ModelRelation{
		quarry.Related(items, "subs", quarry.HasMany(subs, "item_id", quarry.Expandable(), quarry.ExpandLimit(subLimit))),
		quarry.Related(items, "owner", quarry.BelongsTo(ownersDef, "owner_id", quarry.Expandable())),
		quarry.Related(subs, "subs", quarry.HasMany(subs, "parent_id", quarry.Expandable(), quarry.ExpandLimit(subLimit))),
	}
	for _, name := range slices.Sorted(maps.Keys(c.Relations)) {
		relation := quarry.HasMany(items, "owner_id", quarry.Expandable(), quarry.ExpandLimit(c.Relations[name]))
		belongsTo := slices.Contains(c.BelongsTo, name)
		if belongsTo {
			relation = quarry.BelongsTo(items, "id", quarry.Expandable(), quarry.ExpandLimit(c.Relations[name]))
		}
		relations = append(relations, quarry.Related(ownersDef, name, relation))
	}
	model, err := quarry.NewModel(relations...)
	require.NoError(t, err)
	bound, err := model.Bind(p)
	require.NoError(t, err)
	owners := quarry.Of(bound, ownersDef)
	document := engine.ResourceEntry(engine.Of(owners.Table()).Core).Document()
	c.List.ExpandPaths = document.List.ExpandPaths
	var bounds []quarry.ListParseOption
	if c.PageBounds != nil {
		bounds = append(bounds, quarry.PageBounds(c.PageBounds.Default, c.PageBounds.Max))
	}
	query := url.Values{}
	if c.PageSize != 0 {
		query.Set(filter.ParamPageSize, strconv.Itoa(c.PageSize))
	}
	plain, err := owners.Table().ParseList(query, bounds...)
	require.NoError(t, err, "%s: the list without its expansions", c.Name)
	c.PageRows = plain.PageSize()
	if len(c.Expand) > 0 {
		query.Set(filter.ParamExpand, strings.Join(c.Expand, ","))
	}
	req, err := owners.Table().ParseList(query, bounds...)
	if err != nil {
		pe, ok := errors.AsType[*quarryerr.Error](err)
		require.True(t, ok, "%s: refused with a server fault, not an Error: %v", c.Name, err)
		field, _ := pe.Details[quarryerr.DetailField].(string)
		parameter, _ := pe.Details[quarryerr.DetailParameter].(string)
		c.Error = &expandRefusal{Code: pe.Code, Message: pe.Message, Field: field, Parameter: parameter}
		return c
	}
	parsed := (*engine.ListRequest)(req)
	expansions := engine.Expansions(parsed)
	pageSize := engine.RequestedPageSize(parsed)
	c.PerItem = make(map[string]int, len(expansions))
	// carried are the most rows each expansion reads; a path follows the
	// one it runs through.
	carried := make(map[string]int, len(expansions))
	total := 0
	for _, e := range expansions {
		name := engine.ExpansionName(e)
		perOwner := engine.ExpansionPerOwner(e)
		c.PerItem[name] = perOwner
		limit, toOne := c.Relations[name], slices.Contains(c.BelongsTo, name)
		owners := pageSize
		last := strings.LastIndex(name, ".")
		if last >= 0 {
			path := c.List.ExpandPaths[name]
			limit, toOne = path.ExpandLimit, path.Kind == "belongs_to"
			owners = carried[name[:last]]
		}
		assert.LessOrEqual(t, perOwner, limit, "%s: %s's limit", c.Name, name)
		carried[name] = owners
		if !toOne {
			carried[name] = owners * perOwner
		}
		total += carried[name]
	}
	assert.LessOrEqual(t, total, c.List.MaxExpandRows, "%s: the page's rows", c.Name)
	return c
}

// The server shares a page's expanded rows evenly among its expansions:
// each item carries at most its relation's ExpandLimit and its share over
// the page size, a page that cannot carry one row an item is refused on
// page_size, and a name of no expandable relation is refused before the
// page is. TestEmitExpandConformance records each verdict for the clients
// and requires the file to hold them.
func TestEmitExpandConformance(t *testing.T) {
	var corpus struct {
		Cases []expandCase `json:"cases"`
	}
	for _, c := range expandInputs() {
		corpus.Cases = append(corpus.Cases, c.verdict(t))
	}
	got, err := json.MarshalIndent(corpus, "", "  ")
	require.NoError(t, err)
	got = append(got, '\n')
	if *updateRecorded {
		require.NoError(t, os.WriteFile(expandConformancePath, got, 0o644))
	}
	want, err := os.ReadFile(expandConformancePath)
	require.NoError(t, err, "missing table; regenerate with -run TestEmitExpandConformance -update")
	assert.Equal(t, string(want), string(got), "the expansion table is stale; regenerate with -run TestEmitExpandConformance -update")
}
