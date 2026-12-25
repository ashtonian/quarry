//go:build integration

package valuers

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// The cases of a column whose struct, map or list type writes itself
// (driver.Valuer): the column holds what Value writes, which need not be
// JSON, so the database cannot reach inside it. Every write that sets it
// whole stores what Value writes; a merge patch into it and an operation
// below it are refused before any statement, unless the column is declared
// JSON.

// rulePinText is kit.RulePointText with its driver.Valuer on the pointer.
type rulePinText struct {
	X int `json:"x"`
	Y int `json:"y"`
}

func (p *rulePinText) Value() (driver.Value, error) {
	value, err := kit.RulePointText(*p).Value()
	return value, err
}

func (p *rulePinText) Scan(src any) error {
	err := (*kit.RulePointText)(p).Scan(src)
	return err
}

// valuerShape is a document whose members are of a struct type that
// writes itself: the document holds what encoding/json writes of them.
type valuerShape struct {
	Name string             `json:"name"`
	At   kit.RulePointText  `json:"at"`
	Near *kit.RulePointText `json:"near"`
}

// valuerRow is a row of fm_valuers: a column of each kind of type that
// writes itself, a document of such members, the same types in columns
// declared JSON, and a list of them in a native array.
type valuerRow struct {
	ID     string             `json:"id"     db:"id"     quarry:"filter"`
	Point  kit.RulePointJSON  `json:"point"  db:"point"  quarry:"patch"`
	Place  kit.RulePointText  `json:"place"  db:"place"  quarry:"patch"`
	Pin    rulePinText        `json:"pin"    db:"pin"    quarry:"patch"`
	Maybe  *kit.RulePointText `json:"maybe"  db:"maybe"  quarry:"patch"`
	Tags   kit.RuleTagsJSON   `json:"tags"   db:"tags"   quarry:"patch"`
	Pairs  kit.RuleTagsText   `json:"pairs"  db:"pairs"  quarry:"patch"`
	Stops  kit.RuleStopsJSON  `json:"stops"  db:"stops"  quarry:"patch"`
	Route  kit.RuleStopsText  `json:"route"  db:"route"  quarry:"patch"`
	Lines  kit.RowLines       `json:"lines"  db:"lines"  quarry:"patch"`
	Words  kit.RowWords       `json:"words"  db:"words"  quarry:"patch"`
	Shape  valuerShape        `json:"shape"  db:"shape"  quarry:"patch"`
	DPlace kit.RulePointText  `json:"dplace" db:"dplace" quarry:"patch"`
	DPairs kit.RuleTagsText   `json:"dpairs" db:"dpairs" quarry:"patch"`
	DRoute kit.RuleStopsText  `json:"droute" db:"droute" quarry:"patch"`
	DWords kit.RowWords       `json:"dwords" db:"dwords" quarry:"patch"`
	NWords kit.RowWords       `json:"nwords" db:"nwords" quarry:"patch"`
}

// valuerColumns are fm_valuers' columns: text for each type that writes
// itself, a document for the rest, and a native array for nwords.
func valuerColumns() []kit.SQLColumn {
	columns := []kit.SQLColumn{kit.Column[string]("id").Required()}
	for _, name := range []string{"point", "place", "pin", "maybe", "tags", "pairs", "stops", "route", "lines", "words"} {
		columns = append(columns, kit.Column[string](name))
	}
	for _, name := range []string{"shape", "dplace", "dpairs", "droute", "dwords"} {
		columns = append(columns, kit.Column[map[string]any](name))
	}
	columns = append(columns, kit.Column[[]string]("nwords"))
	return columns
}

// valuerTexts are what the row of fm_valuers with key id holds, by column,
// each JSON one in encoding/json's spelling; a column holding NULL has none.
func valuerTexts(t *testing.T, b kit.SQLBackend, db *sql.DB, id string) map[string]string {
	t.Helper()
	texts := map[string]string{}
	for _, c := range valuerColumns()[1:] {
		var text sql.NullString
		read := "CAST(" + c.Name + " AS TEXT)"
		if c.Name == "nwords" && b.PostgresFamily() {
			read = "array_to_json(nwords)::text"
		}
		row := db.QueryRowContext(t.Context(), "SELECT "+read+" FROM fm_valuers WHERE id = "+b.Dialect.Placeholder(1), id)
		require.NoError(t, row.Scan(&text))
		if text.Valid {
			texts[c.Name] = text.String
		}
	}
	normalized := normalizedTexts(t, texts)
	return normalized
}

