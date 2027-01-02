//go:build integration

package plans

import (
	"context"
	"database/sql"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/internal/dbtest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/patch"
)

type keyListDoc struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	Name      string     `json:"name"       db:"name"       quarry:"filter,sort,patch"`
	Status    string     `json:"status"     db:"status"     quarry:"filter,patch"`
	Slug      string     `json:"slug"       db:"slug"       quarry:"filter,patch"`
	Code      string     `json:"code"       db:"code"       quarry:"filter,patch"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

type keyListLabel struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
}

// keyListShape is how the tables of a run are keyed: by id alone, or by the
// tenant and id.
type keyListShape struct {
	table  string
	scoped bool
}

func (s keyListShape) labels() string {
	labels := s.table + "_labels"
	return labels
}

func (s keyListShape) pairs() string {
	pairs := s.table + "_pairs"
	return pairs
}

// key is the primary key of the documents and of the labels.
func (s keyListShape) key() []string {
	key := []string{"id"}
	if s.scoped {
		key = []string{"tenant_id", "id"}
	}
	return key
}

// junction is the pair table, which holds both keys.
func (s keyListShape) junction() quarry.Junction {
	j := quarry.Junction{Table: s.pairs(), Source: []string{"doc_id"}, Target: []string{"label_id"}, Tenant: "tenant_id"}
	if s.scoped {
		j.Source, j.Target = []string{"tenant_id", "doc_id"}, []string{"tenant_id", "label_id"}
	}
	return j
}

// keyListsSQLiteLooksEachKeyUp holds every read and write that names its rows
// by a list of keys to the key's index, and every read of their pairs to the
// owner's, beside the indexes SQLite prefers when it has no statistics: the
// tenant's, a status's, the deleted column's. The tables are not analyzed,
// which is when it guesses.
func keyListsSQLiteLooksEachKeyUp(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, shape := range []keyListShape{{table: "kl_docs"}, {table: "kl_scoped", scoped: true}} {
			t.Run(shape.table, func(t *testing.T) { runKeyLists(t, b, shape) })
		}
	}, kit.Hooked())
}

func createKeyLists(t *testing.T, b kit.SQLBackend, db *sql.DB, shape keyListShape) {
	t.Helper()
	text := func(name string) kit.SQLColumn {
		column := kit.Column[string](name).Required()
		return column
	}
	docs, labels, pairs := shape.table, shape.labels(), shape.pairs()
	b.Create(t, db,
		kit.SQLTable{Name: docs, Key: shape.key(), Columns: []kit.SQLColumn{
			text("id"), text("tenant_id"), text("name"), text("status"), text("slug"), text("code"), kit.Column[*time.Time]("deleted_at"),
		}},
		kit.SQLTable{Name: labels, Key: shape.key(), Columns: []kit.SQLColumn{text("id"), text("tenant_id")}},
		kit.SQLTable{Name: pairs, Key: []string{"doc_id", "label_id"}, Columns: []kit.SQLColumn{text("tenant_id"), text("doc_id"), text("label_id")}})
	dbtest.Exec(t, db,
		"CREATE INDEX "+docs+"_name ON "+docs+" (tenant_id, name)",
		"CREATE UNIQUE INDEX "+docs+"_slug ON "+docs+" (tenant_id, slug)",
		"CREATE UNIQUE INDEX "+docs+"_code ON "+docs+" (tenant_id, code) WHERE deleted_at IS NULL",
		"CREATE INDEX "+docs+"_status ON "+docs+" (status)",
		"CREATE INDEX "+docs+"_deleted ON "+docs+" (deleted_at)",
		"CREATE INDEX "+labels+"_tenant ON "+labels+" (tenant_id)",
		"CREATE INDEX "+pairs+"_label ON "+pairs+" (tenant_id, label_id)",
		"INSERT INTO "+docs+" WITH RECURSIVE g(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM g WHERE n < 40)"+
			" SELECT 'd' || n, 't' || (n % 2), 'n' || n, 'active', 's' || n, 'c' || n, NULL FROM g",
		"INSERT INTO "+labels+" VALUES ('red', 't1'), ('blue', 't1')",
		"INSERT INTO "+pairs+" SELECT tenant_id, id, 'red' FROM "+docs+" WHERE tenant_id = 't1'")
}

func runKeyLists(t *testing.T, b kit.SQLBackend, shape keyListShape) {
	p, db := b.Open(t)
	createKeyLists(t, b, db, shape)
	docs := quarry.MustDefine[keyListDoc](shape.table,
		quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"), quarry.PrimaryKey(shape.key()...),
		quarry.Unique(shape.table+"_slug", "tenant_id", "slug"), quarry.LiveUnique(shape.table+"_code", "tenant_id", "code"))
	labels := quarry.MustDefine[keyListLabel](shape.labels(), quarry.TenantColumn("tenant_id"), quarry.PrimaryKey(shape.key()...))
	related := quarry.ManyToMany(labels, shape.junction(), quarry.Indexed(), quarry.Includable(), quarry.Writable())
	model, err := quarry.NewModel(quarry.Related(docs, "labels", related))
	require.NoError(t, err)
	r := quarry.Of(quarrytest.BindModel(t, model, p), docs)
	quarrytest.Checked(t, p)

	scope := quarry.Scope{Tenant: "t1"}
	ids := []string{"d1", "d3", "d5"}
	keys := make([]quarry.Key, len(ids))
	for i, id := range ids {
		keys[i] = quarry.Key{id}
		if shape.scoped {
			keys[i] = quarry.Key{"t1", id}
		}
	}
	patched := func(t *testing.T, body string) *patch.ParsedPatch {
		t.Helper()
		parsed, err := r.Table().ParseMergePatch([]byte(body))
		require.NoError(t, err)
		return parsed
	}
	update := func(body string, target quarry.Target, opts ...quarry.UpdateOption) func(*testing.T, context.Context) error {
		run := func(t *testing.T, ctx context.Context) error {
			_, err := r.Update(ctx, patched(t, body), target, scope, opts...)
			return err
		}
		return run
	}
	list := func(filter string) func(*testing.T, context.Context) error {
		run := func(t *testing.T, ctx context.Context) error {
			req, err := r.Table().ParseList(url.Values{"filter": {filter}, "sort": {"name"}})
			require.NoError(t, err)
			page, err := r.List(ctx, req, scope)
			if err != nil {
				return err
			}
			assert.Len(t, page.Items, len(ids))
			return nil
		}
		return run
	}
	create := func(unique string) func(*testing.T, context.Context) error {
		run := func(t *testing.T, ctx context.Context) error {
			rows := make([]*quarry.CreateRequest, len(ids))
			for i, id := range ids {
				n := strings.TrimPrefix(id, "d")
				row, err := r.ServerCreate(keyListDoc{ID: "new" + n, TenantID: "t1", Name: "new", Status: "active", Slug: "s" + n, Code: "c" + n})
				require.NoError(t, err)
				rows[i] = row
			}
			created, err := r.Create(ctx, rows, scope, quarry.OnConflict(unique, quarry.SkipExisting()))
			if err != nil {
				return err
			}
			assert.Len(t, created.Existing, len(ids))
			return nil
		}
		return run
	}
	listed := `"id":{"$in":["` + strings.Join(ids, `","`) + `"]}`
	active, err := r.Table().ParseFilter(`{"status":"active","slug":{"$in":["s1","s3"]}}`)
	require.NoError(t, err)

	// The operations run in order, each on the rows the one before left.
	for _, op := range []struct {
		name string
		run  func(t *testing.T, ctx context.Context) error
	}{
		{"get", func(t *testing.T, ctx context.Context) error {
			found, err := r.GetMany(ctx, nil, keys, scope)
			if err != nil {
				return err
			}
			assert.Len(t, found.Found, len(ids))
			return nil
		}},
		{"get with related ids", func(t *testing.T, ctx context.Context) error {
			req, err := r.Table().ParseGet(url.Values{"include": {"labels"}})
			require.NoError(t, err)
			_, err = r.GetMany(ctx, req, keys, scope)
			return err
		}},
		{"list", list(`{` + listed + `}`)},
		{"list beside an indexed column", list(`{"status":"active",` + listed + `}`)},
		{"list beside a relation", list(`{"labels":"red",` + listed + `}`)},
		{"list by a unique column", list(`{"status":"active","slug":{"$in":["s1","s3","s5"]}}`)},
		{"list by a column unique among live rows", list(`{"status":"active","code":{"$in":["c1","c3","c5"]}}`)},
		{"update", update(`{"name":"a"}`, quarry.ByKeys(keys...))},
		{"update skipping unchanged", update(`{"name":"b"}`, quarry.ByKeys(keys...), quarry.SkipUnchanged())},
		{"update of a membership", update(`{"labels":["blue"]}`, quarry.ByKeys(keys...))},
		{"update by filter", update(`{"name":"c"}`, quarry.ByFilter(active))},
		{"update of several patches", func(t *testing.T, ctx context.Context) error {
			rows := make([]quarry.RowUpdate, len(keys))
			for i, key := range keys {
				rows[i] = quarry.RowUpdate{Key: key, Patch: patched(t, `{"name":"d`+strconv.Itoa(i)+`"}`)}
			}
			_, err := r.UpdateBatch(ctx, rows, scope)
			return err
		}},
		{"update of rows that expect a value", func(t *testing.T, ctx context.Context) error {
			rows := make([]quarry.RowUpdate, len(keys))
			for i, key := range keys {
				rows[i] = quarry.RowUpdate{Key: key, Patch: patched(t, `{"name":"e"}`), Expect: []quarry.Expectation{quarry.Expect("status", "active")}}
			}
			_, err := r.UpdateBatch(ctx, rows, scope)
			return err
		}},
		{"create on a unique constraint", create(shape.table + "_slug")},
		{"create on a live unique constraint", create(shape.table + "_code")},
		{"soft delete", func(_ *testing.T, ctx context.Context) error {
			_, err := r.Delete(ctx, quarry.ByKeys(keys...), scope)
			return err
		}},
		{"restore", func(_ *testing.T, ctx context.Context) error {
			_, err := r.Restore(ctx, quarry.ByKeys(keys...), scope)
			return err
		}},
		{"hard delete", func(_ *testing.T, ctx context.Context) error {
			_, err := r.Delete(ctx, quarry.ByKeys(keys...), scope, quarry.Hard())
			return err
		}},
	} {
		t.Run(op.name, func(t *testing.T) {
			var sent []string
			ctx := dbtest.OnStatement(t.Context(), func(_ context.Context, query string) {
				if strings.Contains(query, shape.table) {
					sent = append(sent, query)
				}
			})
			err := op.run(t, ctx)
			require.NoError(t, err)
			require.NotEmpty(t, sent)
			for _, query := range sent {
				assertKeyLookups(t, db, query)
			}
		})
	}
}

var (
	// keyListLookup is a search by a whole key's own column: the
	// documents' and the labels' ids, a unique constraint's column, a
	// pair's owner.
	keyListLookup = regexp.MustCompile(`^SEARCH .*\((.* AND )?(id|slug|code|doc_id)=\?( AND .*)?\)$`) //nolint:gochecknoglobals // a compiled constant
	// keyListRows is a scan of rows the statement holds itself: its bound
	// keys, a subquery's, a VALUES clause's.
	keyListRows = regexp.MustCompile(`^SCAN (.* VIRTUAL TABLE INDEX .*|\(subquery-\d+\)|quarry__owners|quarry_row|include__|(\d+ )?CONSTANT ROWS?|\d+-ROW VALUES CLAUSE)$`) //nolint:gochecknoglobals // a compiled constant
	// placeholder is one of SQLite's: "?n", or the next after the largest
	// before it.
	placeholder = regexp.MustCompile(`\?(\d*)`) //nolint:gochecknoglobals // a compiled constant
)

// assertKeyLookups holds query, which reads rows by their keys, to a plan
// that reads no table but through the index of a key.
func assertKeyLookups(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	params := 0
	for _, match := range placeholder.FindAllStringSubmatch(query, -1) {
		n := params + 1
		if match[1] != "" {
			numbered, err := strconv.Atoi(match[1])
			require.NoError(t, err)
			n = numbered
		}
		params = max(params, n)
	}
	for _, node := range sqlitePlanNodes(t, db, query, make([]any, params)) {
		reads := strings.HasPrefix(node.detail, "SEARCH ") || strings.HasPrefix(node.detail, "SCAN ")
		if !reads || keyListLookup.MatchString(node.detail) || keyListRows.MatchString(node.detail) {
			continue
		}
		assert.Fail(t, "a list of keys is not looked up by them", "%s\n%s", node.detail, query)
	}
}
