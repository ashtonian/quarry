//go:build integration

package plans

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

// A relation's statements that read their owners from a query
// (patchsql.RelationOptions.OwnerRows) read no more rows than with the same
// keys bound, planned for the keys they hold and generic: a planner that
// guessed the query's rows at many would read the pair table whole. The query
// reads the keys from a setting, where an earlier statement of a transaction
// can leave them.
func relationWritesOwnersFromSQLReadByKey(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		db := b.DB(t)
		dbtest.Exec(t, db,
			`CREATE TABLE handed_owners (id BIGINT PRIMARY KEY)`,
			`CREATE TABLE handed_targets (id BIGINT PRIMARY KEY)`,
			`CREATE TABLE handed_pairs (owner_id BIGINT NOT NULL, target_id BIGINT NOT NULL, PRIMARY KEY (owner_id, target_id))`,
			`INSERT INTO handed_owners SELECT i FROM generate_series(1, 20000) AS s(i)`,
			`INSERT INTO handed_targets SELECT i FROM generate_series(1, 2000) AS s(i)`,
			`INSERT INTO handed_pairs SELECT i, j FROM generate_series(1, 20000) AS o(i) CROSS JOIN generate_series(1, 5) AS k(j)`,
			`ANALYZE handed_owners`, `ANALYZE handed_targets`, `ANALYZE handed_pairs`)
		b = b.Typed(t, db)
		// The setting is the session's, so every statement runs on one.
		db.SetMaxOpenConns(1)
		dbtest.Exec(t, db, `SELECT set_config('quarry.keys_1', '{17,4242,19999}', false)`)
		const (
			handed     = `SELECT k1 FROM unnest(current_setting('quarry.keys_1', true)::int8[]) AS handed(k1)`
			positioned = `SELECT n - 1, k1 FROM unnest(current_setting('quarry.keys_1', true)::int8[]) WITH ORDINALITY AS handed(k1, n)`
			// Each statement runs as it is explained, so one that runs later
			// finds other pairs than the one before it did.
			rowsToSpare = 30
		)
		keys := []core.Key{{17}, {4242}, {19999}}
		explainer := newExplainer(t, engine, db)
		explainer = explainer.forcingGeneric()
		integer := []core.TypeInfo{{Type: core.FieldTypeInt, NumberKind: reflect.Int64}}
		for _, guarded := range []bool{false, true} {
			rel := &core.RelationSchema{
				Kind: core.ManyToMany, JoinTable: "handed_pairs", SourceColumns: []string{"owner_id"}, TargetColumns: []string{"target_id"},
				SourceTypes: integer, TargetTypes: integer,
			}
			var opts patchsql.RelationOptions
			if guarded {
				rel.TargetTable, rel.TargetKeys = "handed_targets", []string{"id"}
				opts.Owner = patchsql.RelationOwner{Table: "handed_owners", Key: []string{"id"}}
				opts.TargetVisible = func(string, func(any) string) (string, error) { return "", nil }
			}
			op := patch.RelationPatchOp{Field: "targets", Schema: rel, Verb: patch.RelationVerbReplace, Values: []any{1, 2, 900}}
			bound, err := patchsql.RenderRelationOp(op, b.Dialect, keys, opts)
			require.NoError(t, err)
			pairs := patch.RelationPairs{Field: "targets", Schema: rel, Owners: keys, Targets: [][]any{{3}, nil, {901, 902}}}
			boundPairs, err := patchsql.RenderRelationPairs(pairs, b.Dialect, opts)
			require.NoError(t, err)

			opts.OwnerRows = handed
			read, err := patchsql.RenderRelationOp(op, b.Dialect, nil, opts)
			require.NoError(t, err)
			opts.OwnerRows, pairs.Owners = positioned, nil
			readPairs, err := patchsql.RenderRelationPairs(pairs, b.Dialect, opts)
			require.NoError(t, err)
			for _, stmt := range []struct {
				name        string
				bound, read patchsql.RelationStatement
			}{{"delete", bound[0], read[0]}, {"insert", bound[1], read[1]}, {"pairs", boundPairs, readPairs}} {
				label := fmt.Sprintf("%s, guarded %t", stmt.name, guarded)
				budgets := map[string]float64{}
				for kind, plan := range explainer.plans(t, stmt.bound.SQL, stmt.bound.Args) {
					budgets[kind] = plan.read + rowsToSpare
				}
				for kind, plan := range explainer.plans(t, stmt.read.SQL, stmt.read.Args) {
					explainer.keep(t, label, stmt.name, kind, plan)
					require.Contains(t, budgets, kind, label)
					assert.LessOrEqual(t, plan.read, budgets[kind], "%s, %s: reads more rows than with its keys bound\n%s", label, kind, plan.text)
				}
			}
		}
	})
}

