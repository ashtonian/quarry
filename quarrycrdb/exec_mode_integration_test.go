//go:build integration

package quarrycrdb_test

import (
	"maps"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/patchtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/patch/patchsql"
	"github.com/ashtonian/quarry/quarrycrdb"
	"github.com/ashtonian/quarry/quarrycrdb/internal/crdbtest"
	"github.com/ashtonian/quarry/quarryplan"
)

// person is a row of the columns whose parameters CockroachDB cannot type
// itself in some execution mode: a CITEXT name, a code, a nick and a stamp of
// domains, over STRING, CITEXT and TIMESTAMPTZ, and CITEXT[] tags; and of an
// enum mood, which it types, and which a parameter typed as STRING could not be
// written to.
type person struct {
	ID       string     `json:"id"        db:"id"        quarry:"filter,sort"`
	Name     string     `json:"name"      db:"name"      quarry:"filter,sort,patch" filter_ops:"eq,ne,in,nin,like,ilike,contains"`
	Code     string     `json:"code"      db:"code"      quarry:"filter,sort,patch"`
	Nick     string     `json:"nick"      db:"nick"      quarry:"filter,sort,patch" filter_ops:"eq,ne,gt,gte,lt,lte,in,nin,like,ilike,contains"`
	Tags     []string   `json:"tags"      db:"tags"      quarry:"filter,patch"`
	Mood     string     `json:"mood"      db:"mood"      quarry:"filter,sort,patch" storage:"enum" enum:"sad,ok,happy"`
	MentorID *string    `json:"mentor_id" db:"mentor_id" quarry:"filter"`
	SeenAt   *time.Time `json:"seen_at"   db:"seen_at"`
}

// handle is a person's handle, keyed by a CITEXT column.
type handle struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	PersonID string `json:"person_id" db:"person_id" quarry:"filter"`
	Note     string `json:"note"      db:"note"      quarry:"patch"`
}

// execModes are pgx's query execution modes, by name.
func execModes() map[string]pgx.QueryExecMode {
	modes := map[string]pgx.QueryExecMode{
		"cache statement": pgx.QueryExecModeCacheStatement,
		"cache describe":  pgx.QueryExecModeCacheDescribe,
		"describe exec":   pgx.QueryExecModeDescribeExec,
		"exec":            pgx.QueryExecModeExec,
		"simple protocol": pgx.QueryExecModeSimpleProtocol,
	}
	return modes
}

// people is a fresh schema holding three people, each the next one's
// mentor, and two handles, and its pool config.
func people(t *testing.T) *pgxpool.Config {
	t.Helper()
	config := crdbtest.PoolConfig(t)
	pool, err := pgxpool.NewWithConfig(crdbtest.Context(t), config.Copy())
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	for _, stmt := range []string{
		`CREATE DOMAIN short_code AS STRING CHECK (length(VALUE) <= 8)`,
		`CREATE DOMAIN nick_ci AS CITEXT CHECK (VALUE <> '')`,
		`CREATE DOMAIN seen_stamp AS TIMESTAMPTZ`,
		`CREATE TYPE mood AS ENUM ('sad', 'ok', 'happy')`,
		`CREATE TABLE people (id STRING PRIMARY KEY, name CITEXT NOT NULL, code short_code NOT NULL,
			nick nick_ci NOT NULL, tags CITEXT[] NOT NULL, mood mood NOT NULL, mentor_id STRING, seen_at seen_stamp)`,
		`INSERT INTO people VALUES
			('a', 'Bob', 'x1', 'Bee', '{Bob,x}'::CITEXT[], 'happy', NULL, NULL),
			('b', 'Carol', 'x2', 'cat', '{carol}'::CITEXT[], 'ok', 'a', NULL),
			('c', 'dave', 'x3', 'DOG', '{}'::CITEXT[], 'sad', 'b', NULL)`,
		`CREATE TABLE handles (id CITEXT PRIMARY KEY, person_id STRING NOT NULL, note STRING NOT NULL DEFAULT '',
			INDEX (person_id))`,
		`INSERT INTO handles VALUES ('bob-h', 'a', ''), ('Carol-H', 'b', '')`,
	} {
		_, err = pool.Exec(crdbtest.Context(t), stmt)
		require.NoError(t, err, stmt)
	}
	return config
}

// listIDs lists r's rows for the query's values, every page of it, and
// returns their ids in the order the pages hold them.
func listIDs(t *testing.T, r *quarry.Resource[person], query url.Values) []string {
	t.Helper()
	values := maps.Clone(query)
	var ids []string
	for {
		req, err := r.Table().ParseList(values)
		require.NoError(t, err)
		page, err := r.List(crdbtest.Context(t), req, quarry.Scope{})
		require.NoError(t, err)
		for _, p := range page.Items {
			ids = append(ids, p.ID)
		}
		if !page.PageInfo.HasNextPage {
			return ids
		}
		values.Set(filter.ParamCursor, string(page.PageInfo.EndCursor))
	}
}

