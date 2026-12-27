//go:build integration

package writes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// A create with quarry.OnConflict on a target that holds two texts equal: the
// row "ABC" is the existing row of a create of "abc", by the key and by a
// unique constraint, on every column type that compares so (looseKeys).

// spelledMember is a row of sp_members: its key, or its handle, is of a loose
// column type.
type spelledMember struct {
	ID string `json:"id" db:"id" quarry:"filter,sort"`
	// Shelf is the first column of a key of two, and NULL otherwise.
	Shelf  *string `json:"shelf"  db:"shelf"  quarry:"filter"`
	Team   string  `json:"team"   db:"team"   quarry:"filter,create"`
	Handle string  `json:"handle" db:"handle" quarry:"filter,patch"`
	Name   string  `json:"name"   db:"name"   quarry:"filter,sort,patch"`
	// DeletedAt is the deleted column of a resource whose deletes are soft.
	DeletedAt *time.Time `json:"-" db:"deleted_at"`
}

// spelledTarget is a conflict target of sp_members, over its loose column
// alone or after one that compares byte for byte.
type spelledTarget struct {
	name string
	// target is what OnConflict names, and constraint the unique constraint
	// it is, "" for the key.
	target, constraint string
	// key and unique are the table's.
	key    []string
	unique []kit.SQLUnique
	opts   []quarry.Option
}

const spelledHandle = "sp_members_handle"

func spelledTargets() []spelledTarget {
	byHandle := []kit.SQLUnique{{Name: spelledHandle, Columns: []string{"handle"}}}
	byTeam := []kit.SQLUnique{{Name: spelledHandle, Columns: []string{"team", "handle"}}}
	byLive := []kit.SQLUnique{{Name: spelledHandle, Columns: []string{"handle"}, LiveOn: "deleted_at"}}
	targets := []spelledTarget{
		{name: "the key", target: quarry.KeyConflict, key: []string{"id"}},
		{name: "a key of two columns", target: quarry.KeyConflict, key: []string{"shelf", "id"}, opts: []quarry.Option{quarry.PrimaryKey("shelf", "id")}},
		{name: "a unique constraint", target: spelledHandle, constraint: spelledHandle, key: []string{"id"},
			unique: byHandle, opts: []quarry.Option{quarry.Unique(spelledHandle, "handle")}},
		{name: "a unique constraint of two columns", target: spelledHandle, constraint: spelledHandle, key: []string{"id"},
			unique: byTeam, opts: []quarry.Option{quarry.Unique(spelledHandle, "team", "handle")}},
		{name: "a unique constraint among the live rows", target: spelledHandle, constraint: spelledHandle, key: []string{"id"},
			unique: byLive, opts: []quarry.Option{quarry.DeletedColumn("deleted_at"), quarry.LiveUnique(spelledHandle, "handle")}},
	}
	return targets
}

// spelledFixture is a fresh database of sp_members, whose target's loose
// column is of a loose type, and the stages its provider sends.
type spelledFixture struct {
	p       *quarry.Provider
	db      *sql.DB
	members *quarry.Resource[spelledMember]
	target  spelledTarget
	stages  *kit.StageRecorder
	insert  func(rows ...[]any)
	// texts are the loose column's of the rows fill stores.
	texts []string
}

// openSpelledMembers opens sp_members with target's loose column of the column
// type column, filled with a row for each of texts.
func openSpelledMembers(t *testing.T, b kit.SQLBackend, target spelledTarget, column string, texts []string) spelledFixture {
	t.Helper()
	stages := &kit.StageRecorder{}
	p, db := b.With(kit.Observing(stages)).Open(t)
	createLooseTypes(t, b, db)
	table := kit.SQLTable{Name: "sp_members", Key: target.key, Unique: target.unique, Columns: []kit.SQLColumn{
		kit.Column[string]("id").Required(), kit.Column[*string]("shelf"), kit.Column[string]("team").Required(), kit.Column[string]("handle").Required(),
		kit.Column[string]("name").Required(), kit.Column[*time.Time]("deleted_at"),
	}}
	f := spelledFixture{p: p, db: db, target: target, stages: stages, texts: texts}
	table = table.Holding(f.looseColumn(), b.Engine, column)
	b.Create(t, db, table)
	f.insert = func(rows ...[]any) { b.Insert(t, db, table, rows...) }
	members, err := quarry.New[spelledMember](p, "sp_members", slices.Concat([]quarry.Option{quarry.ClientKeys()}, target.opts)...)
	require.NoError(t, err)
	require.NoError(t, p.Check(t.Context()))
	f.members = members
	f.fill(t)
	return f
}

