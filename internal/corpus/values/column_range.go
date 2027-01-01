//go:build integration

package values

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/quarryerr"
)

// The cases of a value its column cannot hold: PostgreSQL and CockroachDB
// refuse a string past its column's length and a number outside its range,
// as the request's when its body gave the value and as the server's when
// the server filled the column. SQLite stores both.

// narrowItem is a row of cr_items, whose columns declare less than the
// members' Go types hold.
type narrowItem struct {
	ID    string   `json:"id"    db:"id"    quarry:"filter,sort"`
	Name  *string  `json:"name"  db:"name"  quarry:"patch"`
	Count *int64   `json:"count" db:"amount" quarry:"patch"`
	Price *float64 `json:"price" db:"price" quarry:"patch"`
	Tags  []string `json:"tags"  db:"tags"  quarry:"patch" patch_ops:"replace,remove,array_append"`
}

// stampedNarrow is a row of cr_stamped, whose stamp is the server's to write
// and whose version the server counts.
type stampedNarrow struct {
	ID      string  `json:"id"      db:"id"      quarry:"filter,sort"`
	Name    *string `json:"name"    db:"name"    quarry:"patch"`
	Stamp   *string `json:"stamp"   db:"stamp"   quarry:"server"`
	Version int64   `json:"version" db:"version" quarry:"filter"`
}

// narrow is column declared as declared on the databases that hold a value
// to what its column declares.
func narrow(column kit.SQLColumn, declared string) kit.SQLColumn {
	narrowed := column.Holding(kit.Postgres, declared).Holding(kit.Cockroach, declared)
	return narrowed
}

// outOfRange is what a ConstraintRange violation reports, but for the driver's
// error under it.
type outOfRange struct {
	Table   string
	Kind    quarryerr.ConstraintKind
	Columns []string
	Members []string
	Index   int
}

// assertRefusedValue asserts err is the violation want of a column's range,
// under the *quarryerr.StatementError of the stage statement, and answered 422
// with E2138 naming want's member and row.
func assertRefusedValue(t *testing.T, err error, statement string, want outOfRange) {
	t.Helper()
	got := outOfRangeOf(t, err, statement)
	assert.Equal(t, want, got)
	coded, ok := exchange.Coded(err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, quarryerr.CodeValueOutOfRange.String(), coded.Code)
	assert.Equal(t, "/"+want.Members[0], coded.Path)
	assert.Equal(t, want.Members, coded.Details["members"])
	if want.Index < 0 {
		assert.Nil(t, coded.Index)
	} else {
		require.NotNil(t, coded.Index)
		assert.Equal(t, want.Index, *coded.Index)
	}
	cause := errors.Unwrap(errors.Unwrap(err))
	if cause != nil {
		assert.NotContains(t, coded.Message, cause.Error(), "the database's message is the cause's alone")
	}
	res, problemErr := exchange.Problem(err)
	require.NoError(t, problemErr)
	assert.Equal(t, http.StatusUnprocessableEntity, res.Status)
}

// outOfRangeOf is the range violation err holds.
func outOfRangeOf(t *testing.T, err error, statement string) outOfRange {
	t.Helper()
	stmt, ok := errors.AsType[*quarryerr.StatementError](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, statement, stmt.Statement, "the stage whose statement the database refused")
	ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
	require.True(t, ok, "%v", err)
	assert.NotErrorIs(t, err, quarry.ErrConflict)
	got := outOfRange{Table: ce.Table, Kind: ce.Kind, Columns: ce.Columns, Members: ce.Members, Index: ce.Index}
	return got
}

