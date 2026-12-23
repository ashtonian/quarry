//go:build integration

package corpus

import (
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// The cases holding a column of bytes, which a request spells as base64
// text, to the bytes themselves, on every write.

// byteDigest is a named slice of bytes.
type byteDigest []byte

// byteToken is bytes that write their column themselves, as text.
type byteToken []byte

func (k byteToken) Value() (driver.Value, error) {
	text := "token:" + hex.EncodeToString(k)
	return text, nil
}

func (k *byteToken) Scan(src any) error {
	if src == nil {
		*k = nil
		return nil
	}
	text, err := scannedText(src)
	if err != nil {
		return err
	}
	digits, ok := strings.CutPrefix(text, "token:")
	if !ok {
		err = fmt.Errorf("a token's text, not %q", text)
		return err
	}
	*k, err = hex.DecodeString(digits)
	return err
}

// byteRow is a row of bc_uploads: bytes in columns of bytes, and bytes the
// database holds as something else, a document's text or a note's. Declared
// is declared JSON, and Token writes its own value.
type byteRow struct {
	ID       string           `json:"id"       db:"id"       quarry:"filter"`
	Seal     []byte           `json:"seal"     db:"seal"     quarry:"patch" required:"create"`
	Maybe    *[]byte          `json:"maybe"    db:"maybe"    quarry:"patch"`
	Digest   byteDigest       `json:"digest"   db:"digest"   quarry:"patch"`
	Wrapped  sql.Null[[]byte] `json:"wrapped"  db:"wrapped"  quarry:"patch"`
	Doc      []byte           `json:"doc"      db:"doc"      quarry:"patch"`
	Binary   []byte           `json:"binary"   db:"binary"   quarry:"patch"`
	Note     []byte           `json:"note"     db:"note"     quarry:"patch"`
	Declared []byte           `json:"declared" db:"declared" quarry:"patch"`
	Token    byteToken        `json:"token"    db:"token"    quarry:"patch" patch_ops:"replace"`
}

// members are row's fields but its key as a request spells them.
func (row byteRow) members() map[string]any {
	members := map[string]any{
		"seal": row.Seal, "maybe": row.Maybe, "digest": row.Digest, "wrapped": nil, "doc": row.Doc, "binary": row.Binary,
		"note": row.Note, "declared": row.Declared, "token": row.Token,
	}
	if row.Wrapped.Valid {
		members["wrapped"] = row.Wrapped.V
	}
	return members
}

// byteColumns are bc_uploads' columns. PostgreSQL holds doc as json, which
// has no equality, and binary as jsonb.
func byteColumns() []sqlColumn {
	columns := []sqlColumn{
		column[string]("id").required(), column[[]byte]("seal").required(), column[[]byte]("maybe"), column[[]byte]("digest"), column[[]byte]("wrapped"),
		column[map[string]any]("doc").holding(Postgres, "JSON").holding(Cockroach, "JSONB"), column[map[string]any]("binary"),
		column[string]("note"), column[map[string]any]("declared"), column[string]("token"),
	}
	return columns
}

// byteColumnTexts are what the row of bc_uploads with key id holds, by
// column: bytes as blobText gives them, and any other value's text. A column
// that holds NULL has none.
func byteColumnTexts(t *testing.T, b sqlBackend, db *sql.DB, id string) map[string]string {
	t.Helper()
	texts := map[string]string{}
	for _, c := range byteColumns()[1:] {
		name := b.dialect.QuoteIdent(c.name)
		read := "CAST(" + name + " AS TEXT)"
		switch {
		case b.engine == SQLite:
			read = "CASE typeof(" + name + ") WHEN 'blob' THEN 'bytes ' || lower(hex(" + name + ")) ELSE " + read + " END"
		case c.kind.Type == core.FieldTypeBytes:
			read = "'bytes ' || encode(" + name + ", 'hex')"
		}
		var text sql.NullString
		row := db.QueryRowContext(t.Context(), "SELECT "+read+" FROM bc_uploads WHERE id = "+b.dialect.Placeholder(1), id)
		require.NoError(t, row.Scan(&text), c.name)
		if text.Valid {
			texts[c.name] = text.String
		}
	}
	return texts
}

// blobText is raw, held as bytes, as byteColumnTexts gives it.
func blobText(raw []byte) string {
	text := "bytes " + hex.EncodeToString(raw)
	return text
}

// heldAsJSON is what an undeclared column of JSON holds raw as. PostgreSQL's
// and CockroachDB's hold a JSON string of its base64 text; SQLite's has no
// type of its own, so it holds the bytes.
func heldAsJSON(t *testing.T, engine Kind, raw []byte) string {
	t.Helper()
	if engine == SQLite {
		text := blobText(raw)
		return text
	}
	text := string(encodedJSON(t, raw))
	return text
}

// heldAsText is what a column of text holds raw as: the text it spells, and
// on SQLite the bytes.
func heldAsText(engine Kind, raw []byte) string {
	if engine == SQLite {
		text := blobText(raw)
		return text
	}
	text := string(raw)
	return text
}

// byteFixture is bc_uploads and the resource over it.
type byteFixture struct {
	b  sqlBackend
	db *sql.DB
	r  *quarry.Resource[byteRow]
}

func newByteFixture(t *testing.T, b sqlBackend) *byteFixture {
	t.Helper()
	provider, db := b.open(t)
	b.create(t, db, sqlTable{name: "bc_uploads", key: []string{"id"}, columns: byteColumns()})
	r, err := quarry.New[byteRow](provider, "bc_uploads", quarry.ClientKeys(), quarry.ColumnType("declared", core.SQLJSONB))
	require.NoError(t, err)
	f := &byteFixture{b: b, db: db, r: r}
	return f
}

// seed creates the row id from Go values, each a byte other than those the
// cases write.
func (f *byteFixture) seed(t *testing.T, id string) {
	t.Helper()
	maybe := []byte{1}
	row := byteRow{
		ID: id, Seal: []byte{1}, Maybe: &maybe, Digest: byteDigest{1}, Wrapped: sql.Null[[]byte]{V: []byte{1}, Valid: true},
		Doc: []byte(`{"seed": 1}`), Binary: []byte(`{"seed": 1}`), Note: []byte("seed"), Declared: []byte{1}, Token: byteToken{1},
	}
	req, err := f.r.ServerCreate(row)
	require.NoError(t, err)
	f.create(t, req)
}

func (f *byteFixture) create(t *testing.T, reqs ...*quarry.CreateRequest) {
	t.Helper()
	res, err := f.r.Create(t.Context(), reqs, quarry.Scope{})
	require.NoError(t, err)
	require.Len(t, res.Created, len(reqs))
}

func (f *byteFixture) update(t *testing.T, p *patch.ParsedPatch, id string) {
	t.Helper()
	res, err := f.r.Update(t.Context(), p, quarry.ByID(id), quarry.Scope{})
	require.NoError(t, err)
	require.Len(t, res.Changed, 1)
}

func encodedJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return raw
}