// fill leaves sp_members with the rows named one, two and three alone, and no
// stage recorded.
func (f spelledFixture) fill(t *testing.T) {
	t.Helper()
	dbtest.Exec(t, f.db, "DELETE FROM sp_members")
	for i, name := range []string{"one", "two", "three"} {
		id, handle := f.ids(f.texts[i], i)
		f.insert([]any{id, "s", "a", handle, name, nil})
	}
	f.stages.Take(t)
}

// looseColumn is the column of f's target that holds two texts equal.
func (f spelledFixture) looseColumn() string {
	if f.target.constraint == "" {
		return "id"
	}
	return "handle"
}

// ids are the id and the handle of the row at i whose text of the loose column
// is text.
func (f spelledFixture) ids(text string, i int) (id, handle string) {
	if f.target.constraint == "" {
		other := fmt.Sprintf("h%d", i)
		return text, other
	}
	other := fmt.Sprintf("m%d", i)
	return other, text
}

// text is member's text of the loose column.
func (f spelledFixture) text(member spelledMember) string {
	if f.target.constraint == "" {
		return member.ID
	}
	return member.Handle
}

// memberRow is a row to create: its text of the loose column, the position of
// the row it names otherwise, and its name.
type memberRow struct {
	text string
	at   int
	name string
}

// body is the JSON object of row.
func (f spelledFixture) body(row memberRow) string {
	id, handle := f.ids(row.text, row.at)
	shelf := ""
	if len(f.target.key) > 1 {
		shelf = `"shelf":"s",`
	}
	body := fmt.Sprintf(`{%s"id":%q,"team":"a","handle":%q,"name":%q}`, shelf, id, handle, row.name)
	return body
}

// batch is the JSON array of rows.
func (f spelledFixture) batch(rows ...memberRow) string {
	bodies := make([]string, len(rows))
	for i, row := range rows {
		bodies[i] = f.body(row)
	}
	batch := "[" + strings.Join(bodies, ",") + "]"
	return batch
}

// spelledOutcome is a create's result: the texts of each outcome's rows, and
// their positions.
type spelledOutcome struct {
	created, updated, existing []string
	indexes                    quarry.CreateIndexes
}

func (f spelledFixture) create(t *testing.T, resolution quarry.ConflictResolution, rows ...memberRow) (spelledOutcome, error) {
	t.Helper()
	batch := kit.Batch(t, f.members, f.batch(rows...))
	res, err := f.members.Create(t.Context(), batch, quarry.Scope{}, quarry.OnConflict(f.target.target, resolution))
	if err != nil {
		return spelledOutcome{}, err
	}
	require.NotNil(t, res.Indexes)
	got := spelledOutcome{
		created:  quarrytest.ItemIDs(res.Created, f.text),
		updated:  quarrytest.ItemIDs(res.Updated, f.text),
		existing: quarrytest.ItemIDs(res.Existing, f.text),
		indexes:  *res.Indexes,
	}
	return got, nil
}

// stored are the live rows of sp_members, "text name", by name.
func (f spelledFixture) stored(t *testing.T) []string {
	t.Helper()
	from := " FROM sp_members WHERE deleted_at IS NULL ORDER BY name"
	texts := dbtest.QueryRows[string](t, f.db, "SELECT "+f.looseColumn()+from)
	names := dbtest.QueryRows[string](t, f.db, "SELECT name"+from)
	rows := make([]string, len(names))
	for i, name := range names {
		rows[i] = texts[i] + " " + name
	}
	return rows
}

// refusalOf is the *quarryerr.Error err is.
func refusalOf(t *testing.T, err error) *quarryerr.Error {
	t.Helper()
	refusal, ok := errors.AsType[*quarryerr.Error](err)
	require.True(t, ok, "%v is no Error", err)
	return refusal
}