// columnRangeRefusesTheRequestsValue: a create, a patch, a batch update, a
// replace and an upsert that give a column a value it cannot hold are refused
// with E2138 naming the member and the row, and write nothing, on the databases
// that hold a value to its column's declaration; SQLite stores it.
func columnRangeRefusesTheRequestsValue(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		b.Load(t, db, kit.SQLTable{Name: "cr_items", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(),
			narrow(kit.Column[*string]("name"), "varchar(5)"),
			narrow(kit.Column[*int64]("amount"), "int4"),
			narrow(kit.Column[*float64]("price"), "numeric(5,2)"),
			narrow(kit.Column[[]string]("tags"), "varchar(5)[]"),
		}}, [][]any{{"r1", "one", int64(1), 1.5, nil}, {"r2", "two", int64(2), 2.5, nil}})
		items := quarry.MustNew[narrowItem](p, "cr_items", quarry.ClientKeys())
		require.NoError(t, p.Check(t.Context()))
		ctx := t.Context()
		scope := quarry.Scope{}
		stored := func(t *testing.T) []narrowItem {
			t.Helper()
			page := kit.ListPage(t, items, kit.ListAll(t, items), scope)
			return page.Items
		}

		for _, tc := range []struct {
			name, member, column string
			// fits are the member's values the column holds, spaces past a
			// length limit among them, which the database cuts.
			fits, refused string
		}{
			{"a string past its length", "name", "name", `"abcde "`, `"toolong"`},
			{"a string of more characters than its length", "name", "name", `"ééééé"`, `"éééééé"`},
			{"a number past int4", "count", "amount", `2147483647`, `2147483648`},
			{"a number below int4", "count", "amount", `-2147483648`, `-2147483649`},
			{"a number of too many digits", "price", "price", `999.994`, `999.995`},
			{"an element past its length", "tags", "tags", `["ok","abcde"]`, `["ok","toolong"]`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				body := func(value string) string {
					member := `"` + tc.member + `":` + value
					return member
				}
				patch, err := items.Table().ParseMergePatch([]byte("{" + body(tc.refused) + "}"))
				require.NoError(t, err)
				if !b.PostgresFamily() {
					id := "new " + tc.name
					_, err = items.Create(ctx, kit.Batch(t, items, `[{"id":"`+id+`",`+body(tc.refused)+`}]`), scope)
					require.NoError(t, err)
					_, err = items.Update(ctx, patch, quarry.ByID("r1"), scope)
					require.NoError(t, err)
					for _, key := range []string{id, "r1"} {
						row, getErr := items.Get(ctx, nil, quarry.Key{key}, scope)
						require.NoError(t, getErr)
						members, encodeErr := json.Marshal(row.Item)
						require.NoError(t, encodeErr)
						var held map[string]json.RawMessage
						require.NoError(t, json.Unmarshal(members, &held))
						assert.JSONEq(t, tc.refused, string(held[tc.member]), "SQLite holds no value to its column's length or range")
					}
					return
				}
				before := stored(t)
				refused := func(index int) outOfRange {
					want := outOfRange{Table: "cr_items", Kind: quarryerr.ConstraintRange, Columns: []string{tc.column}, Members: []string{tc.member}, Index: index}
					return want
				}
				fitting, err := items.Table().ParseMergePatch([]byte("{" + body(tc.fits) + "}"))
				require.NoError(t, err)

				_, err = items.Create(ctx, kit.Batch(t, items, `[{"id":"n1",`+body(tc.refused)+`}]`), scope)
				assertRefusedValue(t, err, "insert", refused(0))
				_, err = items.Create(ctx, kit.Batch(t, items, `[{"id":"n1",`+body(tc.fits)+`},{"id":"n2"},{"id":"n3",`+body(tc.refused)+`}]`), scope)
				assertRefusedValue(t, err, "insert", refused(2))
				_, err = items.Update(ctx, patch, quarry.ByID("r1"), scope)
				assertRefusedValue(t, err, "owner", refused(-1))
				// The batch runs in key order: the row named is the call's.
				_, err = items.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{"r2"}, Patch: patch}, {Key: quarry.Key{"r1"}, Patch: fitting}}, scope)
				assertRefusedValue(t, err, "owner", refused(0))
				if strings.HasPrefix(tc.refused, "[") {
					appended, parseErr := items.Table().ParsePatch([]byte(`[{"op":"array_append","path":"/tags","value":"toolong"}]`))
					require.NoError(t, parseErr)
					_, err = items.Update(ctx, appended, quarry.ByID("r1"), scope)
					assertRefusedValue(t, err, "owner", refused(-1))
				}
				replace, err := items.Table().ParseReplace([]byte("{" + body(tc.refused) + "}"))
				require.NoError(t, err)
				_, err = items.Replace(ctx, replace, quarry.Key{"r1"}, scope)
				assertRefusedValue(t, err, "owner", refused(-1))
				_, err = items.Create(ctx, kit.Batch(t, items, `[{"id":"n1"},{"id":"r1",`+body(tc.refused)+`}]`), scope, quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
				require.Error(t, err)
				ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
				require.True(t, ok, "%v", err)
				assert.Equal(t, []string{tc.member}, ce.Members)
				assert.Equal(t, 1, ce.Index, "the row of the create, not of the statement that merged it")
				assert.Equal(t, before, stored(t), "nothing is written")

				_, err = items.Update(ctx, fitting, quarry.ByID("r1"), scope)
				require.NoError(t, err, "a value the column holds")
			})
		}
	})
}

