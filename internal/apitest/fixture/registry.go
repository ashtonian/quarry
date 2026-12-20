//go:build unit

package fixture

// SchemaDocPart is a part a schema document's entity relates by entity_id,
// with an enum field.
type SchemaDocPart struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	EntityID string `json:"entity_id" db:"entity_id"`
	State    string `json:"state"     db:"state"     quarry:"filter" enum:"ok,worn"`
}