// createOnConflictComparesAsTheTargetDoes: a create with OnConflict resolves
// each row on the row the database holds equal on the target, however either
// spells it: SkipExisting reports it, MergeExisting writes into it. The key
// stays as stored, and a column of a unique constraint takes the spelling the
// merge writes. Two rows of one create the database holds equal are E2097, and
// write nothing.
func createOnConflictComparesAsTheTargetDoes(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, k := range looseKeys(b.Engine) {
			for _, target := range spelledTargets() {
				t.Run(k.name+", "+target.name, func(t *testing.T) {
					f := openSpelledMembers(t, b, target, k.column, k.stored)
					for _, check := range []func(*testing.T, spelledFixture, looseKey){spelledTwice, spelledSkips, spelledMerges, spelledCreateRoute} {
						f.fill(t)
						check(t, f, k)
					}
				})
			}
			t.Run(k.name+", rows the scope hides", func(t *testing.T) {
				spelledHidden(t, b, k)
			})
		}
	})
}

func spelledSkips(t *testing.T, f spelledFixture, k looseKey) {
	t.Helper()
	one, err := f.create(t, quarry.SkipExisting(), memberRow{k.spelled[0], 0, "x"})
	require.NoError(t, err)
	assert.Equal(t, spelledOutcome{existing: k.stored[:1], indexes: quarry.CreateIndexes{Existing: []int{0}}}, one)
	assert.Equal(t, map[string]int{"create/insert": 1, "get/page": 1}, stageCounts(f.stages.Take(t)), "one row needs no comparison")

	three, err := f.create(t, quarry.SkipExisting(), memberRow{k.spelled[1], 1, "x"}, memberRow{k.fresh, 7, "fresh"}, memberRow{k.spelled[0], 0, "x"})
	require.NoError(t, err)
	want := spelledOutcome{
		created: []string{k.freshStored}, existing: []string{k.stored[1], k.stored[0]},
		indexes: quarry.CreateIndexes{Created: []int{1}, Existing: []int{0, 2}},
	}
	assert.Equal(t, want, three)
	assert.Equal(t, []string{k.freshStored + " fresh", k.stored[0] + " one", k.stored[2] + " three", k.stored[1] + " two"}, f.stored(t))
}

func spelledMerges(t *testing.T, f spelledFixture, k looseKey) {
	t.Helper()
	// written are the texts the merged rows then hold.
	written := k.rewritten
	if f.target.constraint == "" {
		written = k.stored
	}
	named, err := f.create(t, quarry.MergeExisting(quarry.MergeMembers("name")), memberRow{k.spelled[1], 1, "named"})
	require.NoError(t, err)
	assert.Equal(t, spelledOutcome{updated: k.stored[1:2], indexes: quarry.CreateIndexes{Updated: []int{0}}}, named)

	three, err := f.create(t, quarry.MergeExisting(), memberRow{k.spelled[2], 2, "m3"}, memberRow{k.fresh, 7, "fresh"}, memberRow{k.spelled[0], 0, "m1"})
	require.NoError(t, err)
	want := spelledOutcome{
		created: []string{k.freshStored}, updated: []string{written[2], written[0]},
		indexes: quarry.CreateIndexes{Created: []int{1}, Updated: []int{0, 2}},
	}
	assert.Equal(t, want, three)
	assert.Equal(t, []string{k.freshStored + " fresh", written[0] + " m1", written[2] + " m3", k.stored[1] + " named"}, f.stored(t))

	again, err := f.create(t, quarry.MergeExisting(), memberRow{k.spelled[2], 2, "m3"}, memberRow{k.spelled[0], 0, "m1"})
	require.NoError(t, err)
	unchanged := spelledOutcome{existing: []string{written[2], written[0]}, indexes: quarry.CreateIndexes{Existing: []int{0, 1}}}
	assert.Equal(t, unchanged, again, "a merge that writes what the rows hold changes none")
}

func spelledTwice(t *testing.T, f spelledFixture, k looseKey) {
	t.Helper()
	before := f.stored(t)
	for name, texts := range map[string][]string{
		"of a stored row": {k.spelled[0], k.stored[0]},
		"of a new row":    k.absent,
	} {
		for _, resolution := range []quarry.ConflictResolution{quarry.SkipExisting(), quarry.MergeExisting()} {
			f.stages.Take(t)
			_, err := f.create(t, resolution, memberRow{k.fresh, 7, "x"}, memberRow{texts[0], 8, "x"}, memberRow{texts[1], 9, "x"})
			requireRowCode(t, err, quarryerr.CodeDuplicateBatchRows, 2)
			refused := refusalOf(t, err)
			assert.Equal(t, []int{1, 2}, refused.Details[quarryerr.DetailRows], "two spellings %s", name)
			constraint, _ := refused.Details[quarryerr.DetailConstraint].(string)
			assert.Equal(t, f.target.constraint, constraint)
			assert.Equal(t, map[string]int{"create/keys": 1}, stageCounts(f.stages.Take(t)), "nothing is inserted")
			assert.Equal(t, before, f.stored(t))
		}
	}
}