// columnRangeOfTheServersValue: a value the server fills a column with that
// the column cannot hold is the server's failure: uncoded, naming the column
// it can tell and no member, whatever the body gave beside it.
func columnRangeOfTheServersValue(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		b.Load(t, db, kit.SQLTable{Name: "cr_stamped", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(),
			narrow(kit.Column[*string]("name"), "varchar(5)"),
			narrow(kit.Column[*string]("stamp"), "varchar(5)"),
			narrow(kit.Column[int64]("version").Required(), "int2"),
		}}, [][]any{{"full", "one", nil, int64(32767)}})
		ctx := t.Context()
		scope := quarry.Scope{}
		filled := quarry.MustNew[stampedNarrow](p, "cr_stamped", quarry.ClientKeys(), quarry.VersionColumn("version"),
			quarry.Default("stamp", strings.Repeat("s", 6)))
		require.NoError(t, p.Check(ctx))
		_, createErr := filled.Create(ctx, kit.Batch(t, filled, `[{"id":"n1"},{"id":"n2","name":"ok"}]`), scope)
		rename, err := filled.Table().ParseMergePatch([]byte(`{"name":"new"}`))
		require.NoError(t, err)
		_, updateErr := filled.Update(ctx, rename, quarry.ByID("full"), scope)
		if !b.PostgresFamily() {
			require.NoError(t, createErr)
			require.NoError(t, updateErr)
			return
		}
		for _, tc := range []struct {
			name      string
			err       error
			statement string
			want      outOfRange
		}{
			{"a default past its column's length", createErr, "insert",
				outOfRange{Table: "cr_stamped", Kind: quarryerr.ConstraintRange, Columns: []string{"stamp"}, Index: 0}},
			{"a version past its column's range", updateErr, "owner",
				outOfRange{Table: "cr_stamped", Kind: quarryerr.ConstraintRange, Index: -1}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				assert.Equal(t, tc.want, outOfRangeOf(t, tc.err, tc.statement))
				_, coded := exchange.Coded(tc.err)
				assert.False(t, coded, "the server's value, so no client's refusal")
			})
		}
	})
}

// taggedNarrow is a row of cr_tagged, whose tags are the pairs of
// cr_row_tags.
type taggedNarrow struct {
	ID   string   `json:"id"   db:"id" quarry:"filter,sort"`
	Tags []string `json:"tags" db:"-"  quarry:"patch" relation:"cr_row_tags,row_id,tag_id"`
}

// numberedNarrow is a row whose related keys are numbers wider than the column
// their pairs keep them in.
type numberedNarrow struct {
	ID      string  `json:"id"      db:"id" quarry:"filter,sort"`
	Numbers []int64 `json:"numbers" db:"-"  quarry:"patch" relation:"cr_row_numbers,row_id,number_id"`
}

// totalled is a row of cr_totals, whose total the database computes from
// members that each fit their own columns.
type totalled struct {
	ID    string `json:"id"    db:"id"     quarry:"filter,sort"`
	Price int64  `json:"price" db:"price"  quarry:"patch"`
	Count int64  `json:"count" db:"amount" quarry:"patch"`
}

