//go:build unit

package fixture

import (
	"time"
)

// StockRow is a row type keyed by two columns, warehouse_id and sku, with a
// tenant column and soft delete.
type StockRow struct {
	WarehouseID string     `json:"warehouse_id" db:"warehouse_id" quarry:"filter,sort"`
	SKU         string     `json:"sku"          db:"sku"          quarry:"filter,sort"`
	TenantID    string     `json:"tenant_id"    db:"tenant_id"`
	Qty         int64      `json:"qty"          db:"qty"          quarry:"filter,sort,patch"`
	CountedAt   time.Time  `json:"counted_at"   db:"counted_at"`
	DeletedAt   *time.Time `json:"deleted_at"   db:"deleted_at"`
}