func spelledCreateRoute(t *testing.T, f spelledFixture, k looseKey) {
	t.Helper()
	scopeOf := func(context.Context, exchange.Request) (quarry.Scope, error) { return quarry.Scope{}, nil }
	routes, err := exchange.Routes(f.members, scopeOf)
	require.NoError(t, err)
	post := func(resolution string, rows ...memberRow) exchange.Response {
		query := url.Values{exchange.ParamOnConflict: {f.target.target}, exchange.ParamResolution: {resolution}}
		req := exchange.Request{Method: http.MethodPost, Query: query, Media: "application/json", Body: strings.NewReader(f.batch(rows...))}
		answer := kit.ServeRoute(t, routes, "", req)
		return answer
	}
	texts := func(answer exchange.Response) map[string][]string {
		t.Helper()
		require.Equal(t, http.StatusOK, answer.Status, "%+v", answer.Body)
		raw, marshalErr := json.Marshal(answer.Body)
		require.NoError(t, marshalErr)
		var body struct{ Created, Updated, Existing []spelledMember }
		require.NoError(t, json.Unmarshal(raw, &body))
		got := map[string][]string{
			"created": quarrytest.ItemIDs(body.Created, f.text), "updated": quarrytest.ItemIDs(body.Updated, f.text), "existing": quarrytest.ItemIDs(body.Existing, f.text),
		}
		return got
	}
	skipped := post(exchange.ResolutionSkip, memberRow{k.spelled[0], 0, "x"})
	assert.Equal(t, map[string][]string{"created": nil, "updated": nil, "existing": k.stored[:1]}, texts(skipped))
	merged := post(exchange.ResolutionMerge, memberRow{k.spelled[0], 0, "merged"})
	written := k.rewritten
	if f.target.constraint == "" {
		written = k.stored
	}
	assert.Equal(t, map[string][]string{"created": nil, "updated": written[:1], "existing": nil}, texts(merged))

	twice := post(exchange.ResolutionMerge, memberRow{k.absent[0], 7, "x"}, memberRow{k.absent[1], 8, "x"})
	kit.RequireProblem(t, twice, http.StatusUnprocessableEntity, quarryerr.CodeDuplicateBatchRows)
}

// spelledHidden: a row that conflicts under another spelling with one its
// scope does not reach fails as a plain create's conflict does, and Revive
// brings a deleted one back under its stored key.
func spelledHidden(t *testing.T, b kit.SQLBackend, k looseKey) {
	t.Helper()
	target := spelledTarget{target: quarry.KeyConflict, key: []string{"id"}, opts: []quarry.Option{quarry.DeletedColumn("deleted_at")}}
	f := openSpelledMembers(t, b, target, k.column, k.stored)
	dbtest.Exec(t, f.db, "UPDATE sp_members SET deleted_at = '2026-01-02T03:04:05.000000Z' WHERE name = 'one'")
	for _, rows := range [][]memberRow{
		{{k.spelled[0], 0, "x"}},
		{{k.spelled[1], 1, "x"}, {k.spelled[0], 0, "x"}},
	} {
		_, err := f.create(t, quarry.MergeExisting(), rows...)
		require.ErrorIs(t, err, quarry.ErrConflict)
		assert.Equal(t, []string{k.stored[2] + " three", k.stored[1] + " two"}, f.stored(t))
	}
	revived, err := f.create(t, quarry.MergeExisting(quarry.Revive()), memberRow{k.spelled[1], 1, "two"}, memberRow{k.spelled[0], 0, "back"})
	require.NoError(t, err)
	want := spelledOutcome{updated: k.stored[:1], existing: k.stored[1:2], indexes: quarry.CreateIndexes{Updated: []int{1}, Existing: []int{0}}}
	assert.Equal(t, want, revived)
	assert.Equal(t, []string{k.stored[0] + " back", k.stored[2] + " three", k.stored[1] + " two"}, f.stored(t))
}

