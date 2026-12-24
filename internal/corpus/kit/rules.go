//go:build integration

package kit

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/patch"
)

// PatchRow updates row a with body, a JSON Patch, or a merge patch where
// it is an object.
func (w RuleWriter[V]) PatchRow(t *testing.T, body string) error {
	parsed, err := w.Parse(body)
	if err != nil {
		return err
	}
	_, err = w.Resource.Update(t.Context(), parsed, quarry.ByID("a"), quarry.Scope{})
	return err
}

// Parse is body parsed as a JSON Patch, or as a merge patch where it is an
// object.
func (w RuleWriter[V]) Parse(body string, opts ...quarry.PatchOption) (*patch.ParsedPatch, error) {
	parse := w.Resource.Table().ParsePatch
	if strings.HasPrefix(body, "{") {
		parse = w.Resource.Table().ParseMergePatch
	}
	parsed, err := parse([]byte(body), opts...)
	return parsed, err
}

// Spelled is text, a stored document, decoded with each number as the text
// that spells it: two documents are equal spelled where they hold the same
// members, in any order, and spell each number alike.
func Spelled(t *testing.T, text string) any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var document any
	require.NoError(t, decoder.Decode(&document))
	return document
}

// The cases holding every write that sets a typed document whole to one
// rule: it stores the document as its type writes it, decoded into its Go
// type and encoded again, whichever path writes it.

// RuleAddress is a struct member of the documents below.
type RuleAddress struct {
	City string `json:"city"`
	Zip  string `json:"zip"`
}

// RulePointJSON is a struct that writes its column as JSON.
type RulePointJSON struct {
	X int `json:"x"`
	Y int `json:"y"`
}

func (p RulePointJSON) Value() (driver.Value, error) {
	data, err := json.Marshal(map[string]int{"x": p.X, "y": p.Y})
	text := string(data)
	return text, err
}

func (p *RulePointJSON) Scan(src any) error {
	text, err := ScannedText(src)
	if err != nil {
		return err
	}
	var members map[string]int
	err = json.Unmarshal([]byte(text), &members)
	p.X, p.Y = members["x"], members["y"]
	return err
}

// RulePointText is a struct that writes its column as "x:y".
type RulePointText struct {
	X int `json:"x"`
	Y int `json:"y"`
}

func (p RulePointText) Value() (driver.Value, error) {
	text := fmt.Sprintf("%d:%d", p.X, p.Y)
	return text, nil
}

func (p *RulePointText) Scan(src any) error {
	text, err := ScannedText(src)
	if err != nil {
		return err
	}
	_, err = fmt.Sscanf(text, "%d:%d", &p.X, &p.Y)
	return err
}

// RuleTagsJSON is a map that writes its column as JSON.
type RuleTagsJSON map[string]string

func (m RuleTagsJSON) Value() (driver.Value, error) {
	data, err := json.Marshal(map[string]string(m))
	text := string(data)
	return text, err
}

func (m *RuleTagsJSON) Scan(src any) error {
	text, err := ScannedText(src)
	if err != nil {
		return err
	}
	var members map[string]string
	err = json.Unmarshal([]byte(text), &members)
	*m = members
	return err
}

// RuleTagsText is a map that writes its column as "k=v;k=v".
type RuleTagsText map[string]string

func (m RuleTagsText) Value() (driver.Value, error) {
	parts := make([]string, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, k+"="+m[k])
	}
	text := strings.Join(parts, ";")
	return text, nil
}

func (m *RuleTagsText) Scan(src any) error {
	text, err := ScannedText(src)
	if err != nil {
		return err
	}
	members := RuleTagsText{}
	for _, part := range Split(text, ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			err = fmt.Errorf("ruleTagsText: %q is no k=v pair", part)
			return err
		}
		members[k] = v
	}
	*m = members
	return nil
}

// RuleStopsJSON is a list that writes its column as JSON.
type RuleStopsJSON []RuleAddress

func (l RuleStopsJSON) Value() (driver.Value, error) {
	data, err := json.Marshal([]RuleAddress(l))
	text := string(data)
	return text, err
}

func (l *RuleStopsJSON) Scan(src any) error {
	text, err := ScannedText(src)
	if err != nil {
		return err
	}
	var stops []RuleAddress
	err = json.Unmarshal([]byte(text), &stops)
	*l = stops
	return err
}

// RuleStopsText is a list that writes its column as "city/zip;city/zip".
type RuleStopsText []RuleAddress