// countRows runs stmt on pool and counts the rows it returns.
func countRows(t *testing.T, pool *pgxpool.Pool, stmt quarryplan.Statement) int {
	t.Helper()
	rows, err := pool.Query(crdbtest.Context(t), stmt.SQL, stmt.Args...)
	require.NoError(t, err)
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
	}
	require.NoError(t, rows.Err())
	return n
}

// mergePatch is body parsed as r's merge patch.
func mergePatch[T any](t *testing.T, r *quarry.Resource[T], body string) *quarry.RowUpdate {
	t.Helper()
	parsed, err := r.Table().ParseMergePatch([]byte(body))
	require.NoError(t, err)
	update := &quarry.RowUpdate{Patch: parsed}
	return update
}

// A SQL builder on a resource whose tables no catalog check has read is
// refused with ErrCatalogUnchecked, which names Provider.Check, rather than
// building statements whose parameters CockroachDB would type itself. Once
// Check has read the tables, the same call builds the typed statements,
// which run under the simple protocol, where an untyped CITEXT array
// compared or written fails. A resource a model binds since, related to a
// table no check has read, is refused until Check reads it.
func TestBuilders_RefuseTablesNoCheckHasRead(t *testing.T) {
	config := people(t)
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	pool, err := pgxpool.NewWithConfig(crdbtest.Context(t), config)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	p, _ := crdbtest.ProviderOn(t, pool)
	r := quarry.MustNew[person](p, "people")
	req, err := r.Table().ParseList(url.Values{filter.ParamFilter: {`{"name":{"$in":["bob","CAROL"]}}`}})
	require.NoError(t, err)
	tags := mergePatch(t, r, `{"tags":["Bob","x"]}`)
	tags.Key = quarry.Key{"a"}
	// Each builder's statements, which select or write the rows wanted.
	builders := map[string]struct {
		build func() ([]quarryplan.Statement, error)
		want  int
	}{
		"quarryplan.List": {func() ([]quarryplan.Statement, error) {
			plan, err := quarryplan.List(r.Table(), req, quarry.Scope{})
			if err != nil {
				return nil, err
			}
			statements := []quarryplan.Statement{plan.Page}
			return statements, nil
		}, 2},
		"quarryplan.Update": {func() ([]quarryplan.Statement, error) {
			plan, err := quarryplan.Update(r.Table(), tags.Patch, quarry.ByID("a"), quarry.Scope{})
			if err != nil {
				return nil, err
			}
			// One key's update locks no row first, so its owner statement
			// binds no locked keys.
			owner, err := plan.Owner(nil)
			if err != nil {
				return nil, err
			}
			require.NotNil(t, owner)
			statements := []quarryplan.Statement{*owner}
			return statements, nil
		}, 1},
		"quarryplan.UpdateBatch": {func() ([]quarryplan.Statement, error) {
			plan, err := quarryplan.UpdateBatch(r.Table(), []quarry.RowUpdate{*tags}, quarry.Scope{})
			if err != nil {
				return nil, err
			}
			require.Len(t, plan.Chunks, 1)
			require.NotNil(t, plan.Chunks[0].Owner)
			statements := []quarryplan.Statement{*plan.Chunks[0].Owner}
			return statements, nil
		}, 1},
		"ListQuery": {func() ([]quarryplan.Statement, error) {
			_, err := quarryplan.ListQuery(r.Table())
			return nil, err
		}, 0},
	}
	for name, b := range builders {
		_, err := b.build()
		require.ErrorIs(t, err, quarry.ErrCatalogUnchecked, name)
		require.ErrorContains(t, err, "quarry: people: table people: not yet read by a catalog check: call Provider.Check, naming any table no resource names, before building statements", name)
	}

	require.NoError(t, p.Check(crdbtest.Context(t)))
	for name, b := range builders {
		statements, err := b.build()
		require.NoError(t, err, name)
		for _, stmt := range statements {
			assert.Equal(t, b.want, countRows(t, pool, stmt), "%s: %s", name, stmt.SQL)
		}
	}
	list, err := builders["quarryplan.List"].build()
	require.NoError(t, err)
	assert.Contains(t, list[0].SQL, "::CITEXT[]", "the $in is typed")

	peopleDef := quarry.MustDefine[person]("people")
	model := quarry.MustModel(quarry.Related(peopleDef, "handles", quarry.HasMany(quarry.MustDefine[handle]("handles"), "person_id", quarry.Indexed(), quarry.OnDelete(quarry.Orphan))))
	bound := quarrytest.BindModel(t, model, p)
	related := quarry.Of(bound, peopleDef)
	relatedReq, err := related.Table().ParseList(url.Values{filter.ParamFilter: {`{"name":{"$in":["bob","CAROL"]}}`}})
	require.NoError(t, err)
	_, err = quarryplan.List(related.Table(), relatedReq, quarry.Scope{})
	require.ErrorIs(t, err, quarry.ErrCatalogUnchecked)
	require.ErrorContains(t, err, "quarry: people: table handles: not yet read by a catalog check")
	require.NoError(t, p.Check(crdbtest.Context(t)))
	_, err = quarryplan.List(related.Table(), relatedReq, quarry.Scope{})
	require.NoError(t, err)
}