// openValuers is fm_valuers on a fresh database of b, and a resource over
// it that declares the d columns JSON, nwords a native array, and paths
// below every column but the key.
func openValuers(t *testing.T, b kit.SQLBackend) (*quarry.Resource[valuerRow], *sql.DB) {
	t.Helper()
	provider, db := b.Open(t)
	b.Create(t, db, kit.SQLTable{Name: "fm_valuers", Key: []string{"id"}, Columns: valuerColumns()})
	opts := []quarry.Option{quarry.ClientKeys(), quarry.CustomizeSchemas(func(s quarry.Schemas) error {
		for _, c := range valuerColumns()[1:] {
			ops := []patch.PatchOp{patch.PatchOpAdd, patch.PatchOpReplace, patch.PatchOpRemove, patch.PatchOpTest, patch.PatchOpCopy}
			err := s.Patch.AddPath(core.FormatPointer(c.Name, "**"), &patch.PathSchema{AllowedOps: ops, DataType: core.FieldTypeAny, SQLColumn: c.Name})
			if err != nil {
				return err
			}
		}
		return nil
	})}
	for _, name := range []string{"dplace", "dpairs", "droute", "dwords"} {
		opts = append(opts, quarry.ColumnType(name, core.SQLJSONB))
	}
	opts = append(opts, quarry.ColumnType("nwords", core.SQLTextArray))
	r, err := quarry.New[valuerRow](provider, "fm_valuers", opts...)
	require.NoError(t, err)
	return r, db
}

// valuersWholeWritesStoreWhatValueWrites holds every write that sets a
// column of a type that writes itself whole, as TypedWrites_ holds a typed
// document's, to the replace: a create, a batch, the Go client's create,
// ServerCreateMap, ServerCreate, both halves of an upsert from a body and
// from ServerCreate, ServerReplace and a JSON Patch replace each store what
// Value writes, read back through Scan, for a struct, a pointer to one, a
// struct whose pointer writes it, a map and a list, of documents and of
// scalars, writing JSON and other text.
func valuersWholeWritesStoreWhatValueWrites(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		text := kit.Column[string]("v")
		document := kit.Column[map[string]any]("v")
		declared := []quarry.Option{quarry.ColumnType("v", core.SQLJSONB)}
		points := []kit.RuleBody{{Value: `{"x":5}`, Want: `{"x":5,"y":0}`}, {Value: `{}`, Want: `{"x":0,"y":0}`}}
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_point_json", Column: text, Seed: `{"x":1,"y":2}`}, points, kit.EveryPath[kit.RulePointJSON]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_point_text", Column: text, Seed: `1:2`}, points, kit.EveryPath[kit.RulePointText]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_point_pointer", Column: text, Seed: `1:2`},
			append(points, kit.RuleBody{Value: `null`, Want: `null`}), kit.EveryPath[*kit.RulePointText]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_pin_text", Column: text, Seed: `1:2`}, points, kit.EveryPath[rulePinText]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_point_declared", Column: document, Opts: declared, Seed: `{"x":1,"y":2}`}, points, kit.EveryPath[kit.RulePointText]())
		tags := []kit.RuleBody{{Value: `{"k":"v"}`, Want: `{"k":"v"}`}, {Value: `{"a":"b","c":"d"}`, Want: `{"a":"b","c":"d"}`}}
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_tags_json", Column: text, Seed: `{"a":"b"}`}, tags, kit.EveryPath[kit.RuleTagsJSON]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_tags_text", Column: text, Seed: `a=b`}, tags, kit.EveryPath[kit.RuleTagsText]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_tags_declared", Column: document, Opts: declared, Seed: `{"a":"b"}`}, tags, kit.EveryPath[kit.RuleTagsText]())
		stops := []kit.RuleBody{{Value: `[{"city":"c","zip":"z"}]`, Want: `[{"city":"c","zip":"z"}]`}, {Value: `[]`, Want: `[]`}}
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_stops_json", Column: text, Seed: `[{"city":"x","zip":"y"}]`}, stops, kit.EveryPath[kit.RuleStopsJSON]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_stops_text", Column: text, Seed: `x/y`}, stops, kit.EveryPath[kit.RuleStopsText]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_stops_declared", Column: document, Opts: declared, Seed: `[{"city":"x","zip":"y"}]`}, stops, kit.EveryPath[kit.RuleStopsText]())
		words := []kit.RuleBody{{Value: `["a","b c"]`, Want: `["a","b c"]`}, {Value: `[]`, Want: `[]`}}
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_lines", Column: text, Seed: `["x","y"]`}, words, kit.EveryPath[kit.RowLines]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_words", Column: text, Seed: `x,y`}, words, kit.EveryPath[kit.RowWords]())
		kit.CheckWholeWrites(t, b, kit.RuleTable{Name: "vw_words_declared", Column: document, Opts: declared, Seed: `["x","y"]`}, words, kit.EveryPath[kit.RowWords]())
	})
}

