//go:build integration

package corpus

import (
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
)

// wrappedRow is a row of nw_readings: a nullable wrapper of each kind a
// column holds the value of (core.NullWrapperOf). Unit's operations take no
// remove.
type wrappedRow struct {
	ID    string              `json:"id"    db:"id"    quarry:"filter"`
	Count sql.NullInt64       `json:"count" db:"count" quarry:"patch"`
	Name  sql.NullString      `json:"name"  db:"name"  quarry:"patch"`
	At    sql.NullTime        `json:"at"    db:"at"    quarry:"patch"`
	Live  sql.Null[bool]      `json:"live"  db:"live"  quarry:"patch"`
	Ref   uuid.NullUUID       `json:"ref"   db:"ref"   quarry:"patch"`
	Price decimal.NullDecimal `json:"price" db:"price" quarry:"patch"`
	Unit  sql.NullString      `json:"unit"  db:"unit"  quarry:"patch" patch_ops:"replace"`
}

// members are row's fields but its key, each the wrapper itself.
func (row wrappedRow) members() map[string]any {
	members := map[string]any{
		"count": row.Count, "name": row.Name, "at": &row.At, "live": row.Live, "ref": row.Ref, "price": row.Price, "unit": row.Unit,
	}
	return members
}

// A nullable wrapper the server writes is the value it holds, and NULL while
// it holds none, by every write the server makes of Go values. Where the
// field's operations take no remove, one that holds none clears nothing.
func nullableWrappersServerWrites(t *testing.T, engine Engine) {
	runOn(t, engine, func(t *testing.T, b sqlBackend) {
		provider, db := b.open(t)
		b.create(t, db, sqlTable{name: "nw_readings", key: []string{"id"}, columns: []sqlColumn{
			column[string]("id").required(), column[int64]("count"), column[string]("name"), column[time.Time]("at").holding(SQLite, "DATETIME"), column[bool]("live"),
			column[uuid.UUID]("ref"), column[decimal.Decimal]("price"), column[string]("unit"),
		}})
		r, err := quarry.New[wrappedRow](provider, "nw_readings", quarry.ClientKeys())
		require.NoError(t, err)
		ctx := t.Context()
		create := func(t *testing.T, req *quarry.CreateRequest, err error) {
			t.Helper()
			require.NoError(t, err)
			_, err = r.Create(ctx, []*quarry.CreateRequest{req}, quarry.Scope{})
			require.NoError(t, err)
		}
		seed := wrappedRow{Name: sql.NullString{String: "seeded", Valid: true}, Unit: sql.NullString{String: "s", Valid: true}}
		writes := map[string]func(t *testing.T, row wrappedRow){
			"ServerCreate": func(t *testing.T, row wrappedRow) {
				req, err := r.ServerCreate(row)
				create(t, req, err)
			},
			"ServerCreateMap": func(t *testing.T, row wrappedRow) {
				members := row.members()
				members["id"] = row.ID
				req, err := r.ServerCreateMap(members)
				create(t, req, err)
			},
			"ServerReplace": func(t *testing.T, row wrappedRow) {
				seed.ID = row.ID
				req, err := r.ServerCreate(seed)
				create(t, req, err)
				replacement, err := r.ServerReplace(row)
				require.NoError(t, err)
				_, err = r.Replace(ctx, replacement, quarry.Key{row.ID}, quarry.Scope{})
				require.NoError(t, err)
			},
			"ServerMergePatchMap": func(t *testing.T, row wrappedRow) {
				seed.ID = row.ID
				req, err := r.ServerCreate(seed)
				create(t, req, err)
				p, err := r.ServerMergePatchMap(row.members())
				require.NoError(t, err)
				_, err = r.Update(ctx, p, quarry.ByID(row.ID), quarry.Scope{})
				require.NoError(t, err)
			},
		}
		rows := map[string]wrappedRow{
			"values": {
				Count: sql.NullInt64{Int64: 7, Valid: true}, Name: sql.NullString{Valid: true},
				At: sql.NullTime{Time: time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC), Valid: true}, Live: sql.Null[bool]{Valid: true},
				Ref:   uuid.NullUUID{UUID: uuid.MustParse("0190a5b4-7c1e-7d8a-9b2c-3d4e5f6a7b8c"), Valid: true},
				Price: decimal.NullDecimal{Decimal: decimal.RequireFromString("1.5"), Valid: true}, Unit: sql.NullString{String: "m", Valid: true},
			},
			// A wrapper that is not Valid is NULL whatever value it still
			// carries.
			"nulls": {Count: sql.NullInt64{Int64: 7}, Unit: sql.NullString{String: "m", Valid: true}},
		}
		for name, write := range writes {
			for held, row := range rows {
				t.Run(name+" "+held, func(t *testing.T) {
					row.ID = name + " " + held
					write(t, row)
					want := row
					want.Count.Int64 = 0
					if row.Count.Valid {
						want.Count = row.Count
					}
					read, err := r.Get(ctx, nil, quarry.Key{row.ID}, quarry.Scope{})
					require.NoError(t, err)
					// A driver fills a wrapper itself, in its own time zone.
					read.Item.At.Time = read.Item.At.Time.UTC()
					assert.Equal(t, want, read.Item)
				})
			}
		}
		_, err = r.ServerMergePatchMap(map[string]any{"unit": sql.NullString{}})
		assertCode(t, err, core.CodeOpNotAllowed)
		_, err = r.ValidateOperations([]patch.RawPatchOp{{Op: "replace", Path: "/unit", Value: sql.NullString{}, HasValue: true}})
		assertCode(t, err, core.CodeOpNotAllowed)
	})
}
