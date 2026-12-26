//go:build integration

package quarrypgx_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarrypgx"
	"github.com/ashtonian/quarry/quarrypgx/internal/pgtest"
)

// provenItem is a row of the tables TestCheck_HoldsTheKeyToWhatPostgreSQLVouchesFor
// declares a key of.
type provenItem struct {
	ID string `json:"id" db:"id"`
	At string `json:"at" db:"at"`
}

// Check proves a key by PostgreSQL's unique indexes over plain columns that
// PostgreSQL vouches for: an INCLUDE column is none of the key's, an index
// that is not valid holds nothing over the rows stored, and a NOT NULL added
// NOT VALID leaves the NULLs the table holds. A materialized view's columns
// are never NOT NULL, so its unique index proves none, and an index that tells
// apart two values its column holds equal proves none of the column's.
func TestCheck_HoldsTheKeyToWhatPostgreSQLVouchesFor(t *testing.T) {
	const advice = "; declare a key it holds unique, or UnverifiedKey for a resource that only reads"
	for _, tt := range []struct {
		name string
		ddl  string
		// held are the unique indexes the refusal names; "" for a key the
		// check takes.
		held string
	}{
		{name: "an index with an INCLUDE column", ddl: `CREATE TABLE proven (id text NOT NULL, at text); CREATE UNIQUE INDEX proven_id ON proven (id) INCLUDE (at)`},
		{name: "a deferrable constraint", ddl: `CREATE TABLE proven (id text NOT NULL, at text, CONSTRAINT proven_id UNIQUE (id) DEFERRABLE INITIALLY DEFERRED)`},
		{
			name: "an index no partition holds yet",
			ddl: `CREATE TABLE proven (id text NOT NULL, at text) PARTITION BY LIST (id); CREATE TABLE proven_a PARTITION OF proven FOR VALUES IN ('a');
				CREATE UNIQUE INDEX proven_id ON ONLY proven (id)`,
			held: "proven_id (id) (not a valid index)",
		},
		{
			name: "a NOT NULL that is not valid",
			ddl:  `CREATE TABLE proven (id text CONSTRAINT proven_id UNIQUE, at text); ALTER TABLE proven ADD CONSTRAINT proven_id_held NOT NULL id NOT VALID`,
			held: "proven_id (id) (id may be NULL)",
		},
		{
			name: "a NOT NULL validated since",
			ddl: `CREATE TABLE proven (id text CONSTRAINT proven_id UNIQUE, at text); ALTER TABLE proven ADD CONSTRAINT proven_id_held NOT NULL id NOT VALID;
				ALTER TABLE proven VALIDATE CONSTRAINT proven_id_held`,
		},
		{
			name: "a materialized view",
			ddl:  `CREATE TABLE proven_rows (id text PRIMARY KEY, at text); CREATE MATERIALIZED VIEW proven AS SELECT * FROM proven_rows; CREATE UNIQUE INDEX proven_id ON proven (id)`,
			held: "proven_id (id) (id may be NULL)",
		},
		{name: "citext", ddl: `CREATE EXTENSION IF NOT EXISTS citext SCHEMA public; CREATE TABLE proven (id citext PRIMARY KEY, at text)`},
		{
			name: "a citext column's index as text",
			ddl:  `CREATE EXTENSION IF NOT EXISTS citext SCHEMA public; CREATE TABLE proven (id citext NOT NULL, at text); CREATE UNIQUE INDEX proven_id ON proven (id text_ops)`,
			held: "proven_id (id) (which compares id by a collation of its own, and may hold two rows the column holds equal)",
		},
		{
			name: "a deterministic index of a nondeterministic column",
			ddl: `CREATE COLLATION no_case (provider = icu, locale = 'und-u-ks-level2', deterministic = false);
				CREATE TABLE proven (id text COLLATE no_case NOT NULL, at text); CREATE UNIQUE INDEX proven_id ON proven (id COLLATE "C")`,
			held: "proven_id (id) (which compares id by a collation of its own, and may hold two rows the column holds equal)",
		},
		{
			name: "a nondeterministic index of a deterministic column",
			ddl: `CREATE COLLATION no_case (provider = icu, locale = 'und-u-ks-level2', deterministic = false);
				CREATE TABLE proven (id text NOT NULL, at text); CREATE UNIQUE INDEX proven_id ON proven (id COLLATE no_case)`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pool := pgtest.PostgresPool(t)
			ctx := pgtest.Context(t)
			_, err := pool.Exec(ctx, tt.ddl)
			require.NoError(t, err)
			provider, err := quarrypgx.New(ctx, pool)
			require.NoError(t, err)
			quarry.MustNew[provenItem](provider, "proven")
			err = provider.Check(ctx)
			if tt.held == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, `quarry: proven: declares PrimaryKey("id") (the default), which table proven does not hold: no primary key or unique constraint of its holds (id) unique; it holds `+tt.held+advice)
		})
	}
}
