//go:build integration

package reads

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
)

// searchedItem is a row a search matches by its name or its note; the
// name may be NULL.
type searchedItem struct {
	ID   string  `json:"id"   db:"id"   quarry:"filter,sort"`
	Name *string `json:"name" db:"name" quarry:"search"`
	Note string  `json:"note" db:"note" quarry:"search"`
}

func searchedItemID(i searchedItem) string { return i.ID }

// searchedItems loads rows into a fresh database on b and builds the
// resource searching them.
func searchedItems(t *testing.T, b kit.SQLBackend, rows [][]any, opts ...quarry.Option) (*quarry.Resource[searchedItem], error) {
	t.Helper()
	p, db := b.Open(t)
	b.Load(t, db, kit.SQLTable{Name: "searched", Key: []string{"id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("id"), kit.Column[*string]("name"), kit.Column[string]("note"),
	}}, rows)
	items, err := quarry.New[searchedItem](p, "searched", opts...)
	return items, err
}

// searchIDs lists the ids of the rows query matches, in id order, and
// requires the count to agree with the page.
func searchIDs(t *testing.T, items *quarry.Resource[searchedItem], query string) []string {
	t.Helper()
	req, err := items.Table().ParseList(url.Values{filter.ParamSearch: {query}, filter.ParamSort: {"id"}, filter.ParamPageSize: {"100"}, filter.ParamIncludeTotal: {"exact"}})
	require.NoError(t, err)
	page, err := items.List(t.Context(), req, quarry.Scope{})
	require.NoError(t, err, query)
	ids := quarrytest.ItemIDs(page.Items, searchedItemID)
	require.NotNil(t, page.PageInfo.TotalCount, query)
	assert.Equal(t, int64(len(ids)), *page.PageInfo.TotalCount, "%q: the count is the page's population", query)
	return ids
}

// substringRows hold the text the substring cases search: a name or a
// note, a NULL name, and LIKE's metacharacters as text.
func substringRows() [][]any {
	rows := [][]any{
		{"s1", "cordless drill", ""},
		{"s2", "Éclair", ""},
		{"s3", "50% off", ""},
		{"s4", "a_b", ""},
		{"s5", `back\slash`, ""},
		{"s6", nil, ""},
		{"s7", "hammer", "Cordless"},
		{"s8", nil, "drill press"},
	}
	return rows
}

// substringCase is a query and the rows it finds, on every engine.
type substringCase struct {
	query string
	ids   []string
}

