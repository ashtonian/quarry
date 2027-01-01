//go:build integration

package values

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/exchangetest"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/rowtype"
)

// dated is a row of tr_rows, whose columns keep less of a second than its
// members do.
type dated struct {
	ID     string             `json:"id"     db:"id"     quarry:"filter,sort"`
	At     *time.Time         `json:"at"     db:"at"     quarry:"filter,patch"`
	Coarse *time.Time         `json:"coarse" db:"coarse" quarry:"patch"`
	Times  []time.Time        `json:"times"  db:"times"  quarry:"patch" patch_ops:"replace,remove,array_append"`
	Clock  *rowtype.LocalTime `json:"clock"  db:"clock"  quarry:"patch"`
	Days   []time.Time        `json:"days"   db:"-"      quarry:"filter,patch,include" relation:"tr_row_days,row_id,day"`
}

// timestampRangeAtTheEnd: the last instant of the year 9999 a column holds is
// written and read back over HTTP, and the first its rounding would carry into
// the next year, which no answer can write, is refused with E2138 naming the
// member, by every write, with nothing stored. So is a time of day a column of
// seconds rounds to 24:00:00. SQLite stores what was sent.
func timestampRangeAtTheEnd(t *testing.T, engine kit.Engine) {
	kit.RunInExecModes(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		ctx, scope := t.Context(), quarry.Scope{}
		b.Load(t, db, kit.SQLTable{Name: "tr_rows", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), kit.Column[*time.Time]("at"), narrow(kit.Column[*time.Time]("coarse"), "timestamptz(3)"),
			kit.Column[[]time.Time]("times"), narrow(kit.Column[*rowtype.LocalTime]("clock"), "time(0)"),
		}}, nil)
		b.Load(t, db, kit.SQLTable{Name: "tr_row_days", Key: []string{"row_id", "day"}, Columns: []kit.SQLColumn{
			kit.Column[string]("row_id").Required(), kit.Column[time.Time]("day").Required(),
		}}, nil)
		rows := quarry.MustNew[dated](p, "tr_rows", quarry.ClientKeys())
		require.NoError(t, p.Check(ctx))
		routes, err := exchange.Routes(rows, func(context.Context, exchange.Request) (quarry.Scope, error) {
			return scope, nil
		})
		require.NoError(t, err)
		router, err := exchangetest.NewRouter(exchangetest.Mount{Prefix: "/rows", Routes: routes})
		require.NoError(t, err)
		send := func(t *testing.T, method, path, media, body string) exchangetest.Response {
			t.Helper()
			req := exchangetest.Request{Method: method, Path: path}
			if body != "" {
				req.ContentType, req.Body = media, json.RawMessage(body)
			}
			res, sendErr := exchangetest.Record(ctx, router, req)
			require.NoError(t, sendErr)
			return res
		}
		for _, tc := range []struct {
			name, member, column string
			last, held, first    string
		}{
			{"a timestamp", "at", "at",
				`"9999-12-31T23:59:59.999999499Z"`, `"9999-12-31T23:59:59.999999Z"`, `"9999-12-31T23:59:59.9999995Z"`},
			{"a timestamp of another offset", "at", "at",
				`"9999-12-31T18:59:59.999999499-05:00"`, `"9999-12-31T23:59:59.999999Z"`, `"9999-12-31T22:59:59.999999999-01:00"`},
			{"a timestamp to the millisecond", "coarse", "coarse",
				`"9999-12-31T23:59:59.999499499Z"`, `"9999-12-31T23:59:59.999Z"`, `"9999-12-31T23:59:59.9995Z"`},
			{"an element", "times", "times",
				`["9999-12-31T23:59:59.999999499Z"]`, `["9999-12-31T23:59:59.999999Z"]`, `["2026-01-02T03:04:05Z","9999-12-31T23:59:59.999999999Z"]`},
			{"a relation's key", "days", "day",
				`["9999-12-31T23:59:59.999999499Z"]`, `["9999-12-31T23:59:59.999999Z"]`, `["9999-12-31T23:59:59.999999999Z"]`},
			{"a time of day to the second", "clock", "clock",
				`"23:59:59.499999"`, `"23:59:59"`, `"23:59:59.5"`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				merge, list, whole := "application/merge-patch+json", "application/json-patch+json", "application/json"
				with := func(id, value string) string {
					object := `{"id":"` + id + `","` + tc.member + `":` + value + `}`
					return object
				}
				change := func(value string) string {
					object := `{"` + tc.member + `":` + value + `}`
					return object
				}
				operation := func(value string) string {
					operations := `[{"op":"replace","path":"/` + tc.member + `","value":` + value + `}]`
					return operations
				}
				seed := tc.name + " seed"
				_, err := rows.Create(ctx, kit.Batch(t, rows, `[{"id":"`+seed+`"}]`), scope)
				require.NoError(t, err)
				path := "/rows/" + seed
				creates := []struct {
					name, body string
					index      int
				}{
					{"create", with(tc.name+" one", tc.first), 0},
					{"create of several", `[{"id":"` + tc.name + ` a"},` + with(tc.name+" b", tc.first) + `]`, 1},
				}
				changes := []struct {
					name, method, media string
					body                func(value string) string
				}{
					{"replace", http.MethodPut, whole, change},
					{"merge patch", http.MethodPatch, merge, change},
					{"json patch", http.MethodPatch, list, operation},
				}
				// member is what row id's answer holds for the member.
				member := func(t *testing.T, id string) string {
					t.Helper()
					req := exchangetest.Request{Method: http.MethodGet, Path: "/rows/" + id, Query: url.Values{filter.ParamInclude: {"days"}}}
					res, err := exchangetest.Record(ctx, router, req)
					require.NoError(t, err)
					require.Equal(t, http.StatusOK, res.Status, string(res.Body))
					members := res.Body
					if tc.member == "days" {
						var related struct {
							Relations json.RawMessage `json:"_relations"`
						}
						require.NoError(t, json.Unmarshal(res.Body, &related))
						members = related.Relations
					}
					var held map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(members, &held))
					value := string(held[tc.member])
					return value
				}
				stored := func(t *testing.T) string {
					t.Helper()
					res := send(t, http.MethodGet, "/rows", "", "")
					require.Equal(t, http.StatusOK, res.Status, string(res.Body))
					page := string(res.Body)
					return page
				}

				if b.PostgresFamily() {
					before := stored(t)
					// answered is res's refusal, and the batch row it names.
					answered := func(t *testing.T, res exchangetest.Response, write string) *int {
						t.Helper()
						assert.Equal(t, http.StatusUnprocessableEntity, res.Status, "%s: %s", write, res.Body)
						var refusal struct {
							Code, Path string
							Index      *int
							Details    struct{ Members []string }
						}
						require.NoError(t, json.Unmarshal(res.Body, &refusal), write)
						assert.Equal(t, quarryerr.CodeValueOutOfRange.String(), refusal.Code, write)
						assert.Equal(t, "/"+tc.member, refusal.Path, write)
						assert.Equal(t, []string{tc.member}, refusal.Details.Members, write)
						return refusal.Index
					}
					for _, w := range creates {
						res := send(t, http.MethodPost, "/rows", whole, w.body)
						index := answered(t, res, w.name)
						require.NotNil(t, index, w.name)
						assert.Equal(t, w.index, *index, w.name)
					}
					for _, w := range changes {
						res := send(t, w.method, path, w.media, w.body(tc.first))
						index := answered(t, res, w.name)
						assert.Nil(t, index, w.name)
					}
					refused := func(err error, index int) {
						t.Helper()
						ce, ok := errors.AsType[*quarryerr.ConstraintError](err)
						require.True(t, ok, "%v", err)
						got := outOfRange{Table: ce.Table, Kind: ce.Kind, Columns: ce.Columns, Members: ce.Members, Index: ce.Index}
						assert.Equal(t, outOfRange{Table: "tr_rows", Kind: quarryerr.ConstraintRange, Columns: []string{tc.column}, Members: []string{tc.member}, Index: index}, got)
						_, sent := errors.AsType[*quarryerr.StatementError](err)
						assert.False(t, sent, "no statement is sent: %v", err)
					}
					_, err = rows.Create(ctx, kit.Batch(t, rows, `[{"id":"`+tc.name+` a"},`+with(seed, tc.first)+`]`), scope, quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
					refused(err, 1)
					if tc.member != "days" {
						patch, parseErr := rows.Table().ParseMergePatch([]byte(change(tc.first)))
						require.NoError(t, parseErr)
						_, err = rows.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{seed}, Patch: patch}}, scope)
						refused(err, 0)
					}
					if tc.member == "times" {
						appended, parseErr := rows.Table().ParsePatch([]byte(`[{"op":"array_append","path":"/times","value":"9999-12-31T23:59:59.9999995Z"}]`))
						require.NoError(t, parseErr)
						_, err = rows.Update(ctx, appended, quarry.ByID(seed), scope)
						refused(err, -1)
					}
					assert.Equal(t, before, stored(t), "nothing is written")
				}

				sent := []string{tc.last}
				if !b.PostgresFamily() {
					sent = append(sent, tc.first)
				}
				for i, value := range sent {
					want := value
					if b.PostgresFamily() {
						want = tc.held
					}
					created := fmt.Sprintf("%s %d", tc.name, i)
					res := send(t, http.MethodPost, "/rows", whole, with(created, value))
					require.Equal(t, http.StatusCreated, res.Status, string(res.Body))
					assertHolds(t, want, member(t, created), "create")
					for _, w := range changes {
						res = send(t, w.method, path, w.media, w.body(value))
						require.Equal(t, http.StatusOK, res.Status, "%s: %s", w.name, res.Body)
						assertHolds(t, want, member(t, seed), w.name)
					}
				}
				stored(t)
			})
		}
	})
}

// assertHolds asserts got is want, JSON texts of a timestamp, a time of day or
// a list of timestamps, whatever offset either writes an instant in.
func assertHolds(t *testing.T, want, got, write string) {
	t.Helper()
	spelled := func(text string) []string {
		var values []string
		listed := strings.HasPrefix(text, "[")
		if !listed {
			text = "[" + text + "]"
		}
		require.NoError(t, json.Unmarshal([]byte(text), &values), "%s: %s", write, text)
		for i, value := range values {
			at, err := time.Parse(time.RFC3339Nano, value)
			if err == nil {
				values[i] = corevalue.FormatTimestamp(at)
			}
		}
		return values
	}
	assert.Equal(t, spelled(want), spelled(got), write)
}