// columnRangeOfWhatAMemberLeadsTo: a key a relation's member names that the
// pair table cannot hold is that member's, and a computed column the members
// overflow names every member that may have.
func columnRangeOfWhatAMemberLeadsTo(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		ctx := t.Context()
		scope := quarry.Scope{}
		b.Load(t, db, kit.SQLTable{Name: "cr_tagged", Key: []string{"id"}, Columns: []kit.SQLColumn{kit.Column[string]("id").Required()}},
			[][]any{{"r1"}})
		b.Load(t, db, kit.SQLTable{Name: "cr_row_tags", Key: []string{"row_id", "tag_id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("row_id").Required(), narrow(kit.Column[string]("tag_id").Required(), "varchar(5)"),
		}}, nil)
		b.Load(t, db, kit.SQLTable{Name: "cr_row_numbers", Key: []string{"row_id", "number_id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("row_id").Required(), narrow(kit.Column[int64]("number_id").Required(), "int4"),
		}}, nil)
		_, err := db.ExecContext(ctx, `CREATE TABLE cr_totals (id text PRIMARY KEY, price int4 NOT NULL, amount int4 NOT NULL,
			total int4 GENERATED ALWAYS AS (price * amount) STORED)`)
		require.NoError(t, err)
		tagged := quarry.MustNew[taggedNarrow](p, "cr_tagged", quarry.ClientKeys())
		numbered := quarry.MustNew[numberedNarrow](p, "cr_tagged", quarry.ClientKeys())
		totals := quarry.MustNew[totalled](p, "cr_totals", quarry.ClientKeys())
		require.NoError(t, p.Check(ctx))
		retag, err := tagged.Table().ParseMergePatch([]byte(`{"tags":["ok","toolong"]}`))
		require.NoError(t, err)
		tag := outOfRange{Table: "cr_tagged", Kind: quarryerr.ConstraintRange, Columns: []string{"tag_id"}, Members: []string{"tags"}}

		_, createErr := tagged.Create(ctx, kit.Batch(t, tagged, `[{"id":"n1","tags":["ok"]},{"id":"n2","tags":["ok","toolong"]}]`), scope)
		tag.Index = 1
		assertRefusedValue(t, createErr, "relations", tag)
		_, updateErr := tagged.Update(ctx, retag, quarry.ByID("r1"), scope)
		tag.Index = -1
		assertRefusedValue(t, updateErr, "relations", tag)
		assert.Empty(t, b.TableRows(t, db, "cr_row_tags", "row_id"), "no pair is written")

		renumber, err := numbered.Table().ParseMergePatch([]byte(`{"numbers":[7,9999999999]}`))
		require.NoError(t, err)
		number := outOfRange{Table: "cr_tagged", Kind: quarryerr.ConstraintRange, Columns: []string{"number_id"}, Members: []string{"numbers"}, Index: -1}
		_, numberErr := numbered.Update(ctx, renumber, quarry.ByID("r1"), scope)
		assertRefusedValue(t, numberErr, "relations", number)
		assert.Empty(t, b.TableRows(t, db, "cr_row_numbers", "row_id"), "no pair is written")

		_, overflowErr := totals.Create(ctx, kit.Batch(t, totals, `[{"id":"n1","price":100000,"count":100000}]`), scope)
		got := outOfRangeOf(t, overflowErr, "insert")
		assert.Equal(t, outOfRange{Table: "cr_totals", Kind: quarryerr.ConstraintRange, Members: []string{"id", "price", "count"}}, got)
		coded, ok := exchange.Coded(overflowErr)
		require.True(t, ok)
		assert.Equal(t, quarryerr.CodeValueOutOfRange.String(), coded.Code)
		assert.Empty(t, coded.Path, "no one member is known to be the refused one")
	})
}

// measured is a row of cr_measured, whose members hold more than its real
// columns, and so do the keys of its relation's pair table.
type measured struct {
	ID     string    `json:"id"     db:"id"     quarry:"filter,sort"`
	Ratio  *float64  `json:"ratio"  db:"ratio"  quarry:"patch"`
	Ratios []float64 `json:"ratios" db:"ratios" quarry:"patch" patch_ops:"replace,remove,array_append"`
	Marks  []float64 `json:"marks"  db:"-"      quarry:"patch" relation:"cr_row_marks,row_id,mark"`
}

// calibrated is a row of cr_measured whose ratio the server fills.
type calibrated struct {
	ID    string   `json:"id"    db:"id"    quarry:"filter,sort"`
	Ratio *float64 `json:"ratio" db:"ratio" quarry:"server"`
}