// substringCases are the queries ashtonian/pkg#503's decision tabulates, on
// "cordless drill" and "Éclair", and LIKE's metacharacters matching
// themselves.
func substringCases() []substringCase {
	cases := []substringCase{
		{query: "cordless drill", ids: []string{"s1"}},
		{query: "CORDLESS", ids: []string{"s1", "s7"}},
		{query: "drill cordless"},
		{query: "drills"},
		{query: "dril", ids: []string{"s1", "s8"}},
		{query: "rill", ids: []string{"s1", "s8"}},
		{query: "éclair", ids: []string{"s2"}},
		{query: "ÉCLAIR", ids: []string{"s2"}},
		{query: "press", ids: []string{"s8"}},
		{query: "50%", ids: []string{"s3"}},
		{query: "%", ids: []string{"s3"}},
		{query: "_", ids: []string{"s4"}},
		{query: "a%b"},
		{query: `\`, ids: []string{"s5"}},
		{query: `k\s`, ids: []string{"s5"}},
	}
	return cases
}

// Substring search answers alike on every engine: case folded, a part of
// a word found, words never reordered or stemmed, LIKE's metacharacters
// matching themselves, a NULL field matching nothing, and a match in any
// searched field.
func searchSubstring(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		items, err := searchedItems(t, b, substringRows())
		require.NoError(t, err)
		for _, c := range substringCases() {
			t.Run(c.query, func(t *testing.T) {
				ids := searchIDs(t, items, c.query)
				assert.Equal(t, c.ids, nonNil(c.ids, ids))
			})
		}
	})
}

// nonNil is got with nil for empty when want is nil, so a case that finds
// nothing compares whatever the page held.
func nonNil(want, got []string) []string {
	if want == nil && len(got) == 0 {
		return nil
	}
	return got
}

// searchFoldRows are text whose case folds differ by collation outside
// ASCII.
func searchFoldRows() [][]any {
	rows := [][]any{
		{"f1", "İstanbul", ""},
		{"f2", "istanbul", ""},
		{"f3", "ΟΔΟΣ", ""},
		{"f4", "οδος", ""},
		{"f5", "STRAẞE", ""},
		{"f6", "straße", ""},
		{"f7", "ſtar", ""},
		{"f8", "\u212aelvin", ""},
		{"f9", "kelvin", ""},
		{"f10", "Éclair", ""},
	}
	return rows
}

// SearchCollation is a collation PostgreSQL's searched columns are
// declared with, by its SQL name: PostgreSQL's ILIKE folds by the column's
// collation, where every other engine folds as Go does.
type SearchCollation struct {
	Name   string
	option kit.SQLBackendOption
}

// The collations whose folds the fold cases state: the database's default
// (the corpus server's en_US.utf8), the two quarry orders text by, and
// ICU's root locale.
const (
	DefaultCollation = ""
	icuCollation     = `"und-x-icu"`
)

func SearchCollations() []SearchCollation {
	collations := []SearchCollation{
		{Name: DefaultCollation, option: func(*kit.SQLBackend) {}},
		{Name: filtersql.CollationPgCUTF8.String(), option: kit.Collation(filtersql.CollationPgCUTF8)},
		{Name: filtersql.CollationC.String(), option: kit.Collation(filtersql.CollationC)},
		{Name: icuCollation, option: kit.On(kit.Postgres, kit.Storing(core.FieldTypeString, "TEXT COLLATE "+icuCollation))},
	}
	return collations
}

// SearchFoldCase is a query outside ASCII and the rows it finds: ids on
// every engine, and under, by collation, what PostgreSQL finds where the
// searched columns' collation folds otherwise.
type SearchFoldCase struct {
	Query string
	IDs   []string
	under map[string][]string
}

// IDsOn are the rows c finds on an engine of kind k, its text columns
// declared with the named collation on PostgreSQL.
func (c SearchFoldCase) IDsOn(k kit.Kind, collation string) []string {
	ids, differs := c.under[collation]
	if k == kit.Postgres && differs {
		return ids
	}
	return c.IDs
}

// SearchFoldCases are the queries whose answer depends on the fold: dotted
// capital I, medial and final sigma, the sharp s and its capital, the long
// s, the Kelvin sign, and a Latin-1 letter. "C" lower-cases ASCII letters
// alone; ICU lower-cases by Unicode's full, context-sensitive mapping, "İ"
// to "i̇" (i and a combining dot) and a final "Σ" to "ς".
func SearchFoldCases() []SearchFoldCase {
	c := filtersql.CollationC.String()
	cases := []SearchFoldCase{
		{Query: "istanbul", IDs: []string{"f1", "f2"}, under: map[string][]string{c: {"f2"}, icuCollation: {"f2"}}},
		{Query: "İSTANBUL", IDs: []string{"f1", "f2"}, under: map[string][]string{c: {"f1"}, icuCollation: {"f1"}}},
		{Query: "οδοσ", IDs: []string{"f3"}, under: map[string][]string{c: nil, icuCollation: nil}},
		{Query: "οδος", IDs: []string{"f4"}, under: map[string][]string{icuCollation: {"f3", "f4"}}},
		{Query: "straße", IDs: []string{"f5", "f6"}, under: map[string][]string{c: {"f6"}}},
		{Query: "star"},
		{Query: "kelvin", IDs: []string{"f8", "f9"}, under: map[string][]string{c: {"f9"}}},
		{Query: "éclair", IDs: []string{"f10"}, under: map[string][]string{c: nil}},
	}
	return cases
}

// Search folds as `$ilike` does on each engine: Go's and SQLite's
// quarry_fold by Unicode's simple lower-case mapping, CockroachDB by Go's
// lower(), PostgreSQL's ILIKE by the searched column's collation, which the
// case declares with each of SearchCollations. docs/reference/capabilities.md renders
// what each finds.
func searchFolds(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		if b.Engine != kit.Postgres {
			runSearchFolds(t, b, DefaultCollation)
			return
		}
		for _, c := range SearchCollations() {
			t.Run("collation "+cmp.Or(c.Name, "default"), func(t *testing.T) {
				runSearchFolds(t, b.With(c.option), c.Name)
			})
		}
	})
}

// runSearchFolds runs the fold cases on b, its text columns declared with
// the named collation on PostgreSQL.
func runSearchFolds(t *testing.T, b kit.SQLBackend, collation string) {
	t.Helper()
	items, err := searchedItems(t, b, searchFoldRows())
	require.NoError(t, err)
	for _, c := range SearchFoldCases() {
		t.Run(c.Query, func(t *testing.T) {
			want := c.IDsOn(b.Engine, collation)
			ids := searchIDs(t, items, c.Query)
			assert.Equal(t, want, nonNil(want, ids))
		})
	}
}

// languageRows are what stemmed search reads: "drill" and its plural, and
// a word holding "rill" as its part.
func languageRows() [][]any {
	rows := [][]any{
		{"l1", "cordless drill", ""},
		{"l2", "two drills", ""},
		{"l3", "trill", ""},
	}
	return rows
}

// Stemmed full-text search matches words by their stems, every query word
// in any order, and facets count the rows it finds, on the engines that
// have it; it is refused, by name, where the resource is built on the
// others.
func searchLanguage(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		items, err := searchedItems(t, b, languageRows(), quarry.SearchLanguage("english"))
		if !b.Supports(kit.LanguageSearch) {
			require.ErrorIs(t, err, quarry.ErrUnsupported)
			unsupported, ok := errors.AsType[*quarryerr.UnsupportedError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, "language search", unsupported.Capability)
			return
		}
		require.NoError(t, err)
		for _, c := range []substringCase{
			{query: "drills", ids: []string{"l1", "l2"}},
			{query: "drill cordless", ids: []string{"l1"}},
			{query: "rill"},
		} {
			t.Run(c.query, func(t *testing.T) {
				ids := searchIDs(t, items, c.query)
				assert.Equal(t, c.ids, nonNil(c.ids, ids))
			})
		}
		t.Run("facets count what it finds", func(t *testing.T) {
			p, _ := loadWidgets(t, b)
			widgets, newErr := newWidgets(p, quarry.SearchLanguage("english"))
			require.NoError(t, newErr)
			facets, parseErr := widgets.Table().ParseFacets(url.Values{filter.ParamSearch: {"gammas"}, filter.ParamFacets: {"name"}})
			require.NoError(t, parseErr)
			buckets, facetsErr := widgets.Table().Facets(t.Context(), facets, quarry.Scope{Tenant: "t1"})
			require.NoError(t, facetsErr)
			assert.Equal(t, map[string][]filter.FacetBucket{"name": {{Key: "gamma", Count: 1}}}, buckets)
		})
	})
}

// SearchFoldCell names the rows ids are by their texts, for the guide's
// table.
func SearchFoldCell(ids []string) string {
	texts := map[string]string{}
	for _, row := range searchFoldRows() {
		id, _ := row[0].(string)
		text, _ := row[1].(string)
		texts[id] = text
	}
	if len(ids) == 0 {
		return "none"
	}
	found := make([]string, len(ids))
	for i, id := range ids {
		found[i] = "`" + texts[id] + "`"
	}
	slices.Sort(found)
	cell := strings.Join(found, ", ")
	return cell
}
