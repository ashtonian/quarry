//go:build unit || concurrency

package fixture

import "github.com/ashtonian/quarry"

// ModelTicket is a ticket a model relates to its parts, for the model's
// unit tests and its concurrent one.
type ModelTicket struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	Title    string `json:"title"     db:"title"     quarry:"filter"`
}

// ModelPart is a part of a ModelTicket, by its ticket_id.
type ModelPart struct {
	ID       string `json:"id"        db:"id"        quarry:"filter,sort"`
	TenantID string `json:"tenant_id" db:"tenant_id"`
	TicketID string `json:"ticket_id" db:"ticket_id" quarry:"filter"`
}

// ModelTickets declares the tickets on the table model_tickets, by tenant,
// with opts.
func ModelTickets(opts ...quarry.ResourceOption) *quarry.Definition[ModelTicket] {
	all := append([]quarry.ResourceOption{quarry.TenantColumn("tenant_id")}, opts...)
	def := quarry.MustDefine[ModelTicket]("model_tickets", all...)
	return def
}

// ModelParts declares the parts on table, by tenant.
func ModelParts(table string) *quarry.Definition[ModelPart] {
	def := quarry.MustDefine[ModelPart](table, quarry.TenantColumn("tenant_id"))
	return def
}