// A replace of many owners' own targets (patchsql.RenderRelationReplacePairs)
// finds its owners' pairs by their key and reads no others, and compares them
// with the pairs given by hashing those: 200 owners of 50 targets took
// CockroachDB 20 seconds where it compared each with every one.
func relationWritesReplacePairsReadsItsOwnersPairs(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		const (
			owners      = 20000
			pairsEach   = 5
			targets     = 2000
			replaced    = 50
			targetsEach = 50
		)
		db := b.DB(t)
		series := func(n int) string {
			query := fmt.Sprintf("WITH RECURSIVE s(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM s WHERE i < %d) ", n)
			return query
		}
		dbtest.Exec(t, db,
			`CREATE TABLE replaced_owners (id BIGINT PRIMARY KEY)`,
			`CREATE TABLE replaced_targets (id BIGINT PRIMARY KEY)`,
			`CREATE TABLE replaced_pairs (owner_id BIGINT NOT NULL, target_id BIGINT NOT NULL, PRIMARY KEY (owner_id, target_id))`,
			`INSERT INTO replaced_owners `+series(owners)+`SELECT i FROM s`,
			`INSERT INTO replaced_targets `+series(targets)+`SELECT i FROM s`,
			`INSERT INTO replaced_pairs `+series(pairsEach)+`SELECT o.id, s.i FROM replaced_owners o CROSS JOIN s`,
			`ANALYZE replaced_owners`, `ANALYZE replaced_targets`, `ANALYZE replaced_pairs`)
		b = b.Typed(t, db)
		integer := []core.TypeInfo{{Type: core.FieldTypeInt, NumberKind: reflect.Int64}}
		explainer := newExplainer(t, engine, db)
		for _, guarded := range []bool{false, true} {
			rel := &core.RelationSchema{
				Kind: core.ManyToMany, JoinTable: "replaced_pairs", SourceColumns: []string{"owner_id"}, TargetColumns: []string{"target_id"},
				SourceTypes: integer, TargetTypes: integer,
			}
			var opts patchsql.RelationOptions
			if guarded {
				rel.TargetTable, rel.TargetKeys = "replaced_targets", []string{"id"}
				opts.Owner = patchsql.RelationOwner{Table: "replaced_owners", Key: []string{"id"}}
				opts.TargetVisible = func(string, func(any) string) (string, error) { return "", nil }
			}
			pairs := patch.RelationPairs{Field: "targets", Schema: rel}
			for i := range replaced {
				own := make([]any, targetsEach)
				for j := range own {
					own[j] = 2 + (i+j)%1900
				}
				pairs.Owners, pairs.Targets = append(pairs.Owners, core.Key{1 + i*97}), append(pairs.Targets, own)
			}
			statements, err := patchsql.RenderRelationReplacePairs(pairs, b.Dialect, opts)
			require.NoError(t, err)
			require.Len(t, statements, 2)
			budget := float64(replaced * pairsEach)
			if guarded {
				// The target rows may be read whole, once to see each and once to
				// name it.
				budget += 2 * (targets + replaced*targetsEach)
			}
			for kind, plan := range explainer.plans(t, statements[0].SQL, statements[0].Args) {
				label := fmt.Sprintf("replaced pairs, guarded %t, %s", guarded, kind)
				explainer.keep(t, label, "delete", kind, plan)
				assert.LessOrEqual(t, plan.read, budget, "%s: reads more than its owners' pairs\n%s", label, plan.text)
				assert.NotContains(t, plan.text, "cross join", "%s: compares every pair with every one given", label)
				if engine.Kind == kit.SQLite {
					assert.Contains(t, plan.text, "SEARCH pairs__ USING COVERING INDEX sqlite_autoindex_replaced_pairs_1 (owner_id=?)", label)
				}
			}
		}
	})
}
