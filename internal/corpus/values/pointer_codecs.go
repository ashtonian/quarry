//go:build integration

package values

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/exchangetest"
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// pointerMoney writes itself as "1.23" through a method of its pointer. It
// reads its fields' form too, so a write that missed the method is read
// back with no error: only the stored text tells.
type pointerMoney struct {
	Cents int64 `json:"cents"`
}

func (m *pointerMoney) MarshalJSON() ([]byte, error) {
	data := fmt.Appendf(nil, `"%d.%02d"`, m.Cents/100, m.Cents%100)
	return data, nil
}

func (m *pointerMoney) UnmarshalJSON(data []byte) error {
	if data[0] == '{' {
		type fields pointerMoney
		err := json.Unmarshal(data, (*fields)(m))
		return err
	}
	var units, cents int64
	_, err := fmt.Sscanf(string(data), `"%d.%02d"`, &units, &cents)
	m.Cents = units*100 + cents
	return err
}

// pointerDoc holds the type by value, where encoding/json reaches it only
// through the document's address.
type pointerDoc struct {
	Held   pointerMoney   `json:"held"`
	Listed []pointerMoney `json:"listed"`
}

type pointerRow struct {
	ID    string         `json:"id"    db:"id"    quarry:"filter,sort"`
	Value pointerMoney   `json:"value" db:"value" quarry:"patch" patch_ops:"replace,copy"`
	Ptr   *pointerMoney  `json:"ptr"   db:"ptr"   quarry:"patch"`
	Doc   pointerDoc     `json:"doc"   db:"doc"   quarry:"patch"`
	List  []pointerMoney `json:"list"  db:"list"  quarry:"patch"`
	Big   *big.Int       `json:"big"   db:"big"   quarry:"patch"`
	Sum   big.Int        `json:"sum"   db:"sum"   quarry:"patch"`
}

// pointerRowOf is row id with every member holding cents.
func pointerRowOf(id string, cents int64) pointerRow {
	money := pointerMoney{Cents: cents}
	row := pointerRow{
		ID: id, Value: money, Ptr: &pointerMoney{Cents: cents},
		Doc:  pointerDoc{Held: money, Listed: []pointerMoney{money}},
		List: []pointerMoney{money}, Big: big.NewInt(cents), Sum: *big.NewInt(cents),
	}
	return row
}

// pointerMembers is pointerRowOf's row as its JSON writes it, without its
// key, and values the same members as Go values.
func pointerMembers(cents int64) (body map[string]string, values map[string]any) {
	money := fmt.Sprintf(`"%d.%02d"`, cents/100, cents%100)
	number := fmt.Sprint(cents)
	body = map[string]string{
		"value": money, "ptr": money, "doc": `{"held":` + money + `,"listed":[` + money + `]}`, "list": `[` + money + `]`, "big": number, "sum": number,
	}
	row := pointerRowOf("", cents)
	values = map[string]any{"value": row.Value, "ptr": row.Ptr, "doc": row.Doc, "list": row.List, "big": row.Big, "sum": row.Sum}
	return body, values
}