func (l RuleStopsText) Value() (driver.Value, error) {
	parts := make([]string, len(l))
	for i, a := range l {
		parts[i] = a.City + "/" + a.Zip
	}
	text := strings.Join(parts, ";")
	return text, nil
}

func (l *RuleStopsText) Scan(src any) error {
	text, err := ScannedText(src)
	if err != nil {
		return err
	}
	stops := RuleStopsText{}
	for _, part := range Split(text, ";") {
		city, zip, ok := strings.Cut(part, "/")
		if !ok {
			err = fmt.Errorf("ruleStopsText: %q is no city/zip pair", part)
			return err
		}
		stops = append(stops, RuleAddress{City: city, Zip: zip})
	}
	*l = stops
	return nil
}

// RuleRow is a row of a table holding one value, v, of type V, and a note
// only the seeded row holds.
type RuleRow[V any] struct {
	ID   string  `json:"id"   db:"id"   quarry:"filter"`
	V    V       `json:"v"    db:"v"    quarry:"patch"`
	Note *string `json:"note" db:"note" quarry:"patch"`
}

// RuleNote is the note the seeded row holds.
const RuleNote = "kept"

// RuleTable is a table of rows of one kind of v: its name, v's column,
// the resource's options, and the text of v in the row a write over a
// stored row writes over.
type RuleTable struct {
	Name   string
	Column SQLColumn
	Opts   []quarry.Option
	Seed   string
}

// RuleBody is a v a write names, and want, when set, the JSON a read
// answers for it.
type RuleBody struct {
	Value string
	Want  string
}

// RuleRows is the resource over table, created afresh, and its database.
func RuleRows[V any](t *testing.T, b SQLBackend, table RuleTable) (*quarry.Resource[RuleRow[V]], *sql.DB) {
	t.Helper()
	provider, db := b.Open(t)
	columns := []SQLColumn{Column[string]("id").Required(), table.Column, Column[*string]("note")}
	b.Create(t, db, SQLTable{Name: table.Name, Key: []string{"id"}, Columns: columns})
	opts := append([]quarry.Option{quarry.ClientKeys()}, table.Opts...)
	r, err := quarry.New[RuleRow[V]](provider, table.Name, opts...)
	require.NoError(t, err)
	return r, db
}

// RuleHeld is what row a holds of v: its column's text, and the JSON a
// read answers for it.
type RuleHeld struct {
	Text string
	Read string
}

// RuleWriter writes rows of one table.
type RuleWriter[V any] struct {
	Backend  SQLBackend
	DB       *sql.DB
	Resource *quarry.Resource[RuleRow[V]]
	Table    RuleTable
}

// Reset empties the table, then, when seeded, stores row a holding the
// table's seed and RuleNote.
func (w RuleWriter[V]) Reset(t *testing.T, seeded bool) {
	t.Helper()
	if !seeded {
		w.Hold(t)
		return
	}
	w.Hold(t, RuleStored{ID: "a", Value: w.Table.Seed})
}

// RuleStored is a row the table holds: its id and v's text, NULL for nil.
type RuleStored struct {
	ID    string
	Value any
}

// Hold empties the table, then stores rows, each holding RuleNote.
func (w RuleWriter[V]) Hold(t *testing.T, rows ...RuleStored) {
	t.Helper()
	table := w.Backend.Dialect.QuoteIdent(w.Table.Name)
	_, err := w.DB.ExecContext(t.Context(), "DELETE FROM "+table)
	require.NoError(t, err)
	values := w.Backend.Dialect.Placeholder(1) + ", " + w.Backend.Placeholder(2, w.Table.Column) + ", " + w.Backend.Dialect.Placeholder(3)
	insert := "INSERT INTO " + table + " (id, v, note) VALUES (" + values + ")"
	for _, row := range rows {
		_, err = w.DB.ExecContext(t.Context(), insert, row.ID, row.Value, RuleNote)
		require.NoError(t, err)
	}
}

// selectA is the statement reading expr of the row its parameter names.
func (w RuleWriter[V]) selectA(expr string) string {
	query := "SELECT " + expr + " FROM " + w.Backend.Dialect.QuoteIdent(w.Table.Name) + " WHERE id = " + w.Backend.Dialect.Placeholder(1)
	return query
}

// Held is what row a holds of v.
func (w RuleWriter[V]) Held(t *testing.T) RuleHeld {
	t.Helper()
	held := w.HeldBy(t, "a")
	return held
}