// valuersMembersOnlyAsJSON holds a column of a type that writes itself to
// what the database can do with the text Value writes: nothing inside it.
// A merge patch's object for a struct or map column, and a JSON Patch
// operation below a struct, map or list of documents, are E2077 when the
// patch parses, under WithPatchFindings too, naming the JSON declaration.
// An append to a list of scalars is E2077 when the update is composed,
// where the catalog says whether its column is a native array, naming a
// native array. An operation that follows one writing its column whole
// folds into the value written, and is taken. Nothing else reaches the
// database. Columns declared JSON and a document whose members
// are such types merge and take operations below them, and a native array
// of such a list takes appends.
func valuersMembersOnlyAsJSON(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		r, db := openValuers(t, b)
		stops := kit.RuleStopsJSON{{City: "x", Zip: "y"}}
		seeded := valuerRow{
			ID: "a", Point: kit.RulePointJSON{X: 1, Y: 2}, Place: kit.RulePointText{X: 1, Y: 2}, Pin: rulePinText{X: 1, Y: 2}, Maybe: &kit.RulePointText{X: 1, Y: 2},
			Tags: kit.RuleTagsJSON{"a": "b"}, Pairs: kit.RuleTagsText{"a": "b"}, Stops: stops, Route: kit.RuleStopsText(stops),
			Lines: kit.RowLines{"x", "y"}, Words: kit.RowWords{"x", "y"}, Shape: valuerShape{Name: "s", At: kit.RulePointText{X: 1, Y: 2}},
			DPlace: kit.RulePointText{X: 1, Y: 2}, DPairs: kit.RuleTagsText{"a": "b"}, DRoute: kit.RuleStopsText(stops), DWords: kit.RowWords{"x", "y"},
			NWords: kit.RowWords{"x", "y"},
		}
		req, err := r.ServerCreate(seeded)
		require.NoError(t, err)
		_, err = r.Create(t.Context(), []*quarry.CreateRequest{req}, quarry.Scope{})
		require.NoError(t, err)
		stored := valuerTexts(t, b, db, "a")
		assert.Equal(t, map[string]string{
			"point": `{"x":1,"y":2}`, "place": "1:2", "pin": "1:2", "maybe": "1:2", "tags": `{"a":"b"}`, "pairs": "a=b",
			"stops": `[{"city":"x","zip":"y"}]`, "route": "x/y", "lines": `["x","y"]`, "words": "x,y",
			"shape": `{"at":{"x":1,"y":2},"name":"s","near":null}`, "dplace": `{"x":1,"y":2}`, "dpairs": `{"a":"b"}`,
			"droute": `[{"city":"x","zip":"y"}]`, "dwords": `["x","y"]`, "nwords": `["x","y"]`,
		}, stored)
		// refusedAs holds err to the E2077 of an operation on path that
		// reaches inside column, which the database cannot: the message
		// says what the column would have to hold, held, and what the
		// request can send. The declaration that makes the column hold it
		// is the server author's, so the message names neither it nor
		// typeName, the column's Go type.
		refusedAs := func(t *testing.T, held string, err error, path, column, typeName string) {
			t.Helper()
			refusal, ok := errors.AsType[*quarryerr.Error](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code)
			assert.Equal(t, path, refusal.Path)
			assert.Contains(t, refusal.Message, fmt.Sprintf("column %q holds the text its value writes for itself, which need not be %s", column, held))
			assert.Contains(t, refusal.Message, "whole")
			assert.NotContains(t, refusal.Message, typeName)
			assert.NotContains(t, refusal.Message, "ColumnType")
			assert.NotContains(t, refusal.Message, "storage:")
			assert.NotContains(t, refusal.Message, "JSON Patch replace")
		}
		refused := func(t *testing.T, err error, path, column, typeName string) {
			t.Helper()
			refusedAs(t, "JSON", err, path, column, typeName)
		}
		for _, tc := range []struct{ column, typeName, object string }{
			{"point", "kit.RulePointJSON", `{"x":5}`}, {"place", "kit.RulePointText", `{"x":5}`}, {"pin", "valuers.rulePinText", `{"x":5}`},
			{"maybe", "kit.RulePointText", `{"x":5}`}, {"tags", "kit.RuleTagsJSON", `{"k":"v"}`}, {"pairs", "kit.RuleTagsText", `{"k":"v"}`},
		} {
			t.Run("a merge patch into "+tc.column, func(t *testing.T) {
				merge := []byte(`{"` + tc.column + `":` + tc.object + `}`)
				_, err := r.Table().ParseMergePatch(merge)
				refused(t, err, "/"+tc.column, tc.column, tc.typeName)
				_, err = r.Table().ParseMergePatch(merge, quarry.WithPatchFindings())
				refused(t, err, "/"+tc.column, tc.column, tc.typeName)
				_, err = r.Table().MergePatchMap(map[string]any{tc.column: map[string]any{"k": "v"}})
				refused(t, err, "/"+tc.column, tc.column, tc.typeName)
				_, err = r.Table().ServerMergePatchMap(map[string]any{tc.column: map[string]any{"k": "v"}})
				refused(t, err, "/"+tc.column, tc.column, tc.typeName)
			})
		}
		t.Run("a merge patch's object for a list", func(t *testing.T) {
			_, err := r.Table().ParseMergePatch([]byte(`{"stops":{"k":"v"}}`))
			refusal, ok := errors.AsType[*quarryerr.Error](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, quarryerr.CodePatchValueInvalid.String(), refusal.Code)
			assert.NotContains(t, refusal.Message, "holds the text its value writes", "declaring the column JSON merges no object into a list")
		})
		for _, tc := range []struct{ column, typeName, member, value string }{
			{"point", "kit.RulePointJSON", "x", "5"}, {"place", "kit.RulePointText", "x", "5"}, {"pin", "valuers.rulePinText", "x", "5"},
			{"maybe", "kit.RulePointText", "x", "5"}, {"tags", "kit.RuleTagsJSON", "a", `"v"`}, {"pairs", "kit.RuleTagsText", "a", `"v"`},
			{"stops", "kit.RuleStopsJSON", "0", `{"city":"c","zip":"z"}`}, {"route", "kit.RuleStopsText", "0", `{"city":"c","zip":"z"}`},
		} {
			below := core.FormatPointer(tc.column, tc.member)
			for _, op := range []struct{ name, path, rest string }{
				{"replace", below, `,"value":` + tc.value},
				{"add", core.FormatPointer(tc.column, "-"), `,"value":` + tc.value},
				{"remove", below, ``},
				{"test", below, `,"value":` + tc.value},
			} {
				t.Run("a JSON Patch "+op.name+" of "+op.path, func(t *testing.T) {
					body := []byte(`[{"op":"` + op.name + `","path":"` + op.path + `"` + op.rest + `}]`)
					_, err := r.Table().ParsePatch(body)
					refused(t, err, op.path, tc.column, tc.typeName)
					_, err = r.Table().ParsePatch(body, quarry.WithPatchFindings())
					refused(t, err, op.path, tc.column, tc.typeName)
				})
			}
		}
		t.Run("a JSON Patch copy from below a column", func(t *testing.T) {
			_, err := r.Table().ParsePatch([]byte(`[{"op":"copy","from":"/place/x","path":"/shape/name"}]`))
			refused(t, err, "/shape/name", "place", "kit.RulePointText")
		})
		for _, tc := range []struct{ column, typeName string }{{"lines", "kit.RowLines"}, {"words", "kit.RowWords"}} {
			for _, op := range []struct{ name, path string }{
				{"array_append", core.FormatPointer(tc.column)},
				{"add", core.FormatPointer(tc.column, "-")},
			} {
				t.Run("an append to "+tc.column+" by "+op.name, func(t *testing.T) {
					p, err := r.Table().ParsePatch([]byte(`[{"op":"` + op.name + `","path":"` + op.path + `","value":"z"}]`))
					require.NoError(t, err, "the catalog says what the column is")
					_, err = r.Update(t.Context(), p, quarry.ByID("a"), quarry.Scope{})
					refusedAs(t, "an array", err, op.path, tc.column, tc.typeName)
				})
			}
		}
		t.Run("an element of a list of scalars", func(t *testing.T) {
			p, err := r.Table().ParsePatch([]byte(`[{"op":"replace","path":"/words/0","value":"q"}]`))
			require.NoError(t, err)
			_, err = r.Update(t.Context(), p, quarry.ByID("a"), quarry.Scope{})
			refusal, ok := errors.AsType[*quarryerr.Error](err)
			require.True(t, ok, "%v", err)
			assert.Equal(t, quarryerr.CodeOpNotSQLCompilable.String(), refusal.Code)
		})
		assert.Equal(t, stored, valuerTexts(t, b, db, "a"), "nothing is written")

		update := func(t *testing.T, body string, merge bool) {
			t.Helper()
			parse := r.Table().ParsePatch
			if merge {
				parse = r.Table().ParseMergePatch
			}
			p, err := parse([]byte(body))
			require.NoError(t, err, body)
			_, err = r.Update(t.Context(), p, quarry.ByID("a"), quarry.Scope{})
			require.NoError(t, err, body)
		}
		t.Run("operations below a column the patch writes whole", func(t *testing.T) {
			update(t, `[{"op":"replace","path":"/words","value":["p"]},{"op":"array_append","path":"/words","value":"q"},`+
				`{"op":"replace","path":"/lines","value":["p"]},{"op":"add","path":"/lines/-","value":"q"},`+
				`{"op":"replace","path":"/place","value":{"x":3,"y":4}},{"op":"replace","path":"/place/x","value":7},`+
				`{"op":"remove","path":"/pairs"},{"op":"add","path":"/pairs/k","value":"v"}]`, false)
			got := valuerTexts(t, b, db, "a")
			assert.Equal(t, "p,q", got["words"])
			assert.Equal(t, `["p","q"]`, got["lines"])
			assert.Equal(t, "7:4", got["place"])
			assert.Equal(t, "k=v", got["pairs"])
		})
		t.Run("columns declared JSON or a native array, and a document of such members", func(t *testing.T) {
			update(t, `{"dplace":{"x":5},"dpairs":{"k":"v"},"shape":{"at":{"y":6},"near":{"x":7,"y":8}}}`, true)
			update(t, `[{"op":"replace","path":"/dplace/y","value":9},{"op":"remove","path":"/dpairs/a"},{"op":"replace","path":"/shape/name","value":"t"},`+
				`{"op":"replace","path":"/shape/at/x","value":3},{"op":"array_append","path":"/nwords","value":"z"}]`, false)
			got, err := r.Get(t.Context(), nil, quarry.Key{"a"}, quarry.Scope{})
			require.NoError(t, err)
			assert.Equal(t, kit.RulePointText{X: 5, Y: 9}, got.Item.DPlace)
			assert.Equal(t, kit.RuleTagsText{"k": "v"}, got.Item.DPairs)
			assert.Equal(t, kit.RowWords{"x", "y", "z"}, got.Item.NWords)
			assert.Equal(t, valuerShape{Name: "t", At: kit.RulePointText{X: 3, Y: 6}, Near: &kit.RulePointText{X: 7, Y: 8}}, got.Item.Shape)
			texts := valuerTexts(t, b, db, "a")
			assert.JSONEq(t, `{"x":5,"y":9}`, texts["dplace"])
			assert.JSONEq(t, `{"k":"v"}`, texts["dpairs"])
			assert.JSONEq(t, `["x","y","z"]`, texts["nwords"])
			assert.JSONEq(t, `{"at":{"x":3,"y":6},"name":"t","near":{"x":7,"y":8}}`, texts["shape"])
		})
	})
}

// normalizedTexts are texts with each one that is JSON in encoding/json's
// spelling, so engines that space or order a document's members otherwise
// compare alike.
func normalizedTexts(t *testing.T, texts map[string]string) map[string]string {
	t.Helper()
	out := make(map[string]string, len(texts))
	for name, text := range texts {
		var document any
		err := json.Unmarshal([]byte(text), &document)
		if err != nil {
			out[name] = text
			continue
		}
		raw, err := json.Marshal(document)
		require.NoError(t, err)
		out[name] = string(raw)
	}
	return out
}
