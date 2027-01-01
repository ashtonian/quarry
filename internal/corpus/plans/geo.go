//go:build integration

package plans

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/filter/filtertest"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
)

// pointIndexes are the indexes docs/operations/indexes.md advises for a
// JSONB point: the geography `$near` measures on, and the geometry
// `$within` and `$intersects` compare. Neither fails a write of a point
// whose member is no number.
func pointIndexes(table, column string) []string {
	coordinate := func(member string) string {
		expression := `CASE WHEN jsonb_path_exists(` + column + `->'` + member + `', 'strict $.double()', '{}', true) THEN (` + column + `->>'` + member + `')::float8
       WHEN (` + column + `->>'` + member + `') ~* '^[ \t\n\v\f\r]*[+-]?(nan(\([0-9a-z_]*\))?|inf(inity)?)[ \t\n\v\f\r]*$' THEN 'NaN'::float8 END`
		return expression
	}
	point := "ST_SetSRID(ST_MakePoint(" + coordinate("lon") + ", " + coordinate("lat") + "), 4326)"
	statements := []string{
		"CREATE INDEX " + table + "_near ON " + table + " USING GIST ((" + point + "::geography))",
		"CREATE INDEX " + table + "_shape ON " + table + " USING GIST ((" + point + "))",
	}
	return statements
}

// The advised indexes serve a JSONB point's filters, with custom and with
// generic plans, over a table that holds points with no coordinate and with
// NaN, and answer as a scan does.
func geoPointIndexes(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		_, db := b.Open(t)
		schema, err := filtertest.GeoSchema()
		require.NoError(t, err)
		table := kit.SchemaTable(schema)
		b.Load(t, db, table, kit.RecordRows(t, table, filtertest.GeoRecords()))
		statements := append([]string{
			"INSERT INTO " + table.Name + ` (id, loc) SELECT 'grid ' || n, jsonb_build_object('lat', n % 180 - 90, 'lon', n / 180 * 3 - 180) FROM generate_series(1, 20000) AS n`,
			"INSERT INTO " + table.Name + ` (id, loc) SELECT 'bad ' || n, jsonb_build_object('lat', (ARRAY['"north"', '"NaN"', 'true', '"-inf"', '1e999'])[1 + n % 5]::jsonb, 'lon', 10) FROM generate_series(1, 1000) AS n`,
		}, pointIndexes(table.Name, "loc")...)
		dbtest.Exec(t, db, append(statements, analyzeStatement(b.Engine, table.Name))...)
		custom := newExplainer(t, engine, db)
		for _, st := range []struct{ name, filter, index string }{
			{"near", `{"loc":{"$near":{"lat":10,"lon":10,"distance":"50km"}}}`, "_near"},
			{"box", `{"loc":{"$within":{"top_left":{"lat":12,"lon":8},"bottom_right":{"lat":8,"lon":12}}}}`, "_shape"},
			{"polygon", `{"loc":{"$intersects":{"points":[{"lat":8,"lon":8},{"lat":12,"lon":8},{"lat":12,"lon":12}]}}}`, "_shape"},
		} {
			t.Run(st.name, func(t *testing.T) {
				ast, err := filter.NewFilterParser(schema, nil).Parse(st.filter)
				require.NoError(t, err)
				res, err := filtersql.NewSQLBuilder(schema, b.Dialect).Build(ast)
				require.NoError(t, err)
				query := "SELECT id FROM " + table.Name + " WHERE " + res.Where
				budget := wlBudget{indexes: []string{table.Name + st.index}, estimates: "PostGIS estimates a filter on an expression by a constant"}
				for mode, x := range map[string]wlExplainer{"auto": custom, "generic": custom.forcingGeneric()} {
					for kind, plan := range x.plans(t, query, res.Args) {
						label := mode + "-" + kind
						x.keep(t, t.Name(), st.name, label, plan)
						budget.judge(t, label, plan)
					}
				}
				indexed := dbtest.QueryRows[string](t, db, query, res.Args...)
				// No index serves a condition inside a CASE.
				scanned := dbtest.QueryRows[string](t, db, "SELECT id FROM "+table.Name+" WHERE CASE WHEN "+res.Where+" THEN true ELSE false END", res.Args...)
				assert.NotEmpty(t, indexed)
				assert.ElementsMatch(t, scanned, indexed)
			})
		}
	}, kit.OnPostGIS())
}