// HeldBy is what row id holds of v.
func (w RuleWriter[V]) HeldBy(t *testing.T, id string) RuleHeld {
	t.Helper()
	var text sql.NullString
	require.NoError(t, w.DB.QueryRowContext(t.Context(), w.selectA("CAST(v AS TEXT)"), id).Scan(&text))
	row, err := w.Resource.Get(t.Context(), nil, quarry.Key{id}, quarry.Scope{})
	require.NoError(t, err)
	read, err := json.Marshal(row.Item.V)
	require.NoError(t, err)
	held := RuleHeld{Text: text.String, Read: string(read)}
	if !text.Valid {
		held.Text = "NULL"
	}
	return held
}

// Count is how many rows the table holds.
func (w RuleWriter[V]) Count(t *testing.T) int {
	t.Helper()
	var n int
	query := "SELECT COUNT(*) FROM " + w.Backend.Dialect.QuoteIdent(w.Table.Name)
	require.NoError(t, w.DB.QueryRowContext(t.Context(), query).Scan(&n))
	return n
}

// Note is row a's note.
func (w RuleWriter[V]) Note(t *testing.T) string {
	t.Helper()
	var note sql.NullString
	require.NoError(t, w.DB.QueryRowContext(t.Context(), w.selectA("note"), "a").Scan(&note))
	return note.String
}

// Decoded is row a naming v, decoded as a server's code would hold it.
func (w RuleWriter[V]) Decoded(t *testing.T, v string) RuleRow[V] {
	t.Helper()
	var row RuleRow[V]
	require.NoError(t, json.Unmarshal([]byte(`{"id":"a","v":`+v+`}`), &row))
	return row
}

// members is the body naming v as a server's code would build it, its
// numbers kept as written.
func (w RuleWriter[V]) members(t *testing.T, v string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(`{"id":"a","v":` + v + `}`))
	decoder.UseNumber()
	var members map[string]any
	require.NoError(t, decoder.Decode(&members))
	return members
}

// ruleInput is a create body's members as a server's own type holds
// them: the members the body names, and no others.
type ruleInput[V any] struct {
	ID string `json:"id"`
	V  V      `json:"v"`
}

// serverCreate is the create a server makes of req, a parsed body it
// validates as its own type: req's Members decoded into a ruleInput, then
// ServerCreateMap of the members the type holds.
func (w RuleWriter[V]) serverCreate(t *testing.T, req *quarry.CreateRequest) *quarry.CreateRequest {
	t.Helper()
	members, err := req.Members()
	require.NoError(t, err)
	var in ruleInput[V]
	require.NoError(t, json.Unmarshal(members, &in))
	made, err := w.Resource.Table().ServerCreateMap(map[string]any{"id": in.ID, "v": in.V})
	require.NoError(t, err, "the members of a request ParseCreate made")
	return made
}

// RulePath is a write that sets v whole in row a: into an empty table, or,
// when Seeded, over the seeded row. Keeps marks a write that leaves the
// row's note as stored, resets one that leaves the note out of a replace,
// which resets it to NULL, and GoValue one that writes v decoded into V,
// which holds no null V does not.
type RulePath[V any] struct {
	Name    string
	Seeded  bool
	Keeps   bool
	resets  bool
	GoValue bool
	Write   func(t *testing.T, w RuleWriter[V], v string) error
}

// CheckNote holds the note of row a to what path leaves of it: the stored
// note, or the NULL a replace that leaves it out resets it to.
func (path RulePath[V]) CheckNote(t *testing.T, w RuleWriter[V]) {
	t.Helper()
	if path.Keeps {
		assert.Equal(t, RuleNote, w.Note(t), "it leaves the member it does not name")
	}
	if path.resets {
		assert.Empty(t, w.Note(t), "it resets the member it does not name, as a replace does")
	}
}

// ruleReplaceInput is a replace body's members as a server's own type
// holds them: the members the body names, and no others.
type ruleReplaceInput[V any] struct {
	V V `json:"v"`
}

// ReplaceRow replaces row a, the seeded row, with a body naming v: the
// write every other path is held to.
func ReplaceRow[V any](t *testing.T, w RuleWriter[V], v string) error {
	req, err := w.Resource.Table().ParseReplace([]byte(`{"v":` + v + `}`))
	if err != nil {
		return err
	}
	_, err = w.Resource.Replace(t.Context(), req, quarry.Key{"a"}, quarry.Scope{})
	return err
}