// byteBody is a request body of row, its key included.
func byteBody(t *testing.T, row byteRow) []byte {
	t.Helper()
	members := row.members()
	members["id"] = row.ID
	body := encodedJSON(t, members)
	return body
}

// byteReplaces is row's fields as a JSON Patch replacing each.
func byteReplaces(t *testing.T, row byteRow) []byte {
	t.Helper()
	members := row.members()
	ops := make([]map[string]any, 0, len(members))
	for _, name := range slices.Sorted(maps.Keys(members)) {
		ops = append(ops, map[string]any{"op": "replace", "path": "/" + name, "value": members[name]})
	}
	document := encodedJSON(t, ops)
	return document
}

// A column of bytes stores the bytes a request's base64 text encodes, zero
// bytes and bytes that are no text among them, and reads them back, by
// every write. A column of text holds the text they spell, one of JSON their
// base64 text as a JSON string, whether the database or the resource
// declares it, and one whose type writes its own value holds that.
func byteColumnsStoreTheBytes(t *testing.T, engine Engine) {
	binary := []byte{0x00, 0xff, 0x10, 0x00}
	empty := []byte{}
	for _, tc := range []struct {
		name string
		row  byteRow
	}{
		{"bytes", byteRow{
			Seal: binary, Maybe: &binary, Digest: byteDigest{0xc3, 0x28}, Wrapped: sql.Null[[]byte]{V: binary, Valid: true},
			Doc: binary, Binary: []byte(`{"b":2}`), Note: []byte("null"), Declared: binary, Token: byteToken{0xab},
		}},
		{"no bytes", byteRow{
			Seal: empty, Maybe: &empty, Digest: byteDigest{}, Wrapped: sql.Null[[]byte]{V: empty, Valid: true},
			Doc: empty, Binary: empty, Note: empty, Declared: empty, Token: byteToken{},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runInExecModes(t, engine, func(t *testing.T, b sqlBackend) {
				f := newByteFixture(t, b)
				for _, v := range byteWrites() {
					t.Run(v.name, func(t *testing.T) {
						row := tc.row
						row.ID = v.name
						v.write(t, f, row)
						held := map[string]string{
							"seal": blobText(row.Seal), "maybe": blobText(*row.Maybe), "digest": blobText(row.Digest), "wrapped": blobText(row.Wrapped.V),
							"doc": heldAsJSON(t, b.engine, row.Doc), "binary": heldAsJSON(t, b.engine, row.Binary), "note": heldAsText(b.engine, row.Note),
							"declared": string(encodedJSON(t, row.Declared)), "token": "token:" + hex.EncodeToString(row.Token),
						}
						assert.Equal(t, held, byteColumnTexts(t, b, f.db, row.ID))
						read, err := f.r.Get(t.Context(), nil, quarry.Key{row.ID}, quarry.Scope{})
						require.NoError(t, err)
						assert.Equal(t, row, read.Item)
					})
				}
			})
		})
	}
}

