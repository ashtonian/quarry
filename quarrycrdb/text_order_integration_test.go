//go:build integration

package quarrycrdb_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarrycrdb/internal/crdbtest"
	"github.com/ashtonian/quarry/quarryplan"
)

// A namedText is one text held in a column of each type CockroachDB stores it
// in.
type namedText struct {
	ID       int64  `json:"id" db:"id" quarry:"filter,sort"`
	Plain    string `json:"plain" db:"plain" quarry:"filter,sort" filter_ops:"gte,lt"`
	Sized    string `json:"sized" db:"sized" quarry:"filter,sort" filter_ops:"gte,lt"`
	Varying  string `json:"varying" db:"varying" quarry:"filter,sort" filter_ops:"gte,lt"`
	Limited  string `json:"limited" db:"limited" quarry:"filter,sort" filter_ops:"gte,lt"`
	Coded    string `json:"coded" db:"coded" quarry:"filter,sort" filter_ops:"gte,lt"`
	Padded   string `json:"padded" db:"padded" quarry:"filter,sort" filter_ops:"gte,lt"`
	Folded   string `json:"folded" db:"folded" quarry:"filter,sort" filter_ops:"gte,lt"`
	Collated string `json:"collated" db:"collated" quarry:"filter,sort" filter_ops:"gte,lt"`
}

// Every type of text sorts, pages and compares by code point, whatever order
// its column has. A STRING, a VARCHAR and a domain over one have that order
// under the default collation, so their index serves the sort, the range and
// the next page. A CHAR(n), a CITEXT and a linguistically collated column do
// not, and are sorted.
func TestList_IndexServesATextColumnsCodePointOrder(t *testing.T) {
	ctx := crdbtest.Context(t)
	pool := crdbtest.Pool(t)
	for _, stmt := range []string{
		`CREATE DOMAIN label_code AS VARCHAR(40) CHECK (VALUE <> '')`,
		`CREATE TABLE labels (id INT8 PRIMARY KEY, plain STRING NOT NULL, sized STRING(40) NOT NULL,
			varying VARCHAR NOT NULL, limited VARCHAR(40) NOT NULL, coded label_code NOT NULL, padded CHAR(40) NOT NULL,
			folded CITEXT NOT NULL, collated STRING COLLATE de NOT NULL,
			INDEX (plain, id), INDEX (sized, id), INDEX (varying, id), INDEX (limited, id), INDEX (coded, id),
			INDEX (padded, id), INDEX (folded, id), INDEX (collated, id))`,
		`INSERT INTO labels SELECT id, name, name, name, name, name, name, name, name COLLATE de
			FROM unnest(ARRAY['b', 'B', 'a', 'ä', 'Z', 'z']) WITH ORDINALITY AS names (name, id)`,
	} {
		_, err := pool.Exec(ctx, stmt)
		require.NoError(t, err, stmt)
	}
	provider, _ := crdbtest.ProviderOn(t, pool)
	labels, err := quarry.New[namedText](provider, "labels")
	require.NoError(t, err)

	for _, tt := range []struct {
		column string
		served bool
	}{
		{"plain", true},
		{"sized", true},
		{"varying", true},
		{"limited", true},
		{"coded", true},
		{"padded", false},
		{"folded", false},
		{"collated", false},
	} {
		t.Run(tt.column, func(t *testing.T) {
			read := func(query url.Values) (*filter.Page[namedText], []string) {
				req, err := labels.Table().ParseList(query)
				require.NoError(t, err)
				page, err := labels.List(ctx, req, quarry.Scope{})
				require.NoError(t, err)
				names := make([]string, len(page.Items))
				for i, item := range page.Items {
					names[i] = strings.TrimRight(item.Plain, " ")
				}
				return page, names
			}
			reads := func(query url.Values) bool {
				req, err := labels.Table().ParseList(query)
				require.NoError(t, err)
				plan, err := quarryplan.List(labels.Table(), req, quarry.Scope{})
				require.NoError(t, err)
				rows, err := pool.Query(ctx, "EXPLAIN "+plan.Page.SQL, plan.Page.Args...)
				require.NoError(t, err)
				lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
				require.NoError(t, err)
				explained := strings.Join(lines, "\n")
				served := strings.Contains(explained, "labels@labels_"+tt.column+"_id_idx") && !strings.Contains(explained, "FULL SCAN")
				return served
			}
			sorted := url.Values{filter.ParamSort: {tt.column}, filter.ParamPageSize: {"4"}}
			first, names := read(sorted)
			assert.Equal(t, []string{"B", "Z", "a", "b"}, names)
			assert.Equal(t, tt.served, reads(sorted), "a sort")

			next := url.Values{filter.ParamSort: {tt.column}, filter.ParamPageSize: {"4"}, filter.ParamCursor: {string(first.PageInfo.EndCursor)}}
			_, names = read(next)
			assert.Equal(t, []string{"z", "ä"}, names)
			assert.Equal(t, tt.served, reads(next), "the next page")

			ranged := url.Values{filter.ParamSort: {tt.column}, filter.ParamPageSize: {"4"}, filter.ParamFilter: {`{"` + tt.column + `":{"$gte":"a","$lt":"z"}}`}}
			_, names = read(ranged)
			assert.Equal(t, []string{"a", "b"}, names)
			assert.Equal(t, tt.served, reads(ranged), "a range")
		})
	}
}
