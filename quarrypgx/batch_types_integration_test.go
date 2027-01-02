//go:build integration

package quarrypgx_test

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarrypgx/internal/pgtest"
	"github.com/ashtonian/quarry/rowtype"
)

// timesRow is a row of times_rows: dates and times in columns of their own
// types, of a precision of their own, and of another type.
type timesRow struct {
	ID     int64              `json:"id"      db:"id"      quarry:"filter,sort"`
	Zoned  *time.Time         `json:"zoned"   db:"zoned"   quarry:"patch"`
	Local  *time.Time         `json:"local"   db:"local"   quarry:"patch"`
	Millis *time.Time         `json:"millis"  db:"millis"  quarry:"patch"`
	Day    *rowtype.Date      `json:"day"     db:"day"     quarry:"patch"`
	Clock  *rowtype.LocalTime `json:"clock"   db:"clock"   quarry:"patch"`
	Second *rowtype.LocalTime `json:"second"  db:"second"  quarry:"patch"`
	Span   *rowtype.Interval  `json:"span"    db:"span"    quarry:"patch"`
	Held   *rowtype.Date      `json:"held"    db:"held"    quarry:"patch"`
	Spans  []rowtype.Interval `json:"spans"   db:"spans"   quarry:"patch"`
	Names  []string           `json:"names"   db:"names"   quarry:"patch"`
}

// Dates and times bind in binary in a batch and as text in a single write, and
// PostgreSQL stores both alike in every execution mode: the ends of each type's
// range, a fraction the column rounds, one halfway between two microseconds,
// fields of an interval of different signs, and NULL.
func TestBatchWrites_StoreTimesAsSingleWritesDo(t *testing.T) {
	ctx := testContext(t)
	config := pgtest.PostgresPoolConfig(t)
	setup := openPool(t, ctx, config, pgx.QueryExecModeCacheStatement)
	_, err := setup.Exec(ctx, `CREATE TABLE times_rows (id bigint PRIMARY KEY, zoned timestamptz, local timestamp, millis timestamp(3), day date,
		clock time, second time(0), span interval, held text, spans interval[], names text[])`)
	require.NoError(t, err)
	values := []map[string]any{
		{
			"zoned": "2026-01-02T03:04:05.123456Z", "local": "2026-07-02T03:04:05.123456+05:30", "millis": "2026-01-02T03:04:05.1235Z", "day": "2028-02-29",
			"clock": "10:30:00.000001", "second": "10:30:00.5", "span": "P1Y-2M3DT-4H5M-6.5S", "held": "2026-01-02",
			"spans": []string{"P1D", "PT24H"}, "names": []string{`a "b"`, `\`, "", "null", "é"},
		},
		{
			"zoned": "0001-01-01T00:00:00Z", "local": "0001-01-01T00:00:00Z", "millis": "0001-01-01T00:00:00Z", "day": "0001-01-01",
			"clock": "00:00:00", "second": "00:00:00", "span": "PT0S", "held": "0001-01-01", "spans": []string{}, "names": []string{},
		},
		{
			"zoned": "9999-12-31T23:59:59.999999Z", "local": "9999-12-31T23:59:59.999999Z", "millis": "9999-12-31T23:59:59.999Z", "day": "9999-12-31",
			"clock": "23:59:59.999999", "second": "23:59:59.499999", "span": "P-178000000Y", "held": "9999-12-31",
			"spans": []string{"PT-0.000001S"}, "names": []string{"a,b", "{}"},
		},
		{"local": "2026-01-02T03:04:05.0000014Z", "zoned": "2026-01-02T03:04:05.0000016Z"},
		{},
	}
	halfway := map[string]any{"local": "2026-01-02T03:04:05.0000015Z", "zoned": "2026-01-02T03:04:05.0000025Z", "millis": "2026-01-02T03:04:05.0000005Z"}
	batches := [][]map[string]any{values, append([]map[string]any{halfway}, values...)}

	stored := func(t *testing.T, first, rows int64) []string {
		t.Helper()
		found, err := setup.Query(ctx, `SELECT (to_jsonb(r) - 'id')::text || coalesce(r.span::text, '') FROM times_rows r WHERE id >= $1 AND id < $1 + $2 ORDER BY id`, first, rows)
		require.NoError(t, err)
		texts, err := pgx.CollectRows(found, pgx.RowTo[string])
		require.NoError(t, err)
		require.Len(t, texts, int(rows))
		return texts
	}
	next := int64(1)
	for name, mode := range execModes() {
		t.Run(name, func(t *testing.T) {
			p := provider(t, ctx, openPool(t, ctx, config, mode))
			rows := quarry.MustNew[timesRow](p, "times_rows", quarry.ClientKeys())
			create := func(t *testing.T, from int64, batch []map[string]any) {
				t.Helper()
				bodies := make([]string, len(batch))
				for i, row := range batch {
					members := map[string]any{"id": from + int64(i)}
					maps.Copy(members, row)
					body, err := json.Marshal(members)
					require.NoError(t, err)
					bodies[i] = string(body)
				}
				requests, err := rows.Table().ParseCreateBatch([]byte("[" + strings.Join(bodies, ",") + "]"))
				require.NoError(t, err)
				_, err = rows.Create(ctx, requests, quarry.Scope{})
				require.NoError(t, err)
			}
			for _, batch := range batches {
				size := int64(len(batch))
				single, together, updated := next, next+size, next+2*size
				next += 3 * size
				blank := make([]map[string]any, size)
				updates := make([]quarry.RowUpdate, size)
				for i, row := range batch {
					create(t, single+int64(i), batch[i:i+1])
					body := map[string]any{"day": nil}
					maps.Copy(body, row)
					merge, err := json.Marshal(body)
					require.NoError(t, err)
					updates[i] = quarry.RowUpdate{Key: quarry.Key{updated + int64(i)}, Patch: mergePatch(t, rows, string(merge))}
				}
				create(t, together, batch)
				want := stored(t, single, size)
				assert.Equal(t, want, stored(t, together, size), "a batch creates what single creates do")

				create(t, updated, blank)
				_, err := rows.UpdateBatch(ctx, updates, quarry.Scope{})
				require.NoError(t, err)
				assert.Equal(t, want, stored(t, updated, size), "a batch updates to what single creates store")
			}
		})
	}
}