// replacePaths are the other writes of v whole over the seeded row:
// ServerReplace, ServerReplaceMap of the body's members as the server's
// code builds them, the key among them, ServerReplaceMap of the replace
// body's Members decoded into a type of the server's, as a server that
// validates the body as its own type writes it, and a JSON Patch replace of
// the column.
func replacePaths[V any]() []RulePath[V] {
	paths := []RulePath[V]{
		{Name: "ServerReplace", Seeded: true, GoValue: true, Write: func(t *testing.T, w RuleWriter[V], v string) error {
			req, err := w.Resource.ServerReplace(w.Decoded(t, v))
			if err != nil {
				return err
			}
			_, err = w.Resource.Replace(t.Context(), req, quarry.Key{"a"}, quarry.Scope{})
			return err
		}},
		{Name: "ServerReplaceMap", Seeded: true, resets: true, Write: func(t *testing.T, w RuleWriter[V], v string) error {
			req, err := w.Resource.Table().ServerReplaceMap(w.members(t, v))
			if err != nil {
				return err
			}
			_, err = w.Resource.Replace(t.Context(), req, quarry.Key{"a"}, quarry.Scope{})
			return err
		}},
		{Name: "ServerReplaceMap of Members", Seeded: true, resets: true, Write: func(t *testing.T, w RuleWriter[V], v string) error {
			req, err := w.Resource.Table().ParseReplace([]byte(`{"v":` + v + `}`))
			if err != nil {
				return err
			}
			members, err := req.Members()
			require.NoError(t, err)
			var in ruleReplaceInput[V]
			require.NoError(t, json.Unmarshal(members, &in))
			made, err := w.Resource.Table().ServerReplaceMap(map[string]any{"v": in.V})
			require.NoError(t, err, "the members of a request ParseReplace made")
			_, err = w.Resource.Replace(t.Context(), made, quarry.Key{"a"}, quarry.Scope{})
			return err
		}},
		{Name: "JSON Patch replace", Seeded: true, Keeps: true, Write: func(t *testing.T, w RuleWriter[V], v string) error {
			parsed, err := w.Resource.Table().ParsePatch([]byte(`[{"op":"replace","path":"/v","value":` + v + `}]`))
			if err != nil {
				return err
			}
			_, err = w.Resource.Update(t.Context(), parsed, quarry.ByID("a"), quarry.Scope{})
			return err
		}},
	}
	return paths
}