// byteWrite is a write of row, whose key it holds.
type byteWrite struct {
	name  string
	write func(t *testing.T, f *byteFixture, row byteRow)
}

func byteWrites() []byteWrite {
	writes := []byteWrite{
		{"a create", func(t *testing.T, f *byteFixture, row byteRow) {
			req, err := f.r.ParseCreate(byteBody(t, row))
			require.NoError(t, err)
			f.create(t, req)
		}},
		{"a server's create", func(t *testing.T, f *byteFixture, row byteRow) {
			req, err := f.r.ServerCreate(row)
			require.NoError(t, err)
			f.create(t, req)
		}},
		{"a batch create", func(t *testing.T, f *byteFixture, row byteRow) {
			other := row
			other.ID = row.ID + " beside"
			rows := "[" + string(byteBody(t, other)) + "," + string(byteBody(t, row)) + "]"
			f.create(t, batch(t, f.r, rows)...)
		}},
		{"a merge patch", func(t *testing.T, f *byteFixture, row byteRow) {
			f.seed(t, row.ID)
			p, err := f.r.ParseMergePatch(encodedJSON(t, row.members()))
			require.NoError(t, err)
			f.update(t, p, row.ID)
		}},
		{"a JSON Patch", func(t *testing.T, f *byteFixture, row byteRow) {
			f.seed(t, row.ID)
			p, err := f.r.ParsePatch(byteReplaces(t, row))
			require.NoError(t, err)
			f.update(t, p, row.ID)
		}},
		{"a server's patch", func(t *testing.T, f *byteFixture, row byteRow) {
			f.seed(t, row.ID)
			p, err := f.r.ServerMergePatchMap(row.members())
			require.NoError(t, err)
			f.update(t, p, row.ID)
		}},
		{"a batch update", func(t *testing.T, f *byteFixture, row byteRow) {
			f.seed(t, row.ID)
			f.seed(t, row.ID+" beside")
			p, err := f.r.ParsePatch(byteReplaces(t, row))
			require.NoError(t, err)
			beside, err := f.r.ParseMergePatch([]byte(`{"seal":"/w=="}`))
			require.NoError(t, err)
			_, err = f.r.UpdateBatch(t.Context(), []quarry.RowUpdate{
				{Key: quarry.Key{row.ID}, Patch: p}, {Key: quarry.Key{row.ID + " beside"}, Patch: beside},
			}, quarry.Scope{})
			require.NoError(t, err)
		}},
		{"an upsert", func(t *testing.T, f *byteFixture, row byteRow) {
			f.seed(t, row.ID)
			req, err := f.r.ParseCreate(byteBody(t, row))
			require.NoError(t, err)
			res, err := f.r.Create(t.Context(), []*quarry.CreateRequest{req}, quarry.Scope{}, quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
			require.NoError(t, err)
			require.Len(t, res.Updated, 1)
		}},
		{"a replace", func(t *testing.T, f *byteFixture, row byteRow) {
			f.seed(t, row.ID)
			req, err := f.r.ParseReplace(byteBody(t, row))
			require.NoError(t, err)
			_, err = f.r.Replace(t.Context(), req, quarry.Key{row.ID}, quarry.Scope{})
			require.NoError(t, err)
		}},
		{"an update of what changed", func(t *testing.T, f *byteFixture, row byteRow) {
			f.seed(t, row.ID)
			p, err := f.r.ParseMergePatch(encodedJSON(t, row.members()))
			require.NoError(t, err)
			res, err := f.r.Update(t.Context(), p, quarry.ByID(row.ID), quarry.Scope{}, quarry.SkipUnchanged())
			require.NoError(t, err)
			assert.Len(t, res.Changed, 1, "other bytes")
			res, err = f.r.Update(t.Context(), p, quarry.ByID(row.ID), quarry.Scope{}, quarry.SkipUnchanged())
			require.NoError(t, err)
			assert.Len(t, res.Unchanged, 1, "the same bytes")
		}},
	}
	return writes
}

// byteLocked is a row of bc_uploads whose seal takes no remove.
type byteLocked struct {
	ID   string `json:"id"   db:"id"   quarry:"filter"`
	Seal []byte `json:"seal" db:"seal" quarry:"patch" patch_ops:"replace"`
}

// byteHeld is a row of bc_uploads whose seal no request writes.
type byteHeld struct {
	ID   string `json:"id"   db:"id"   quarry:"filter"`
	Seal []byte `json:"seal" db:"seal" quarry:"filter" filter_ops:"null"`
	Note []byte `json:"note" db:"note" quarry:"patch"`
}

// Null clears a column of bytes that holds NULL, and is refused of one that
// does not: by the path's operations where they name no remove, and by the
// database otherwise. A value that is not base64 text is E2077. A refused
// write stores nothing.
func byteColumnsRefuseWhatHoldsNoBytes(t *testing.T, engine Engine) {
	runOn(t, engine, func(t *testing.T, b sqlBackend) {
		f := newByteFixture(t, b)
		f.seed(t, "a")
		seeded := byteColumnTexts(t, b, f.db, "a")

		t.Run("null clears a nullable column", func(t *testing.T) {
			f.seed(t, "cleared")
			p, err := f.r.ParseMergePatch([]byte(`{"maybe":null,"digest":null,"wrapped":null,"doc":null,"binary":null,"note":null}`))
			require.NoError(t, err)
			f.update(t, p, "cleared")
			assert.Equal(t, map[string]string{"seal": blobText([]byte{1}), "declared": seeded["declared"], "token": seeded["token"]}, byteColumnTexts(t, b, f.db, "cleared"))
		})
		t.Run("null on a NOT NULL column", func(t *testing.T) {
			p, err := f.r.ParseMergePatch([]byte(`{"seal":null}`))
			require.NoError(t, err)
			_, err = f.r.Update(t.Context(), p, quarry.ByID("a"), quarry.Scope{})
			require.Error(t, err)
			assert.Equal(t, seeded, byteColumnTexts(t, b, f.db, "a"))
		})
		t.Run("null on a path without remove", func(t *testing.T) {
			provider := f.r.Provider()
			locked, err := quarry.New[byteLocked](provider, "bc_uploads", quarry.ClientKeys())
			require.NoError(t, err)
			_, err = locked.ParseMergePatch([]byte(`{"seal":null}`))
			assertCode(t, err, quarryerr.CodeOpNotAllowed)
		})
		t.Run("a replace holds the bytes it does not write", func(t *testing.T) {
			f.seed(t, "held")
			held, err := quarry.New[byteHeld](f.r.Provider(), "bc_uploads", quarry.ClientKeys())
			require.NoError(t, err)
			replace := func(body string) error {
				req, err := held.ParseReplace([]byte(body))
				require.NoError(t, err)
				_, err = held.Replace(t.Context(), req, quarry.Key{"held"}, quarry.Scope{})
				return err
			}
			require.NoError(t, replace(`{"seal":"AQ==","note":"bmV3"}`), "the stored bytes")
			assertCode(t, replace(`{"seal":"Ag==","note":"b3RoZXI="}`), quarryerr.CodeStoredValueDiffers)
			texts := byteColumnTexts(t, b, f.db, "held")
			assert.Equal(t, blobText([]byte{1}), texts["seal"])
			assert.Equal(t, heldAsText(b.engine, []byte("new")), texts["note"])
		})
		for _, value := range []string{`"!!"`, `"AP8"`, `"AP8_"`, `1234`, `true`, `[0,255]`, `{"a":1}`} {
			t.Run("a value of "+value, func(t *testing.T) {
				_, err := f.r.ParseMergePatch([]byte(`{"seal":` + value + `}`))
				assertCode(t, err, quarryerr.CodePatchValueInvalid)
				_, err = f.r.ParsePatch([]byte(`[{"op":"replace","path":"/seal","value":` + value + `}]`))
				assertCode(t, err, quarryerr.CodePatchValueInvalid)
				_, err = f.r.ParseCreate([]byte(`{"id":"b","seal":` + value + `}`))
				assertCode(t, err, quarryerr.CodePatchValueInvalid)
				_, err = f.r.ParseReplace([]byte(`{"seal":` + value + `}`))
				assertCode(t, err, quarryerr.CodePatchValueInvalid)
			})
		}
		assert.Equal(t, seeded, byteColumnTexts(t, b, f.db, "a"))
	})
}