// A CockroachDB dialect an application renders for itself renders, without a
// catalog, what needs no column's type: a scalar comparison, which runs.
// What does need one it refuses with ErrCatalogUnchecked, rather than bind
// a parameter CockroachDB would type itself: a CITEXT $in, a write to a
// domain-typed column and an append to a CITEXT[] column. Typed by the
// catalog ReadCatalog reads, it renders each cast, and each runs under the
// simple protocol, where pgx writes an array's literal as an untyped
// string.
func TestCockroachDialect_RendersWhatNeedsAColumnsTypeOnlyByACatalog(t *testing.T) {
	config := people(t)
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	pool, err := pgxpool.NewWithConfig(crdbtest.Context(t), config)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	g := core.NewSchemaGenerator(core.WithSQLTableName("people"))
	filters, err := filter.GenerateFilterSchema[person](g)
	require.NoError(t, err)
	patches, err := patch.GeneratePatchSchema[person](g)
	require.NoError(t, err)
	where := func(t *testing.T, d filtersql.Dialect, query string) (*filter.SQLResult, error) {
		t.Helper()
		ast, err := filter.NewFilterParser(filters, nil).Parse(query)
		require.NoError(t, err)
		built, err := filtersql.NewSQLBuilder(filters, d).Build(ast)
		return built, err
	}
	set := func(t *testing.T, d filtersql.Dialect, body string) (*patchsql.Result, error) {
		t.Helper()
		parsed, err := patch.NewParser(patches, nil).Parse([]byte(body))
		require.NoError(t, err)
		built, err := patchtest.Render(parsed, d, nil, patchsql.WithTable("people"))
		return built, err
	}
	selected := func(t *testing.T, res *filter.SQLResult) int {
		t.Helper()
		stmt := quarryplan.Statement{SQL: "SELECT id FROM people WHERE " + res.Where, Args: res.Args}
		rows := countRows(t, pool, stmt)
		return rows
	}
	written := func(t *testing.T, res *patchsql.Result) int64 {
		t.Helper()
		tag, err := pool.Exec(crdbtest.Context(t), "UPDATE people SET "+res.SetClause+" WHERE id = 'a'", res.Args...)
		require.NoError(t, err)
		rows := tag.RowsAffected()
		return rows
	}
	const (
		citextIn     = `{"name":{"$in":["bob","CAROL"]}}`
		domainWrite  = `[{"op":"replace","path":"/code","value":"x1"}]`
		citextAppend = `[{"op":"array_append","path":"/tags","value":"Y"}]`
	)

	untyped := filtersql.Cockroach(filtersql.CockroachConfig{})
	scalar, err := where(t, untyped, `{"name":"BOB"}`)
	require.NoError(t, err)
	assert.Equal(t, 1, selected(t, scalar), "a CITEXT column compared with one value")
	seen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	_, err = pool.Exec(crdbtest.Context(t), "UPDATE people SET seen_at = $1 WHERE id = 'b'", seen)
	require.NoError(t, err)
	seenAt := &filter.FieldSchema{ExternalName: "seen_at", Table: "people", Column: "seen_at", DataType: core.FieldTypeTimestamp}
	times, err := filtersql.NewSQLBuilder(filters, untyped).Build(&filter.FilterAST{Root: &filter.FilterNode{
		Field: seenAt, Op: filter.OpIn, Value: []any{seen.Format(time.RFC3339), seen.Add(time.Hour).Format(time.RFC3339)},
	}})
	require.NoError(t, err, "a set no CITEXT column can hold needs no catalog")
	assert.Equal(t, 1, selected(t, times))
	_, err = where(t, untyped, citextIn)
	require.ErrorIs(t, err, quarry.ErrCatalogUnchecked)
	require.ErrorContains(t, err, "field name: table people: not yet read by a catalog check")
	_, err = set(t, untyped, domainWrite)
	require.ErrorIs(t, err, quarry.ErrCatalogUnchecked)
	require.ErrorContains(t, err, "column code: table people: not yet read by a catalog check")
	_, err = set(t, untyped, citextAppend)
	require.ErrorIs(t, err, quarry.ErrCatalogUnchecked)
	require.ErrorContains(t, err, "column tags: table people: not yet read by a catalog check")

	catalog, err := quarrycrdb.ReadCatalog(crdbtest.Context(t), pool, "people", "absent")
	require.NoError(t, err)
	assert.NotContains(t, catalog, "absent", "a table the search path finds none of")
	typed := untyped.WithCatalog(catalog)
	in, err := where(t, typed, citextIn)
	require.NoError(t, err)
	assert.Contains(t, in.Where, "::CITEXT[]")
	assert.Equal(t, 2, selected(t, in), "the $in compares as CITEXT")
	domain, err := set(t, typed, domainWrite)
	require.NoError(t, err)
	assert.Contains(t, domain.SetClause, "::text", "the domain's base type")
	assert.Equal(t, int64(1), written(t, domain))
	appended, err := set(t, typed, citextAppend)
	require.NoError(t, err)
	assert.Contains(t, appended.SetClause, "::CITEXT[]")
	assert.Equal(t, int64(1), written(t, appended))
}

