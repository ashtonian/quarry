//go:build unit

package patchsql_test

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
)

func TestRender_ChangePredicate(t *testing.T) {
	stamps := []patch.ComposeOption{patch.WithAutoTimestampSQL("updated_at", "NOW()"), patch.WithIncrement("version")}
	for _, tc := range []struct {
		name     string
		dialect  filtersql.Dialect
		patch    string
		set, cmp string
	}{
		{"text and an integer, postgres", filtersql.Postgres(filtersql.PostgresConfig{}), `{"name":"n","rank":2}`,
			`"name" = $1, "rank" = $2, "updated_at" = NOW(), "version" = "version" + 1`,
			`(("name" IS DISTINCT FROM $1 OR "name"::text COLLATE "C" IS DISTINCT FROM ($1)::text) OR ("rank" IS DISTINCT FROM $2 OR "rank"::text COLLATE "C" IS DISTINCT FROM ($2)::text))`},
		{"text and an integer, sqlite", filtersql.SQLite(), `{"name":"n","rank":2}`,
			`"name" = ?1, "rank" = ?2, "updated_at" = NOW(), "version" = "version" + 1`,
			`("name" COLLATE BINARY IS NOT ?1 OR "rank" COLLATE BINARY IS NOT ?2)`},
		{"a clear to NULL", filtersql.Postgres(filtersql.PostgresConfig{}), `{"name":null}`,
			`"name" = NULL, "updated_at" = NOW(), "version" = "version" + 1`,
			`("name" IS NOT NULL)`},
		{"a decimal, postgres", filtersql.Postgres(filtersql.PostgresConfig{}), `{"price":"1.50"}`,
			`"price" = $1, "updated_at" = NOW(), "version" = "version" + 1`,
			`("price" IS DISTINCT FROM $1)`},
		{"a declared json column, postgres", filtersql.Postgres(filtersql.PostgresConfig{}), `[{"op":"replace","path":"/raw","value":{"a":1}}]`,
			`"raw" = $1, "updated_at" = NOW(), "version" = "version" + 1`,
			`("raw"::jsonb::text COLLATE "C" IS DISTINCT FROM ((CASE WHEN false THEN "raw" ELSE $1 END))::json::jsonb::text)`},
		{"a document, postgres", filtersql.Postgres(filtersql.PostgresConfig{}), `[{"op":"replace","path":"/doc","value":{"a":1}}]`,
			`"doc" = $1, "updated_at" = NOW(), "version" = "version" + 1`,
			`("doc"::jsonb::text COLLATE "C" IS DISTINCT FROM ((CASE WHEN false THEN "doc" ELSE $1 END))::json::jsonb::text)`},
		{"a merge, postgres", filtersql.Postgres(filtersql.PostgresConfig{}), `{"doc":{"a":1}}`,
			`"doc" = (COALESCE(jsonb_path_query_first("doc"::jsonb, 'strict $ ? (@.type() == "object")'), '{}'::jsonb) || $1::jsonb), "updated_at" = NOW(), "version" = "version" + 1`,
			`("doc"::jsonb::text COLLATE "C" IS DISTINCT FROM ((COALESCE(jsonb_path_query_first("doc"::jsonb, 'strict $ ? (@.type() == "object")'), '{}'::jsonb) || $1::jsonb))::json::jsonb::text)`},
		{"an append, postgres", filtersql.Postgres(filtersql.PostgresConfig{}), `[{"op":"array_append","path":"/tags","value":"x"}]`,
			`"tags" = array_append(COALESCE("tags", '{}'), $1), "updated_at" = NOW(), "version" = "version" + 1`,
			`(("tags" IS DISTINCT FROM array_append(COALESCE("tags", '{}'), $1) OR "tags"::text COLLATE "C" IS DISTINCT FROM (array_append(COALESCE("tags", '{}'), $1))::text))`},
		{"a merge, sqlite", filtersql.SQLite(), `{"doc":{"a":1}}`,
			`"doc" = parse_canonical(json_patch(COALESCE("doc", '{}'), ?1), 'document'), "updated_at" = NOW(), "version" = "version" + 1`,
			`(("doc" COLLATE BINARY IS NOT json_patch(COALESCE("doc", '{}'), ?1) AND ` +
				`parse_canonical("doc", 'document') IS NOT parse_canonical(json_patch(COALESCE("doc", '{}'), ?1), 'document')))`},
		{"a timestamp and a decimal, sqlite", filtersql.SQLite(), `{"at":"2026-01-01T00:00:00Z","price":"1.50"}`,
			`"at" = ?1, "price" = ?2, "updated_at" = NOW(), "version" = "version" + 1`,
			`(("at" COLLATE BINARY IS NOT ?1 AND parse_canonical("at", 'timestamp') IS NOT parse_canonical(?1, 'timestamp')) OR ` +
				`("price" COLLATE BINARY IS NOT ?2 AND parse_canonical("price", 'decimal') IS NOT parse_canonical(?2, 'decimal')))`},
		{"a declared json column and an array, sqlite", filtersql.SQLite(), `[{"op":"replace","path":"/raw","value":{"a":1}},{"op":"replace","path":"/tags","value":["x"]}]`,
			`"raw" = ?1, "tags" = ?2, "updated_at" = NOW(), "version" = "version" + 1`,
			`(("raw" COLLATE BINARY IS NOT ?1 AND parse_canonical("raw", 'document') IS NOT parse_canonical(?1, 'document')) OR ` +
				`("tags" COLLATE BINARY IS NOT ?2 AND parse_canonical("tags", 'array:string') IS NOT parse_canonical(?2, 'array:string')))`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := patchtest.Render(patchtest.ChangePatch(t, tc.patch), tc.dialect, stamps, patchsql.WithChangePredicate())
			require.NoError(t, err)
			assert.Equal(t, tc.set, res.SetClause)
			assert.Equal(t, tc.cmp, res.ChangePredicate)
		})
	}
}

