//go:build unit

package fixture

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
)

// Widget is the row type of the widget resource: tenant, soft delete,
// search, facets and an includable relation to its tags.
type Widget struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	Name      string     `json:"name"       db:"name"       quarry:"filter,sort,facet,search" facet:"terms:10"`
	Rank      int64      `json:"rank"       db:"rank"       quarry:"filter,sort"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
	Tags      []string   `json:"tags"       db:"-"          quarry:"filter,include" relation:"widget_tags,widget_id,tag_id,id,tenant_id" indexed:"true"`
}

// AtOneInstant pins a resource's clock: a list request holds the instant
// it was parsed at, so two parses of one request are equal only at one.
func AtOneInstant() quarry.BindOption {
	oneInstant := quarry.WithClock(func() time.Time {
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		return now
	})
	return oneInstant
}

// Widgets is the widget resource, compiling for SQLite without a database.
func Widgets(t *testing.T) *quarry.Resource[Widget] {
	t.Helper()
	resource := WidgetsOn(t, OnSQLite)
	return resource
}

// WidgetsOn is the widget resource on p: by tenant, with soft delete, page
// sizes of 2 by default and at most 3, and its clock at one instant.
func WidgetsOn(t *testing.T, p *quarry.Provider) *quarry.Resource[Widget] {
	t.Helper()
	r, err := quarry.New[Widget](p, "widgets", quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"), quarry.PageSize(2, 3), AtOneInstant())
	require.NoError(t, err)
	return r
}

// ParenthesizedColumns maps every field to a computed expression, so a
// field's SQL names no column the way a plain identifier does.
type ParenthesizedColumns struct{}

// MapColumn parenthesizes table.column.
func (ParenthesizedColumns) MapColumn(table, column string, _ core.FieldType) string {
	mapColumn := "(" + table + "." + column + ")"
	return mapColumn
}

// MappedColumns maps every field through ParenthesizedColumns.
func MappedColumns() quarry.ResourceOption {
	opt := quarry.ParserOptions(core.WithGeneratorOptions(core.WithColumnMapper(ParenthesizedColumns{})))
	return opt
}

// TestDevice is a row type whose fields declare their filter and patch
// operations, a patchable enum among them.
type TestDevice struct {
	ID     string `json:"id"     quarry:"filter"       filter_ops:"eq,in" indexed:"true"`
	Name   string `json:"name"   quarry:"filter,patch" filter_ops:"eq,like" patch_ops:"replace"`
	Status string `json:"status" quarry:"filter,patch" filter_ops:"eq,ne" patch_ops:"replace" enum:"active,offline"`
}

// ScanStrings is a driver scan that fills each string column with "v" and
// hands each scanner doc.
func ScanStrings(doc string) func(dest ...any) error {
	strings := func(dest ...any) error {
		for _, d := range dest {
			scanner, ok := d.(sql.Scanner)
			if !ok {
				*d.(*string) = "v"
				continue
			}
			err := scanner.Scan([]byte(doc))
			if err != nil {
				return err
			}
		}
		return nil
	}
	return strings
}