// CITEXT columns, scalar and array, a domain-typed one and an enum,
// filtered, sought and written in every pgx execution mode, directly,
// through a relation and through one to the table itself, which reads the
// target under an alias. CockroachDB v26.4 types none of these parameters
// itself in every mode: under the simple protocol pgx writes an array's
// literal into the statement as an untyped string ('{bob,CAROL}'), which
// CockroachDB does not type as CITEXT[]; in the other modes it types a parameter assigned to a domain
// column (SET code = $1) as the domain, and reads a domain parameter in no
// format pgx sends. The provider types each from the catalog its check
// read: a request's, which runs before it compiles, or Provider.Check's,
// before a statement is built. The catalog tells it a CITEXT[] column
// apart too, which CockroachDB appends to through no function in any mode.
func TestEveryExecMode_CitextAndDomainColumns(t *testing.T) {
	config := people(t)
	lists := []struct {
		name   string
		values url.Values
		want   []string
	}{
		{"citext $eq", url.Values{filter.ParamFilter: {`{"name":"BOB"}`}}, []string{"a"}},
		{"citext $in", url.Values{filter.ParamFilter: {`{"name":{"$in":["bob","CAROL"]}}`}}, []string{"a", "b"}},
		{"citext $nin", url.Values{filter.ParamFilter: {`{"name":{"$nin":["BOB"]}}`}}, []string{"b", "c"}},
		{"citext $like", url.Values{filter.ParamFilter: {`{"name":{"$like":"bo_"}}`}}, []string{"a"}},
		{"citext $contains", url.Values{filter.ParamFilter: {`{"name":{"$contains":"ARO"}}`}}, []string{"b"}},
		{"citext $contains of a wildcard", url.Values{filter.ParamFilter: {`{"name":{"$contains":"%"}}`}}, nil},
		{"citext seek", url.Values{filter.ParamSort: {"name"}, filter.ParamPageSize: {"1"}}, []string{"a", "b", "c"}},
		{"citext array $contains", url.Values{filter.ParamFilter: {`{"tags":{"$contains":["BOB"]}}`}}, []string{"a"}},
		{"citext array element $in", url.Values{filter.ParamFilter: {`{"tags":{"$some":{"$in":["BOB","CAROL"]}}}`}}, []string{"a", "b"}},
		{"domain $eq", url.Values{filter.ParamFilter: {`{"code":"x1"}`}}, []string{"a"}},
		{"domain $in", url.Values{filter.ParamFilter: {`{"code":{"$in":["x1","x2"]}}`}}, []string{"a", "b"}},
		{"citext domain $eq", url.Values{filter.ParamFilter: {`{"nick":"CAT"}`}}, []string{"b"}},
		{"citext domain $ne", url.Values{filter.ParamFilter: {`{"nick":{"$ne":"CAT"}}`}}, []string{"a", "c"}},
		{"citext domain $in", url.Values{filter.ParamFilter: {`{"nick":{"$in":["BEE","CAT"]}}`}}, []string{"a", "b"}},
		{"citext domain $gt", url.Values{filter.ParamFilter: {`{"nick":{"$gt":"DOG"}}`}}, []string{"b"}},
		{"citext domain $gte", url.Values{filter.ParamFilter: {`{"nick":{"$gte":"DOG"}}`}}, []string{"b", "c"}},
		{"citext domain $lt", url.Values{filter.ParamFilter: {`{"nick":{"$lt":"DOG"}}`}}, []string{"a"}},
		{"citext domain $lte", url.Values{filter.ParamFilter: {`{"nick":{"$lte":"DOG"}}`}}, []string{"a", "c"}},
		{"citext domain $nin", url.Values{filter.ParamFilter: {`{"nick":{"$nin":["BEE","CAT"]}}`}}, []string{"c"}},
		{"citext domain $like", url.Values{filter.ParamFilter: {`{"nick":{"$like":"ca%"}}`}}, []string{"b"}},
		{"citext domain $contains", url.Values{filter.ParamFilter: {`{"nick":{"$contains":"at"}}`}}, []string{"b"}},
		{"citext domain $contains of a wildcard", url.Values{filter.ParamFilter: {`{"nick":{"$contains":"%"}}`}}, nil},
		{"citext domain $ilike", url.Values{filter.ParamFilter: {`{"nick":{"$ilike":"ca%"}}`}}, []string{"b"}},
		{"citext domain seek", url.Values{filter.ParamSort: {"nick"}, filter.ParamPageSize: {"1"}}, []string{"a", "c", "b"}},
		{"citext domain $eq through an aliased relation", url.Values{filter.ParamFilter: {`{"mentor":{"$is":{"nick":"BEE"}}}`}}, []string{"b"}},
		{"domain seek", url.Values{filter.ParamSort: {"-code"}, filter.ParamPageSize: {"1"}}, []string{"c", "b", "a"}},
		{"enum $in", url.Values{filter.ParamFilter: {`{"mood":{"$in":["ok","sad"]}}`}}, []string{"b", "c"}},
		{"enum seek", url.Values{filter.ParamSort: {"mood"}, filter.ParamPageSize: {"1"}}, []string{"c", "b", "a"}},
		{"citext $in through a relation", url.Values{filter.ParamFilter: {`{"handles":{"$some":{"id":{"$in":["BOB-H"]}}}}`}}, []string{"a"}},
		{"citext $in through an aliased relation", url.Values{filter.ParamFilter: {`{"mentor":{"$is":{"name":{"$in":["BOB"]}}}}`}}, []string{"b"}},
	}
	seen := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	updates := []struct {
		name, patch string
		opts        []quarry.UpdateOption
	}{
		{"citext update", `{"name":"Bob"}`, nil},
		{"citext guarded update", `{"name":"Bob"}`, []quarry.UpdateOption{quarry.SkipUnchanged()}},
		{"citext array update", `{"tags":["Bob","x"]}`, nil},
		{"domain update", `{"code":"x1"}`, nil},
		{"domain guarded update", `{"code":"x1"}`, []quarry.UpdateOption{quarry.SkipUnchanged()}},
		{"citext domain update", `{"nick":"Bee"}`, nil},
		{"citext domain guarded update", `{"nick":"Bee"}`, []quarry.UpdateOption{quarry.SkipUnchanged()}},
		{"domain stamp", `{"name":"Bob"}`, []quarry.UpdateOption{quarry.Stamp("seen_at", seen)}},
		{"enum update", `{"mood":"happy"}`, nil},
	}
	for mode, execMode := range execModes() {
		t.Run(mode, func(t *testing.T) {
			modeConfig := config.Copy()
			modeConfig.ConnConfig.DefaultQueryExecMode = execMode
			pool, err := pgxpool.NewWithConfig(crdbtest.Context(t), modeConfig)
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			p, _ := crdbtest.ProviderOn(t, pool)
			people := quarry.MustDefine[person]("people")
			handleDef := quarry.MustDefine[handle]("handles")
			model := quarry.MustModel(
				quarry.Related(people, "handles", quarry.HasMany(handleDef, "person_id", quarry.Indexed(), quarry.OnDelete(quarry.Orphan))),
				quarry.Related(people, "mentor", quarry.BelongsTo(people, "mentor_id", quarry.Unenforced())),
			)
			bound := quarrytest.BindModel(t, model, p)
			r := quarry.Of(bound, people)
			handles := quarry.Of(bound, handleDef)
			for _, l := range lists {
				t.Run(l.name, func(t *testing.T) {
					assert.Equal(t, l.want, listIDs(t, r, l.values))
				})
			}
			for _, u := range updates {
				t.Run(u.name, func(t *testing.T) {
					update := mergePatch(t, r, u.patch)
					res, err := r.Update(crdbtest.Context(t), update.Patch, quarry.ByID("a"), quarry.Scope{}, u.opts...)
					require.NoError(t, err)
					rows := len(res.Changed) + len(res.Unchanged)
					assert.Equal(t, 1, rows)
				})
			}
			t.Run("domain batch update", func(t *testing.T) {
				first := mergePatch(t, r, `{"code":"x1"}`)
				first.Key = quarry.Key{"a"}
				second := mergePatch(t, r, `{"code":"x2"}`)
				second.Key = quarry.Key{"b"}
				rows := []quarry.RowUpdate{*first, *second}
				res, err := r.UpdateBatch(crdbtest.Context(t), rows, quarry.Scope{})
				require.NoError(t, err)
				assert.Len(t, res.Changed, 2)
			})
			for name, opts := range map[string][]quarry.UpdateOption{"citext array append": nil, "citext array guarded append": {quarry.SkipUnchanged()}} {
				t.Run(name, func(t *testing.T) {
					appended, err := r.Table().ParsePatch([]byte(`[{"op":"array_append","path":"/tags","value":"Y"},{"op":"array_append","path":"/tags","value":"z"}]`))
					require.NoError(t, err)
					res, err := r.Update(crdbtest.Context(t), appended, quarry.ByID("c"), quarry.Scope{}, opts...)
					require.NoError(t, err)
					require.Len(t, res.Changed, 1)
					tags := res.Changed[0].Tags
					assert.Equal(t, []string{"Y", "z"}, tags[len(tags)-2:])
				})
			}
			t.Run("citext key set update", func(t *testing.T) {
				update := mergePatch(t, handles, `{"note":"seen"}`)
				res, err := handles.Update(crdbtest.Context(t), update.Patch, quarry.ByIDs("BOB-H", "carol-h"), quarry.Scope{})
				require.NoError(t, err)
				rows := len(res.Changed) + len(res.Unchanged)
				assert.Equal(t, 2, rows, "the keys compare as CITEXT")
			})
			t.Run("statements built after Check", func(t *testing.T) {
				built, _ := crdbtest.ProviderOn(t, pool)
				b := quarry.MustNew[person](built, "people")
				err := built.Check(crdbtest.Context(t))
				require.NoError(t, err)
				req, err := b.Table().ParseList(url.Values{filter.ParamFilter: {`{"name":{"$in":["bob","CAROL"]}}`}})
				require.NoError(t, err)
				list, err := quarryplan.List(b.Table(), req, quarry.Scope{})
				require.NoError(t, err)
				assert.Equal(t, 2, countRows(t, pool, list.Page), "a citext $in")
				update := mergePatch(t, b, `{"code":"x1"}`)
				plan, err := quarryplan.Update(b.Table(), update.Patch, quarry.ByID("a"), quarry.Scope{})
				require.NoError(t, err)
				owner, err := plan.Owner(nil)
				require.NoError(t, err)
				require.NotNil(t, owner)
				assert.Equal(t, 1, countRows(t, pool, *owner), "a domain update")
			})
		})
	}
}