// columnRangeOfAReal: a number a real column holds only as an infinity or as
// zero is refused with E2138 naming the member and the row, and nothing is
// written. PostgreSQL refuses it; CockroachDB would store the infinity or the
// zero, so quarry refuses it there before any statement. SQLite's REAL is a
// double.
func columnRangeOfAReal(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		ctx := t.Context()
		scope := quarry.Scope{}
		b.Load(t, db, kit.SQLTable{Name: "cr_measured", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), narrow(kit.Column[*float64]("ratio"), "real"), narrow(kit.Column[[]float64]("ratios"), "real[]"),
		}}, [][]any{{"r1", 0.5, nil}, {"r2", 0.25, nil}})
		b.Load(t, db, kit.SQLTable{Name: "cr_row_marks", Key: []string{"row_id", "mark"}, Columns: []kit.SQLColumn{
			kit.Column[string]("row_id").Required(), narrow(kit.Column[float64]("mark").Required(), "real"),
		}}, nil)
		rows := quarry.MustNew[measured](p, "cr_measured", quarry.ClientKeys())
		require.NoError(t, p.Check(ctx))
		stored := func(t *testing.T) []measured {
			t.Helper()
			page := kit.ListPage(t, rows, kit.ListAll(t, rows), scope)
			return page.Items
		}

		for _, tc := range []struct{ name, member, fits, refused, statement string }{
			{"past the greatest real", "ratio", `3.4028234e38`, `3.5e38`, "owner"},
			{"below the least real", "ratio", `-3.4028234e38`, `-1e300`, "owner"},
			{"nearer zero than any real", "ratio", `1e-45`, `1e-300`, "owner"},
			{"an element", "ratios", `[0,1.5]`, `[1.5,1e300]`, "owner"},
			{"a relation's key", "marks", `[1.5]`, `[1.5,1e300]`, "relations"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				body := func(value string) string {
					member := `"` + tc.member + `":` + value
					return member
				}
				patch, err := rows.Table().ParseMergePatch([]byte("{" + body(tc.refused) + "}"))
				require.NoError(t, err)
				fitting, err := rows.Table().ParseMergePatch([]byte("{" + body(tc.fits) + "}"))
				require.NoError(t, err)
				if !b.PostgresFamily() {
					_, err = rows.Update(ctx, patch, quarry.ByID("r1"), scope)
					require.NoError(t, err)
					return
				}
				before := stored(t)
				column := tc.member
				if tc.statement == "relations" {
					column = "mark"
				}
				refused := func(t *testing.T, err error, statement string, index int) {
					t.Helper()
					want := outOfRange{Table: "cr_measured", Kind: quarryerr.ConstraintRange, Columns: []string{column}, Members: []string{tc.member}, Index: index}
					if b.Engine == kit.Cockroach {
						_, sent := errors.AsType[*quarryerr.StatementError](err)
						assert.False(t, sent, "no statement is sent: %v", err)
						err = &quarryerr.StatementError{Table: "cr_measured", Statement: statement, Err: err}
					}
					assertRefusedValue(t, err, statement, want)
				}
				inserting := tc.statement
				if inserting == "owner" {
					inserting = "insert"
				}

				_, err = rows.Create(ctx, kit.Batch(t, rows, `[{"id":"n1",`+body(tc.fits)+`},{"id":"n2"},{"id":"n3",`+body(tc.refused)+`}]`), scope)
				refused(t, err, inserting, 2)
				_, err = rows.Update(ctx, patch, quarry.ByID("r1"), scope)
				refused(t, err, tc.statement, -1)
				replace, err := rows.Table().ParseReplace([]byte("{" + body(tc.refused) + "}"))
				require.NoError(t, err)
				_, err = rows.Replace(ctx, replace, quarry.Key{"r1"}, scope)
				refused(t, err, tc.statement, -1)
				if tc.statement == "owner" {
					_, err = rows.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{"r2"}, Patch: patch}, {Key: quarry.Key{"r1"}, Patch: fitting}}, scope)
					refused(t, err, tc.statement, 0)
				}
				if tc.member == "ratios" {
					appended, parseErr := rows.Table().ParsePatch([]byte(`[{"op":"array_append","path":"/ratios","value":1e300}]`))
					require.NoError(t, parseErr)
					_, err = rows.Update(ctx, appended, quarry.ByID("r1"), scope)
					refused(t, err, tc.statement, -1)
				}
				_, err = rows.Create(ctx, kit.Batch(t, rows, `[{"id":"n1"},{"id":"r1",`+body(tc.refused)+`}]`), scope, quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
				ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
				require.True(t, ok, "%v", err)
				assert.Equal(t, []string{tc.member}, ce.Members)
				assert.Equal(t, before, stored(t), "nothing is written")

				_, err = rows.Update(ctx, fitting, quarry.ByID("r1"), scope)
				require.NoError(t, err, "a value the column holds")
			})
		}

		t.Run("the server's", func(t *testing.T) {
			filled := quarry.MustNew[calibrated](p, "cr_measured", quarry.ClientKeys(), quarry.Default("ratio", 1e300))
			_, err := filled.Create(ctx, kit.Batch(t, filled, `[{"id":"s1"}]`), scope)
			if !b.PostgresFamily() {
				require.NoError(t, err)
				return
			}
			ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, []string{"ratio"}, ce.Columns)
			assert.Empty(t, ce.Members)
			_, coded := exchange.Coded(err)
			assert.False(t, coded, "the server's value, so no client's refusal")
		})
	})
}