// replaceTakesTheKeyItIsAddressedBy: a replace whose body carries the key of
// its row, as it is stored or in the spelling the replace is addressed by,
// writes the row, which keeps the key as stored. Any other key is E2092,
// another spelling of the row's own included, and writes nothing.
func replaceTakesTheKeyItIsAddressedBy(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, k := range looseKeys(b.Engine) {
			for _, target := range spelledTargets() {
				if target.constraint != "" {
					continue
				}
				t.Run(k.name+", "+target.name, func(t *testing.T) {
					f := openSpelledMembers(t, b, target, k.column, k.stored)
					for name, replace := range f.replaces(t) {
						t.Run(name, func(t *testing.T) {
							spelledReplace(t, f, k, replace)
						})
					}
				})
			}
		}
	})
}

// replaceMember replaces the member of key by body and returns its id as the
// answer carries it.
type replaceMember func(t *testing.T, key quarry.Key, body string) (string, error)

// replaces are the ways to replace a member: Replace, its plan's statements,
// and the item route.
func (f spelledFixture) replaces(t *testing.T) map[string]replaceMember {
	t.Helper()
	only := func(res quarry.UpdateResult[spelledMember], err error) (string, error) {
		if err != nil {
			return "", err
		}
		require.Len(t, res.Changed, 1)
		return res.Changed[0].ID, nil
	}
	scopeOf := func(context.Context, exchange.Request) (quarry.Scope, error) { return quarry.Scope{}, nil }
	routes, err := exchange.Routes(f.members, scopeOf)
	require.NoError(t, err)
	at := slices.IndexFunc(routes, func(route exchange.Route) bool {
		replaces := route.Method == http.MethodPut
		return replaces
	})
	require.GreaterOrEqual(t, at, 0)
	ways := map[string]replaceMember{
		"Replace": func(t *testing.T, key quarry.Key, body string) (string, error) {
			req, parseErr := f.members.Table().ParseReplace([]byte(body))
			require.NoError(t, parseErr)
			res, replaceErr := f.members.Replace(t.Context(), req, key, quarry.Scope{})
			id, replaceErr := only(res, replaceErr)
			return id, replaceErr
		},
		"its plan": func(t *testing.T, key quarry.Key, body string) (string, error) {
			req, parseErr := f.members.Table().ParseReplace([]byte(body))
			require.NoError(t, parseErr)
			plan, planErr := quarryplan.Replace(t.Context(), f.members, req, key, quarry.Scope{})
			require.NoError(t, planErr)
			res, planErr := runReplacePlan(t.Context(), f.db, f.members, plan)
			id, planErr := only(res, planErr)
			return id, planErr
		},
		"the item route": func(t *testing.T, key quarry.Key, body string) (string, error) {
			params := make([]string, len(key))
			for i, value := range key {
				params[i], _ = value.(string)
			}
			answer, serveErr := routes[at].Serve(t.Context(), exchange.Request{Method: http.MethodPut, Params: params, Media: "application/json", Body: strings.NewReader(body)})
			require.NoError(t, serveErr)
			problem, refused := answer.Body.(client.Error)
			if refused {
				refusal := &quarryerr.Error{Code: string(problem.Code), Message: problem.Message, Details: problem.Details}
				return "", refusal
			}
			require.Equal(t, http.StatusOK, answer.Status, "%+v", answer.Body)
			raw, marshalErr := json.Marshal(answer.Body)
			require.NoError(t, marshalErr)
			var replaced struct{ Updated []spelledMember }
			require.NoError(t, json.Unmarshal(raw, &replaced))
			require.Len(t, replaced.Updated, 1)
			return replaced.Updated[0].ID, nil
		},
	}
	return ways
}

func spelledReplace(t *testing.T, f spelledFixture, k looseKey, replace replaceMember) {
	t.Helper()
	f.fill(t)
	keyOf := func(id string) quarry.Key {
		if len(f.target.key) > 1 {
			key := quarry.Key{"s", id}
			return key
		}
		key := quarry.Key{id}
		return key
	}
	for name, replaced := range map[string]struct{ addressed, body string }{
		"in the spelling it is addressed by": {k.spelled[0], k.spelled[0]},
		"as stored":                          {k.spelled[0], k.stored[0]},
		"both as stored":                     {k.stored[0], k.stored[0]},
	} {
		id, err := replace(t, keyOf(replaced.addressed), f.body(memberRow{replaced.body, 0, name}))
		require.NoError(t, err, name)
		assert.Equal(t, k.stored[0], id, name)
		assert.Contains(t, f.stored(t), k.stored[0]+" "+name)
	}
	before := f.stored(t)
	for name, refused := range map[string]struct{ addressed, body string }{
		"another row's":                     {k.spelled[0], k.stored[1]},
		"no row's":                          {k.spelled[0], k.absent[0]},
		"a spelling it is not addressed by": {k.stored[0], k.spelled[0]},
	} {
		_, err := replace(t, keyOf(refused.addressed), f.body(memberRow{refused.body, 0, "x"}))
		kit.RequireParseCode(t, err, quarryerr.CodeStoredValueDiffers)
		assert.Equal(t, before, f.stored(t), name)
	}
}