// A policy's membership lookup may read a table no resource names, which no
// check of the resources reads. A request reads its catalog on demand, once,
// so its lookup is typed as the resource's own columns are: a CITEXT set
// compares case-insensitively under the simple protocol, where an untyped
// array fails, whether the lookup names the table alone or with its
// schema. A table the database lacks fails the request with
// ErrTableNotFound, and is read again by the next one, which finds it once
// created. A SQL builder does no I/O: it refuses a lookup table no read
// has found with ErrCatalogUnchecked, which names the remedy, and builds
// once Check has read the table.
func TestPolicyLookup_OnATableNoResourceNames(t *testing.T) {
	config := people(t)
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	pool, err := pgxpool.NewWithConfig(crdbtest.Context(t), config)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	for _, stmt := range []string{
		`CREATE TABLE grants (person_id STRING NOT NULL, role STRING NOT NULL, handle CITEXT NOT NULL, rights STRING[] NOT NULL)`,
		`INSERT INTO grants VALUES ('a', 'admin', 'Bob', '{read}'), ('b', 'ops', 'carol', '{update}'), ('c', 'viewer', 'dave', '{read}')`,
	} {
		_, err = pool.Exec(crdbtest.Context(t), stmt)
		require.NoError(t, err, stmt)
	}
	granted := func(table string, where *filter.LookupCond) quarry.Scope {
		scope := quarry.Scope{Policy: &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{
			{Field: "id", Member: &filter.Lookup{Table: table, Project: "person_id", Where: where}},
		}}}
		return scope
	}
	p, _ := crdbtest.ProviderOn(t, pool)
	r := quarry.MustNew[person](p, "people")
	req, err := r.Table().ParseList(url.Values{filter.ParamSort: {"id"}})
	require.NoError(t, err)
	list := func(t *testing.T, scope quarry.Scope) ([]string, error) {
		t.Helper()
		page, err := r.List(crdbtest.Context(t), req, scope)
		if err != nil {
			return nil, err
		}
		var ids []string
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		return ids, nil
	}
	for _, tc := range []struct {
		name  string
		where *filter.LookupCond
		want  []string
	}{
		{"a text set", filter.WhereIn("role", "admin", "ops"), []string{"a", "b"}},
		{"a CITEXT set", filter.WhereIn("handle", "BOB", "Carol"), []string{"a", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids, err := list(t, granted("grants", tc.where))
			require.NoError(t, err)
			assert.Equal(t, tc.want, ids)
		})
	}

	t.Run("a schema-qualified table", func(t *testing.T) {
		var schema string
		err := pool.QueryRow(crdbtest.Context(t), `SELECT current_schema()`).Scan(&schema)
		require.NoError(t, err)
		ids, err := list(t, granted(schema+".grants", filter.WhereIn("handle", "BOB", "Carol")))
		require.NoError(t, err)
		assert.Equal(t, []string{"a", "b"}, ids, "the set is typed by the table's catalog")

		for _, named := range []string{schema + ".grants", "grants"} {
			grants := &filter.ResourceSchema{Name: schema + ".grants", Fields: map[string]*filter.FieldSchema{
				"handle": {
					ExternalName: "handle", Table: named, Column: "handle", DataType: core.FieldTypeString,
					AllowedOperators: []filter.FilterOperator{filter.OpIn},
				},
				"rights": {
					ExternalName: "rights", Table: named, Column: "rights", DataType: core.FieldTypeArray, Elem: core.FieldTypeString,
					AllowedOperators: []filter.FilterOperator{filter.OpSome},
				},
			}}
			ast, err := filter.NewFilterParser(grants, nil).Parse(`{"handle":{"$in":["BOB","Carol"]},"rights":{"$some":{"$in":["read"]}}}`)
			require.NoError(t, err)
			readable := granted(schema+".grants", nil)
			readable.Policy.Constraints[0].Member.Filter = filter.NewParsedFilterFor(grants, ast)
			ids, err = list(t, readable)
			require.NoError(t, err, "a filter whose fields name the table %s", named)
			assert.Equal(t, []string{"a"}, ids, "the filter's sets are typed by the table's catalog")
		}
	})

	t.Run("a table the database lacks", func(t *testing.T) {
		scope := granted("later_grants", filter.WhereEq("role", "admin"))
		_, err := list(t, scope)
		require.ErrorIs(t, err, quarry.ErrTableNotFound)
		require.ErrorContains(t, err, "quarry: people: table later_grants: the database has no such table")
		_, err = pool.Exec(crdbtest.Context(t), `CREATE TABLE later_grants (person_id STRING NOT NULL, role STRING NOT NULL)`)
		require.NoError(t, err)
		_, err = pool.Exec(crdbtest.Context(t), `INSERT INTO later_grants VALUES ('c', 'admin')`)
		require.NoError(t, err)
		ids, err := list(t, scope)
		require.NoError(t, err, "the table not found is read again")
		assert.Equal(t, []string{"c"}, ids)
	})

	t.Run("a SQL builder", func(t *testing.T) {
		built, _ := crdbtest.ProviderOn(t, pool)
		builder := quarry.MustNew[person](built, "people")
		require.NoError(t, built.Check(crdbtest.Context(t)))
		builderReq, err := builder.Table().ParseList(url.Values{filter.ParamSort: {"id"}})
		require.NoError(t, err)
		scope := granted("grants", filter.WhereIn("handle", "BOB", "Carol"))
		_, err = quarryplan.List(builder.Table(), builderReq, scope)
		require.ErrorIs(t, err, quarry.ErrCatalogUnchecked)
		require.ErrorContains(t, err, "table grants: not yet read by a catalog check: call Provider.Check, naming any table no resource names, before building statements")
		assert.Equal(t, []string{"grants"}, scope.Policy.LookupTables())
		require.NoError(t, built.Check(crdbtest.Context(t), scope.Policy.LookupTables()...))
		plan, err := quarryplan.List(builder.Table(), builderReq, scope)
		require.NoError(t, err)
		assert.Contains(t, plan.Page.SQL, "::CITEXT[]", "the set is typed by the table's catalog")
		assert.Equal(t, 2, countRows(t, pool, plan.Page))
		err = built.Check(crdbtest.Context(t), "absent_grants")
		require.ErrorIs(t, err, quarry.ErrTableNotFound)
	})
}

