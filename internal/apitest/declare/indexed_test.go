//go:build unit

package declare

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/quarryerr"
)

type pricedRow struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	Slug      string     `json:"slug"       db:"slug"       quarry:"filter"`
	Kind      string     `json:"kind"       db:"kind"       quarry:"filter"`
	Tagged    string     `json:"tagged"     db:"tagged"     quarry:"filter" indexed:"true"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

type untaggedKeyRow struct {
	ID   string `json:"id"   db:"id"   quarry:"sort"`
	Slug string `json:"slug" db:"slug" quarry:"filter"`
}

type regionKeyRow struct {
	Region string `json:"region" db:"region" quarry:"filter"`
	Number int64  `json:"number" db:"number" quarry:"filter"`
	Slug   string `json:"slug"   db:"slug"   quarry:"filter"`
}

// foldedSlug reads the slug column through an expression an index on the
// column does not serve.
type foldedSlug struct{}

func (foldedSlug) MapColumn(table, column string, _ core.FieldType) string {
	if column != "slug" {
		return ""
	}
	folded := "lower(" + table + "." + column + ")"
	return folded
}

// sixEqualities is a filter of six conditions on field, which the default
// budget of 50 takes on an indexed field (6) and refuses on another (60).
func sixEqualities(field string) string {
	conditions := make([]string, 6)
	for i := range conditions {
		conditions[i] = fmt.Sprintf(`{%q:"v%d"}`, field, i)
	}
	filter := `{"$and":[` + strings.Join(conditions, ",") + `]}`
	return filter
}

// priced declares a resource of T with opts, and gives its declaration and
// the table bound from it.
func priced[T any](t *testing.T, opts ...quarry.ResourceOption) (*quarry.Declaration, *quarry.Table) {
	t.Helper()
	definition, err := quarry.Define[T]("rows", opts...)
	require.NoError(t, err)
	r, err := definition.Bind(fixture.OnSQLite)
	require.NoError(t, err)
	declaration, table := definition.Declaration(), r.Table()
	return declaration, table
}

// A filter on a field the key or a declared unique constraint gives an index
// costs as indexed, whatever its tags, and the schema document says so of the
// same fields. A constraint gives one to its first column beside the
// tenant's, which a list binds; one among the live rows alone gives none.
func TestFilterCost_CountsTheIndexesTheResourceDeclares(t *testing.T) {
	tenant := quarry.TenantColumn("tenant_id")
	for _, tt := range []struct {
		name    string
		declare func(*testing.T, ...quarry.ResourceOption) (*quarry.Declaration, *quarry.Table)
		opts    []quarry.ResourceOption
		indexed []string
		scanned []string
	}{
		{"a tagged key", priced[pricedRow], nil, []string{"id", "tagged"}, []string{"slug", "kind"}},
		{"a tagged key beside a tenant", priced[pricedRow], []quarry.ResourceOption{tenant}, []string{"id", "tagged"}, []string{"slug", "kind"}},
		{"a tagged key the tenant leads", priced[pricedRow], []quarry.ResourceOption{tenant, quarry.PrimaryKey("tenant_id", "id")}, []string{"id"}, []string{"slug"}},
		{"a key of two columns", priced[regionKeyRow], []quarry.ResourceOption{quarry.PrimaryKey("region", "slug")}, []string{"region", "slug"}, nil},
		{"a constraint", priced[pricedRow], []quarry.ResourceOption{quarry.Unique("u", "slug", "kind")}, []string{"id", "slug"}, []string{"kind"}},
		{"a constraint the tenant leads", priced[pricedRow], []quarry.ResourceOption{tenant, quarry.Unique("u", "tenant_id", "slug", "kind")}, []string{"id", "slug"}, []string{"kind"}},
		{"a constraint the tenant ends", priced[pricedRow], []quarry.ResourceOption{tenant, quarry.Unique("u", "slug", "tenant_id")}, []string{"slug"}, []string{"kind"}},
		{"two constraints", priced[pricedRow], []quarry.ResourceOption{tenant, quarry.Unique("u", "tenant_id", "slug"), quarry.Unique("v", "tenant_id", "kind", "slug")}, []string{"slug", "kind"}, nil},
		{"a constraint of the tenant alone", priced[pricedRow], []quarry.ResourceOption{tenant, quarry.Unique("u", "tenant_id")}, []string{"id"}, []string{"slug", "kind"}},
		{"a constraint among live rows", priced[pricedRow], []quarry.ResourceOption{tenant, quarry.DeletedColumn("deleted_at"), quarry.LiveUnique("u", "tenant_id", "slug")}, []string{"id"}, []string{"slug", "kind"}},
		{"a tagged field of a constraint among live rows", priced[pricedRow], []quarry.ResourceOption{tenant, quarry.DeletedColumn("deleted_at"), quarry.LiveUnique("u", "tenant_id", "tagged")}, []string{"tagged"}, []string{"slug"}},
		{"a column read through an expression", priced[pricedRow], []quarry.ResourceOption{quarry.Unique("u", "slug"), quarry.ParserOptions(core.WithGeneratorOptions(core.WithColumnMapper(foldedSlug{})))}, []string{"id"}, []string{"slug"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			declaration, table := tt.declare(t, tt.opts...)
			fields := declaration.Schema().Filter.Fields
			for _, field := range tt.indexed {
				_, err := table.ParseFilter(sixEqualities(field))
				require.NoError(t, err, field)
				assert.True(t, fields[field].Indexed, "the document's %s", field)
			}
			for _, field := range tt.scanned {
				_, err := table.ParseFilter(sixEqualities(field))
				require.ErrorIs(t, err, quarryerr.CodeQueryTooExpensive, field)
				assert.False(t, fields[field].Indexed, "the document's %s", field)
			}
		})
	}
	t.Run("an untagged key", func(t *testing.T) {
		_, table := priced[untaggedKeyRow](t)
		_, err := table.ParseFilter(sixEqualities("id"))
		require.NoError(t, err)
	})
}