var placeholderRe = regexp.MustCompile(`[$?][0-9]+`)

// The predicate reuses the SET clause's placeholders, offset or not, and
// binds no argument of its own.
func TestRender_ChangePredicateReusesPlaceholders(t *testing.T) {
	p := patchtest.ChangePatch(t, `{"name":"n","rank":2,"doc":{"a":{"b":1},"c":null},"tags":["x"]}`)
	for _, d := range []filtersql.Dialect{filtersql.Postgres(filtersql.PostgresConfig{}), filtersql.SQLite()} {
		for _, start := range []int{0, 4} {
			plain, err := patchtest.Render(p, d, nil, patchsql.WithStartParam(start))
			require.NoError(t, err)
			res, err := patchtest.Render(p, d, nil, patchsql.WithStartParam(start), patchsql.WithChangePredicate())
			require.NoError(t, err)
			assert.Equal(t, plain.SetClause, res.SetClause)
			assert.Equal(t, plain.Args, res.Args)
			assert.Equal(t, plain.ParamCount, res.ParamCount)

			set := map[string]bool{}
			for _, ph := range placeholderRe.FindAllString(res.SetClause, -1) {
				set[ph] = true
			}
			used := placeholderRe.FindAllString(res.ChangePredicate, -1)
			require.NotEmpty(t, used, res.ChangePredicate)
			for _, ph := range used {
				assert.True(t, set[ph], "%s %s is not one of the SET clause's: %s", d.Name(), ph, res.SetClause)
			}
		}
	}
}

func TestRender_ChangePredicateIsOptIn(t *testing.T) {
	p := patchtest.ChangePatch(t, `{"name":"n"}`)
	res, err := patchtest.Render(p, filtersql.Postgres(filtersql.PostgresConfig{}), nil)
	require.NoError(t, err)
	assert.Empty(t, res.ChangePredicate)

	server := patchtest.ChangePatch(t, `{"version":3}`)
	res, err = patchtest.Render(server, filtersql.Postgres(filtersql.PostgresConfig{}), []patch.ComposeOption{patch.WithIncrement("version")}, patchsql.WithChangePredicate())
	require.NoError(t, err)
	assert.Empty(t, res.SetClause)
	assert.Empty(t, res.ChangePredicate, "a patch of server columns alone assigns nothing to compare")
}