// createOnConflictAsksNothingOfABytewiseTarget: a create on a target that
// compares byte for byte sends its insert, its read and its merge alone,
// whether its rows are new, conflict, or conflict with a row the scope hides.
func createOnConflictAsksNothingOfABytewiseTarget(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, target := range spelledTargets() {
			t.Run(target.name, func(t *testing.T) {
				f := openSpelledMembers(t, b, target, "TEXT", []string{"ABC", "DEF", "GHI"})
				rows := []memberRow{{"abc", 7, "new"}, {"ABC", 0, "merged"}, {"DEF", 1, "two"}}
				got, err := f.create(t, quarry.MergeExisting(), rows...)
				require.NoError(t, err)
				want := spelledOutcome{
					created: []string{"abc"}, updated: []string{"ABC"}, existing: []string{"DEF"},
					indexes: quarry.CreateIndexes{Created: []int{0}, Updated: []int{1}, Existing: []int{2}},
				}
				assert.Equal(t, want, got)
				stages := stageCounts(f.stages.Take(t))
				assert.NotContains(t, stages, "create/keys")
				assert.Equal(t, 1, stages["create/insert"])
				assert.Equal(t, 1, stages["get/page"])
			})
		}
		t.Run("a row the scope hides", func(t *testing.T) {
			target := spelledTarget{target: quarry.KeyConflict, key: []string{"id"}, opts: []quarry.Option{quarry.DeletedColumn("deleted_at")}}
			f := openSpelledMembers(t, b, target, "TEXT", []string{"ABC", "DEF", "GHI"})
			dbtest.Exec(t, f.db, "UPDATE sp_members SET deleted_at = '2026-01-02T03:04:05.000000Z' WHERE name = 'one'")
			f.stages.Take(t)
			_, err := f.create(t, quarry.SkipExisting(), memberRow{"ABC", 0, "x"}, memberRow{"DEF", 1, "x"})
			require.ErrorIs(t, err, quarry.ErrConflict)
			assert.NotContains(t, stageCounts(f.stages.Take(t)), "create/keys")
		})
	})
}

