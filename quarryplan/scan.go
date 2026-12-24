package quarryplan

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/internal/engine"
)

// RowScanner reads the rows of one statement over a resource into T: a
// list's page, an update's RETURNING or Current, or an application's own
// read of Columns. Every such statement reads ColumnNames in order, so
// the scanner holds one rule per column, decided once when it is built, and
// a row pays only for its values. The resource scans its own statements'
// rows with one; a caller running a statement of its own over Columns
// builds one and scans with it. It is safe for concurrent use.
//
// A column lands in the field the resource compiled it from: the column
// tag (core.WithColumnTag, default db), else the column convention over the
// field's JSON name, with embedded structs promoted as encoding/json
// promotes them and nil embedded pointers allocated. Fields of columns the
// resource does not read (quarry.ReadColumns) stay zero. quarry.New
// refuses a read column no row can hold.
//
// A JSON document is decoded into its field once the driver's scan has
// returned, with presence and the member spelling encoding/json writes for
// the field's type checked: a row whose document fails either is not
// returned. NULL leaves the field zero. That holds for a column declared
// JSON or JSONB (quarry.ColumnType), for the columns ScanJSON names, and
// on SQLite, which stores them as JSON text, for every document and array
// field (core.TypeOf) whose type is not an sql.Scanner. A native array,
// declared or found by the catalog check, fills a list field with its
// elements, and a list type's own Scan reads only what its Value writes. A
// timestamp on SQLite is its text (corevalue.FormatTimestamp) and is parsed. The
// provider's dialect says which values it stores as text
// (filtersql.Dialect.StoresAsText); quarry.New refuses a column of a type the
// dialect stores so and no scan decodes. The driver scans every other
// column into its field.
type RowScanner[T any] struct {
	rules *engine.RowRules
	// scans keeps the scan slots (*scanSlot[T]) of rows scanned one at a
	// time (Scan), so a row reuses an earlier one's destinations and
	// concurrent callers each scan with their own.
	scans sync.Pool
}

// ScanOption adjusts a RowScanner to what the driver learns from the
// statement's result.
type ScanOption = engine.ScanOption

// ScanJSON decodes the named columns as stored JSON documents, as a
// declared JSON column is. It is for a driver that learns from the result
// which columns hold JSON where the resource declares none: quarrypgx names
// the columns PostgreSQL reports as json or jsonb.
func ScanJSON(columns ...string) ScanOption {
	option := engine.ScanJSON(columns...)
	return option
}

// NewRowScanner builds the scanner for rows of a statement over res's
// Columns. A number an any receives in a JSON document is a json.Number of
// the stored digits. A ScanJSON column the resource does not read is an
// error.
func NewRowScanner[T any](res *quarry.Resource[T], opts ...ScanOption) (*RowScanner[T], error) {
	c := engine.Of(res.Table()).Core
	rules, err := c.RowRules(opts...)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", c.Table, err)
		return nil, err
	}
	scanner := &RowScanner[T]{rules: &rules}
	return scanner, nil
}

// Scan reads one row. scan is the driver's row scan (sql.Rows.Scan,
// pgx.Rows.Scan), called once with one destination per column; drivers
// name the column that failed in its error. Stored documents are decoded
// once scan has returned, so a type's own UnmarshalJSON runs outside the
// driver's scan: a panic in it unwinds through rows the driver can still
// close (database/sql's Rows.Close waits forever after a panic inside
// Rows.Scan).
func (s *RowScanner[T]) Scan(scan func(dest ...any) error) (T, error) {
	slot, pooled := s.scans.Get().(*scanSlot[T])
	if !pooled {
		slot = &scanSlot[T]{scan: engine.NewRowScan(s.rules)}
	}
	err := slot.scan.Row(reflect.ValueOf(&slot.item).Elem(), scan)
	item := slot.item
	// A panic above drops slot rather than pool it part way through a row.
	var zero T
	slot.item = zero
	slot.scan.Release()
	s.scans.Put(slot)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", s.rules.Table, err)
		return zero, err
	}
	return item, nil
}

// scanSlot is a pooled scan state and the row it scans into, which Scan
// returns a copy of: a row scanned there, already on the heap, allocates
// only what its values hold.
type scanSlot[T any] struct {
	scan *engine.RowScan
	item T
}

// KeyScanner reads rows of a resource's key columns as their keys
// (NewKeyScanner). It is safe for concurrent use, as RowScanner is.
type KeyScanner[T any] struct {
	core *engine.Core
	rows *RowScanner[T]
}

// NewKeyScanner builds the scanner for rows that hold res's key columns
// (quarry.PrimaryKey) alone, in key order: what a write plan's Lock
// returns (UpdatePlan.Lock, DeletePlan.Lock), whose rows' keys the plan's
// later statements are rendered for (UpdatePlan.Owner, DeletePlan.Owner).
func NewKeyScanner[T any](res *quarry.Resource[T]) (*KeyScanner[T], error) {
	c := engine.Of(res.Table()).Core
	rules, err := c.RowRulesOver(c.PK)
	if err != nil {
		err = fmt.Errorf("quarry: %s: %w", c.Table, err)
		return nil, err
	}
	scanner := &KeyScanner[T]{core: c, rows: &RowScanner[T]{rules: &rules}}
	return scanner, nil
}

// Scan reads one row's key: each key column scanned as RowScanner scans a
// row's key fields, then the row's key (quarry.Table.Key).
func (s *KeyScanner[T]) Scan(scan func(dest ...any) error) (quarry.Key, error) {
	item, err := s.rows.Scan(scan)
	if err != nil {
		return nil, err
	}
	key, err := s.core.KeyOf(reflect.ValueOf(item))
	return key, err
}

// QueryStatement runs st, a statement of the application's own over res's
// table that selects Columns, in the provider's dialect, and returns its
// rows scanned through the row contract (RowScanner). A row that fails to
// scan yields no rows at all.
func QueryStatement[T any](ctx context.Context, res *quarry.Resource[T], st Statement) ([]T, error) {
	rows, err := engine.Of(res.Table()).Core.QueryStatement(ctx, engine.Statement(st))
	if err != nil {
		return nil, err
	}
	items := engine.TypedRows[T](rows)
	return items, nil
}
