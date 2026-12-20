//go:build unit

package fixture

import (
	"context"
	"slices"
	"time"

	"github.com/ashtonian/quarry"
)

// Issue is the row type of the issue resource: tenant, timestamps, soft
// delete, a version, fields required on create and replace, one writable on
// create alone, a patchable enum and a server-written field.
type Issue struct {
	ID        string     `json:"id"         db:"id"         quarry:"filter,sort"`
	TenantID  string     `json:"tenant_id"  db:"tenant_id"`
	Title     string     `json:"title"      db:"title"      quarry:"filter,patch" required:"create,replace"`
	State     string     `json:"state"      db:"state"      quarry:"filter,patch" enum:"open,closed"`
	Kind      string     `json:"kind"       db:"kind"       quarry:"filter,create"`
	Note      *string    `json:"note"       db:"note"       quarry:"patch"`
	Secret    string     `json:"secret"     db:"secret"     quarry:"server"`
	Serial    int64      `json:"serial"     db:"serial"`
	Version   int64      `json:"version"    db:"version"`
	CreatedAt time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt *time.Time `json:"updated_at" db:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at" db:"deleted_at"`
}

// IssueOptions are the declaration every issue test starts from.
func IssueOptions(opts ...quarry.ResourceOption) []quarry.ResourceOption {
	base := []quarry.ResourceOption{
		quarry.TenantColumn("tenant_id"), quarry.DeletedColumn("deleted_at"),
		quarry.CreatedAt("created_at"), quarry.UpdatedAt("updated_at"),
	}
	all := slices.Concat(base, opts)
	return all
}

// IssueKeys is a KeyGenerator that makes every created issue the key "t-1".
type IssueKeys struct{}

// NewKey returns the key "t-1".
func (IssueKeys) NewKey(context.Context) (quarry.Key, error) {
	key := quarry.Key{"t-1"}
	return key, nil
}