// createOnConflictInsertsInTheOrderTheTargetSorts: a create inserts its rows
// in the order the target's column sorts them, not their texts', so two
// creates that spell the same rows differently still insert them in one order
// (createOnConflictInsertsInTheTargetsOrder). By their texts "B" comes before
// "a": the create would insert B, then wait on the transaction's a, which goes
// on to wait on B.
func createOnConflictInsertsInTheOrderTheTargetSorts(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, target := range spelledTargets() {
			t.Run(target.name, func(t *testing.T) {
				f := openSpelledMembers(t, b, target, "citext", []string{"x1", "x2", "x3"})
				ctx := t.Context()
				tx, err := f.p.Begin(ctx)
				require.NoError(t, err)
				in, err := f.members.In(tx)
				require.NoError(t, err)
				_, err = in.Create(ctx, kit.Batch(t, f.members, f.batch(memberRow{"a", 7, "first"})), quarry.Scope{})
				require.NoError(t, err)

				var got spelledOutcome
				var upsertErr error
				var wg sync.WaitGroup
				wg.Go(func() {
					got, upsertErr = f.create(t, quarry.MergeExisting(quarry.MergeMembers("name")), memberRow{"B", 8, "second"}, memberRow{"a", 7, "second"})
				})
				require.Eventually(t, func() bool {
					var waiting int
					row := f.db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE '%sp_members%'`)
					scanErr := row.Scan(&waiting)
					blocked := scanErr == nil && waiting > 0
					return blocked
				}, 10*time.Second, 10*time.Millisecond, "the create waits on the transaction's a")

				_, err = in.Create(ctx, kit.Batch(t, f.members, f.batch(memberRow{"b", 8, "first"})), quarry.Scope{})
				require.NoError(t, err, "the waiting create holds no b")
				require.NoError(t, tx.Commit(ctx))
				wg.Wait()
				require.NoError(t, upsertErr)
				assert.Equal(t, spelledOutcome{updated: []string{"b", "a"}, indexes: quarry.CreateIndexes{Updated: []int{0, 1}}}, got)
			})
		}
	})
}

// createOnConflictRefusesATargetItsIndexTellsApart: a target whose index tells
// apart texts its column holds equal is E2131, naming the column, before any
// statement: one create row could then conflict with two rows. An index that
// holds equal what the column tells apart is a conflict the create cannot
// read, which fails it as a plain create's does. A collation no key of quarry's
// takes is a target's as any other is.
func createOnConflictRefusesATargetItsIndexTellsApart(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		type target struct {
			name, column, index string
			// handle is the row's to create beside a stored "ABC".
			handle  string
			refused bool
			// left is the stored row's name afterwards.
			left string
		}
		targets := []target{
			{name: "a finer index", column: "TEXT COLLATE NOCASE", index: "handle COLLATE BINARY", handle: "abc", refused: true, left: "one"},
			{name: "a finer index in another way", column: "TEXT COLLATE NOCASE", index: "handle COLLATE RTRIM", handle: "abc", refused: true, left: "one"},
			{name: "a coarser index", column: "TEXT", index: "handle COLLATE NOCASE", handle: "abc", left: "one"},
			{name: "RTRIM", column: "TEXT COLLATE RTRIM", index: "handle", handle: "ABC  ", left: "x"},
		}
		if b.Engine == kit.Postgres {
			targets = []target{
				{name: "a finer operator class", column: "citext", index: "handle text_ops", handle: "abc", refused: true, left: "one"},
				{name: "a finer collation", column: "TEXT COLLATE sp_no_case", index: `handle COLLATE "C"`, handle: "abc", refused: true, left: "one"},
				{name: "a coarser index", column: "TEXT", index: "handle COLLATE sp_no_case", handle: "abc", left: "one"},
			}
		}
		for _, tt := range targets {
			t.Run(tt.name, func(t *testing.T) {
				recorder := &kit.StageRecorder{}
				p, db := b.With(kit.Observing(recorder)).Open(t)
				createLooseTypes(t, b, db)
				dbtest.Exec(t, db, "CREATE TABLE sp_members (id TEXT NOT NULL PRIMARY KEY, handle "+tt.column+" NOT NULL, name TEXT NOT NULL)",
					"CREATE UNIQUE INDEX "+spelledHandle+" ON sp_members ("+tt.index+")",
					"INSERT INTO sp_members (id, handle, name) VALUES ('m0', 'ABC', 'one')")
				members, err := quarry.New[indexedMember](p, "sp_members", quarry.ClientKeys(), quarry.Unique(spelledHandle, "handle"))
				require.NoError(t, err)
				require.NoError(t, p.Check(t.Context()))
				recorder.Take(t)
				_, err = members.Create(t.Context(), kit.Batch(t, members, `[{"id":"m0","handle":"`+tt.handle+`","name":"x"}]`), quarry.Scope{}, quarry.OnConflict(spelledHandle, quarry.MergeExisting()))
				switch {
				case tt.left == "x":
					require.NoError(t, err)
				case !tt.refused:
					require.ErrorIs(t, err, quarry.ErrConflict)
				default:
					kit.RequireParseCode(t, err, quarryerr.CodeConflictTargetUnusable)
					require.ErrorContains(t, err, "column handle holds equal")
					refused := refusalOf(t, err)
					assert.Equal(t, spelledHandle, refused.Details[quarryerr.DetailConstraint])
					assert.Equal(t, exchange.ParamOnConflict, refused.Details[quarryerr.DetailParameter])
					assert.Empty(t, statementStages(recorder.Take(t)))
				}
				assert.Equal(t, []string{tt.left}, dbtest.QueryRows[string](t, db, "SELECT name FROM sp_members"))
			})
		}
	})
}

// indexedMember is spelledMember's key, handle and name.
type indexedMember struct {
	ID     string `json:"id"     db:"id"     quarry:"filter,sort"`
	Handle string `json:"handle" db:"handle" quarry:"filter,patch"`
	Name   string `json:"name"   db:"name"   quarry:"filter,sort,patch"`
}