// longName is a row of a table whose name a request may give ten characters.
type longName struct {
	ID   string   `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string   `json:"name" db:"name" quarry:"patch" maxlen:"10"`
	Tags []string `json:"tags" db:"tags" quarry:"patch" maxlen:"10"`
}

// unboundedName is longName with no bound of its own.
type unboundedName struct {
	ID   string   `json:"id"   db:"id"   quarry:"filter,sort"`
	Name string   `json:"name" db:"name" quarry:"patch"`
	Tags []string `json:"tags" db:"tags" quarry:"patch"`
}

// columnRangeCheckHoldsMaxlen: the catalog check refuses a field whose maxlen
// is above the length its column declares, and leaves alone one that declares
// no maxlen, or whose column declares no less.
func columnRangeCheckHoldsMaxlen(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, tc := range []struct {
			table, name, tags string
			want              []string
		}{
			{"cr_len_equal", "varchar(10)", "varchar(10)[]", nil},
			{"cr_len_none", "text", "text[]", nil},
			{"cr_len_short", "varchar(5)", "char(4)[]", []string{
				"quarry: cr_len_short: declares maxlen 10 on field Name, which table cr_len_short does not hold: column name is character varying of length 5",
				"quarry: cr_len_short: declares maxlen 10 on field Tags, which table cr_len_short does not hold: column tags is character[] of length 4",
			}},
			{"cr_len_domain", "cr_short", "text[]", []string{
				"quarry: cr_len_domain: declares maxlen 10 on field Name, which table cr_len_domain does not hold: column name is character varying of length 9",
			}},
		} {
			t.Run(tc.table, func(t *testing.T) {
				p, db := b.Open(t)
				ctx := t.Context()
				if b.PostgresFamily() {
					_, err := db.ExecContext(ctx, "CREATE DOMAIN cr_short AS varchar(9)")
					require.NoError(t, err)
				}
				b.Create(t, db, kit.SQLTable{Name: tc.table, Key: []string{"id"}, Columns: []kit.SQLColumn{
					kit.Column[string]("id").Required(), narrow(kit.Column[string]("name").Required(), tc.name), narrow(kit.Column[[]string]("tags"), tc.tags),
				}})
				quarry.MustNew[unboundedName](p, tc.table, quarry.ClientKeys())
				require.NoError(t, p.Check(ctx), "a field that declares no maxlen")
				quarry.MustNew[longName](p, tc.table, quarry.ClientKeys())
				err := p.Check(ctx)
				if len(tc.want) == 0 || !b.PostgresFamily() {
					require.NoError(t, err)
					return
				}
				require.Error(t, err)
				_, ok := errors.AsType[*quarryerr.DeclarationError](err)
				assert.True(t, ok, "%v", err)
				assert.Equal(t, tc.want, strings.Split(err.Error(), "\n"))
			})
		}
	})
}