// createPaths are the creates of row a naming v into an empty table: from
// a body, a batch, the Go client's body (json.Marshal of the row), the
// server's members, the server's members of a body's and a batch's Members
// (serverCreate), the server's Go value, and an upsert's insert.
func createPaths[V any]() []RulePath[V] {
	create := func(t *testing.T, w RuleWriter[V], reqs []*quarry.CreateRequest, opts ...quarry.CreateOption) error {
		_, err := w.Resource.Create(t.Context(), reqs, quarry.Scope{}, opts...)
		return err
	}
	parsed := func(t *testing.T, w RuleWriter[V], body []byte, opts ...quarry.CreateOption) error {
		req, err := w.Resource.Table().ParseCreate(body)
		if err != nil {
			return err
		}
		err = create(t, w, []*quarry.CreateRequest{req}, opts...)
		return err
	}
	paths := []RulePath[V]{
		{Name: "create", Write: func(t *testing.T, w RuleWriter[V], v string) error {
			err := parsed(t, w, []byte(`{"id":"a","v":`+v+`}`))
			return err
		}},
		{Name: "batch create", Write: func(t *testing.T, w RuleWriter[V], v string) error {
			reqs, err := w.Resource.Table().ParseCreateBatch([]byte(`[{"id":"a","v":` + v + `}]`))
			if err != nil {
				return err
			}
			err = create(t, w, reqs)
			return err
		}},
		{Name: "Go client create", GoValue: true, Write: func(t *testing.T, w RuleWriter[V], v string) error {
			// quarryclient's Create sends json.Marshal of its body.
			body, err := json.Marshal(w.Decoded(t, v))
			require.NoError(t, err)
			err = parsed(t, w, body)
			return err
		}},
		{Name: "ServerCreateMap", Write: func(t *testing.T, w RuleWriter[V], v string) error {
			req, err := w.Resource.Table().ServerCreateMap(w.members(t, v))
			if err != nil {
				return err
			}
			err = create(t, w, []*quarry.CreateRequest{req})
			return err
		}},
		{Name: "ServerCreateMap of Members", Write: func(t *testing.T, w RuleWriter[V], v string) error {
			req, err := w.Resource.Table().ParseCreate([]byte(`{"id":"a","v":` + v + `}`))
			if err != nil {
				return err
			}
			err = create(t, w, []*quarry.CreateRequest{w.serverCreate(t, req)})
			return err
		}},
		{Name: "ServerCreateMap of batch Members", Write: func(t *testing.T, w RuleWriter[V], v string) error {
			reqs, err := w.Resource.Table().ParseCreateBatch([]byte(`[{"id":"a","v":` + v + `}]`))
			if err != nil {
				return err
			}
			for i, req := range reqs {
				reqs[i] = w.serverCreate(t, req)
			}
			err = create(t, w, reqs)
			return err
		}},
		{Name: "ServerCreate", GoValue: true, Write: func(t *testing.T, w RuleWriter[V], v string) error {
			req, err := w.Resource.ServerCreate(w.Decoded(t, v))
			if err != nil {
				return err
			}
			err = create(t, w, []*quarry.CreateRequest{req})
			return err
		}},
		{Name: "upsert insert", Write: func(t *testing.T, w RuleWriter[V], v string) error {
			err := parsed(t, w, []byte(`{"id":"a","v":`+v+`}`), quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
			return err
		}},
	}
	return paths
}

// WholePaths are the writes that set v whole, but for the replace each is
// held to: createPaths, then replacePaths.
func WholePaths[V any]() []RulePath[V] {
	paths := append(createPaths[V](), replacePaths[V]()...)
	return paths
}

// EveryPath is every write that sets v whole: the replace (ReplaceRow),
// WholePaths and UpsertPaths.
func EveryPath[V any]() []RulePath[V] {
	replace := RulePath[V]{Name: "replace", Seeded: true, resets: true, Write: ReplaceRow[V]}
	paths := append([]RulePath[V]{replace}, WholePaths[V]()...)
	paths = append(paths, UpsertPaths[V]()...)
	return paths
}

// UpsertPaths are the upserts of row a naming v over the seeded row, from a
// body and from ServerCreate, each merging into the existing row.
func UpsertPaths[V any]() []RulePath[V] {
	upsert := func(t *testing.T, w RuleWriter[V], req *quarry.CreateRequest) error {
		_, err := w.Resource.Create(t.Context(), []*quarry.CreateRequest{req}, quarry.Scope{}, quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
		return err
	}
	paths := []RulePath[V]{
		{Name: "body upsert", Seeded: true, Keeps: true, Write: func(t *testing.T, w RuleWriter[V], v string) error {
			req, err := w.Resource.Table().ParseCreate([]byte(`{"id":"a","v":` + v + `}`))
			if err != nil {
				return err
			}
			err = upsert(t, w, req)
			return err
		}},
		{Name: "ServerCreate upsert", Seeded: true, Keeps: true, GoValue: true, Write: func(t *testing.T, w RuleWriter[V], v string) error {
			row := w.Decoded(t, v)
			note := RuleNote
			row.Note = &note
			req, err := w.Resource.ServerCreate(row)
			if err != nil {
				return err
			}
			err = upsert(t, w, req)
			return err
		}},
	}
	return paths
}

// CheckWholeWrites writes each body as a replace (ReplaceRow), then
// through each of paths, and holds what each stores of v, its text and
// what a read answers, to what the replace stores; the replace's to the
// body's want, when it has one. A path that keeps the note leaves it.
func CheckWholeWrites[V any](t *testing.T, b SQLBackend, table RuleTable, bodies []RuleBody, paths []RulePath[V]) {
	t.Run(table.Name, func(t *testing.T) {
		r, db := RuleRows[V](t, b, table)
		w := RuleWriter[V]{Backend: b, DB: db, Resource: r, Table: table}
		for _, body := range bodies {
			t.Run(body.Value, func(t *testing.T) {
				w.Reset(t, true)
				replaceErr := ReplaceRow(t, w, body.Value)
				require.NoError(t, replaceErr, "the replace")
				replaced := w.Held(t)
				if body.Want != "" {
					assert.JSONEq(t, body.Want, replaced.Read, "what the type writes")
				}
				for _, path := range paths {
					t.Run(path.Name, func(t *testing.T) {
						w.Reset(t, path.Seeded)
						err := path.Write(t, w, body.Value)
						require.NoError(t, err)
						assert.Equal(t, replaced, w.Held(t), "it stores what a replace does")
						path.CheckNote(t, w)
					})
				}
			})
		}
	})
}