// orgItem and orgTag are paired rows of an org, whose tenant columns are a
// domain over CITEXT.
type orgItem struct {
	ID    string `json:"id"     db:"id"     quarry:"filter,sort"`
	OrgID string `json:"org_id" db:"org_id"`
}

type orgTag struct {
	ID    string `json:"id"     db:"id"     quarry:"filter,sort"`
	OrgID string `json:"org_id" db:"org_id"`
}

// A scope's tenant meets a tenant column of a domain over CITEXT, a
// resource's, a related target's and a pair table's, in every pgx execution
// mode, in a list, a relation filter, an include, a pair write and a delete
// that removes its pairs. The tenant compares as the column does, so "ACME"
// reads the rows of "acme".
func TestEveryExecMode_TenantOfADomainOverCitext(t *testing.T) {
	config := crdbtest.PoolConfig(t)
	setup, err := pgxpool.NewWithConfig(crdbtest.Context(t), config.Copy())
	require.NoError(t, err)
	t.Cleanup(setup.Close)
	for _, stmt := range []string{
		`CREATE DOMAIN org_ci AS CITEXT CHECK (VALUE <> '')`,
		`CREATE TABLE org_items (id STRING PRIMARY KEY, org_id org_ci NOT NULL)`,
		`CREATE TABLE org_tags (id STRING PRIMARY KEY, org_id org_ci NOT NULL)`,
		`CREATE TABLE org_item_tags (item_id STRING NOT NULL REFERENCES org_items (id), tag_id STRING NOT NULL REFERENCES org_tags (id),
			org_id org_ci NOT NULL, PRIMARY KEY (item_id, tag_id, org_id), INDEX (tag_id))`,
	} {
		_, err = setup.Exec(crdbtest.Context(t), stmt)
		require.NoError(t, err, stmt)
	}
	for mode, execMode := range execModes() {
		t.Run(mode, func(t *testing.T) {
			for _, stmt := range []string{
				`DELETE FROM org_item_tags WHERE true`, `DELETE FROM org_items WHERE true`, `DELETE FROM org_tags WHERE true`,
				`INSERT INTO org_items VALUES ('a', 'acme'), ('b', 'acme'), ('z', 'other')`,
				`INSERT INTO org_tags VALUES ('red', 'acme'), ('blue', 'acme'), ('far', 'other')`,
				`INSERT INTO org_item_tags VALUES ('a', 'red', 'acme'), ('z', 'far', 'other')`,
			} {
				_, err := setup.Exec(crdbtest.Context(t), stmt)
				require.NoError(t, err, stmt)
			}
			modeConfig := config.Copy()
			modeConfig.ConnConfig.DefaultQueryExecMode = execMode
			pool, err := pgxpool.NewWithConfig(crdbtest.Context(t), modeConfig)
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			p, _ := crdbtest.ProviderOn(t, pool)
			itemsDef := quarry.MustDefine[orgItem]("org_items", quarry.TenantColumn("org_id"))
			tagsDef := quarry.MustDefine[orgTag]("org_tags", quarry.TenantColumn("org_id"))
			junction := quarry.Junction{Table: "org_item_tags", Source: []string{"item_id"}, Target: []string{"tag_id"}, Tenant: "org_id"}
			model := quarry.MustModel(quarry.Related(itemsDef, "tags", quarry.ManyToMany(tagsDef, junction,
				quarry.Indexed(), quarry.Includable(), quarry.Writable())))
			items := quarry.Of(quarrytest.BindModel(t, model, p), itemsDef)
			scope := quarry.Scope{Tenant: "ACME"}
			tagged := func(t *testing.T) map[string][]string {
				t.Helper()
				req, err := items.Table().ParseList(url.Values{filter.ParamFilter: {`{"tags":{"$some":{}}}`}, filter.ParamInclude: {"tags"}})
				require.NoError(t, err)
				page, err := items.List(crdbtest.Context(t), req, scope)
				require.NoError(t, err)
				tags := page.Relations["tags"]
				return tags
			}

			assert.Equal(t, map[string][]string{"a": {"red"}}, tagged(t))
			paired, err := items.Table().ParsePatch([]byte(`[{"op":"add","path":"/tags","value":["blue"]}]`))
			require.NoError(t, err)
			_, err = items.Update(crdbtest.Context(t), paired, quarry.ByID("b"), scope)
			require.NoError(t, err)
			assert.Equal(t, map[string][]string{"a": {"red"}, "b": {"blue"}}, tagged(t))
			deleted, err := items.Delete(crdbtest.Context(t), quarry.ByID("a"), scope)
			require.NoError(t, err)
			assert.Len(t, deleted.Deleted, 1)
			assert.Equal(t, int64(1), deleted.RelationRows)
			assert.Equal(t, map[string][]string{"b": {"blue"}}, tagged(t))
		})
	}
}