// pointerCodecsStoreWhatTheMethodWrites: a field whose type writes its JSON
// through a method of its pointer stores, and answers, what the method
// writes, by every write a request or the server makes, whether the field
// holds the type or a pointer to it.
func pointerCodecsStoreWhatTheMethodWrites(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		p, db := b.Open(t)
		ctx, scope := t.Context(), quarry.Scope{}
		document := func(name string) kit.SQLColumn {
			column := kit.Column[map[string]any](name)
			return column
		}
		b.Load(t, db, kit.SQLTable{Name: "pc_rows", Key: []string{"id"}, Columns: []kit.SQLColumn{
			kit.Column[string]("id").Required(), document("value"), document("ptr"), document("doc"), document("list"), document("big"), document("sum"),
		}}, nil)
		rows := quarry.MustNew[pointerRow](p, "pc_rows", quarry.ClientKeys())
		require.NoError(t, p.Check(ctx))
		table := rows.Table()
		routes, err := exchange.Routes(rows, func(context.Context, exchange.Request) (quarry.Scope, error) {
			return scope, nil
		})
		require.NoError(t, err)
		router, err := exchangetest.NewRouter(exchangetest.Mount{Prefix: "/rows", Routes: routes})
		require.NoError(t, err)
		send := func(t *testing.T, method, path, media, body string) []byte {
			t.Helper()
			req := exchangetest.Request{Method: method, Path: path}
			if body != "" {
				req.ContentType, req.Body = media, json.RawMessage(body)
			}
			res, err := exchangetest.Record(ctx, router, req)
			require.NoError(t, err)
			require.Less(t, res.Status, 300, string(res.Body))
			return res.Body
		}
		object := func(members map[string]string) string {
			parts := make([]string, 0, len(members))
			for name, value := range members {
				parts = append(parts, `"`+name+`":`+value)
			}
			text := "{" + strings.Join(parts, ",") + "}"
			return text
		}
		operations := func(members map[string]string) string {
			parts := make([]string, 0, len(members))
			for name, value := range members {
				parts = append(parts, `{"op":"replace","path":"/`+name+`","value":`+value+`}`)
			}
			text := "[" + strings.Join(parts, ",") + "]"
			return text
		}
		// holds checks the row's columns and its answer over HTTP.
		holds := func(t *testing.T, id string, cents int64) {
			t.Helper()
			members, _ := pointerMembers(cents)
			columns := []string{"id", "value", "ptr", "doc", "list", "big", "sum"}
			for _, row := range b.TableRows(t, db, "pc_rows", columns...) {
				key := kit.ColumnText(t, row[0])
				if key != id {
					continue
				}
				for i, column := range columns[1:] {
					stored := kit.ColumnText(t, row[i+1])
					assert.JSONEq(t, members[column], stored, column)
				}
			}
			members["id"] = `"` + id + `"`
			answer := send(t, http.MethodGet, "/rows/"+id, "", "")
			assert.JSONEq(t, object(members), string(answer), "the answer")
		}
		seed := func(t *testing.T, id string) {
			t.Helper()
			row := pointerRowOf(id, 123)
			req, err := table.ServerCreateStruct(&row)
			require.NoError(t, err)
			_, err = rows.Create(ctx, []*quarry.CreateRequest{req}, scope)
			require.NoError(t, err)
			holds(t, id, 123)
		}

		merge, list, whole := "application/merge-patch+json", "application/json-patch+json", "application/json"
		body, values := pointerMembers(456)
		for _, tt := range []struct {
			name  string
			write func(t *testing.T, id string)
		}{
			{"put", func(t *testing.T, id string) { send(t, http.MethodPut, "/rows/"+id, whole, object(body)) }},
			{"merge", func(t *testing.T, id string) { send(t, http.MethodPatch, "/rows/"+id, merge, object(body)) }},
			{"json_patch", func(t *testing.T, id string) { send(t, http.MethodPatch, "/rows/"+id, list, operations(body)) }},
			{"go_merge", func(t *testing.T, id string) {
				_, err := rows.Update(ctx, quarry.Merge(values), quarry.ByID(id), scope)
				require.NoError(t, err)
			}},
			{"go_patch", func(t *testing.T, id string) {
				parsed, err := table.ServerPatchMap(values)
				require.NoError(t, err)
				_, err = rows.Update(ctx, parsed, quarry.ByID(id), scope)
				require.NoError(t, err)
			}},
			{"go_replace", func(t *testing.T, id string) {
				req, err := table.ServerReplaceMap(values)
				require.NoError(t, err)
				_, err = rows.Replace(ctx, req, quarry.Key{id}, scope)
				require.NoError(t, err)
			}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				seed(t, tt.name)
				tt.write(t, tt.name)
				holds(t, tt.name, 456)
			})
		}

		t.Run("creates", func(t *testing.T) {
			created, members := pointerMembers(789)
			created["id"] = `"post"`
			send(t, http.MethodPost, "/rows", whole, object(created))
			holds(t, "post", 789)

			members["id"] = "map"
			req, err := table.ServerCreateMap(members)
			require.NoError(t, err)
			_, err = rows.Create(ctx, []*quarry.CreateRequest{req}, scope)
			require.NoError(t, err)
			holds(t, "map", 789)

			req, err = table.ServerCreateStruct(pointerRowOf("struct", 789))
			require.NoError(t, err)
			_, err = rows.Create(ctx, []*quarry.CreateRequest{req}, scope)
			require.NoError(t, err)
			holds(t, "struct", 789)
		})

		t.Run("applied in memory", func(t *testing.T) {
			for name, change := range map[string]string{"whole": operations(body), "through the document": `[{"op":"copy","from":"/ptr","path":"/value"}]`} {
				parsed, err := table.ParsePatch([]byte(change))
				require.NoError(t, err, name)
				row := pointerRowOf("m", 123)
				row.Ptr.Cents = 456
				applied, err := rows.ApplyValidatedPatch(parsed, row)
				require.NoError(t, err, name)
				assert.Equal(t, int64(456), applied.Value.Cents, name)
			}
		})
	})
}
