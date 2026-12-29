//go:build integration

package quarrysql

import (
	"context"
	"database/sql"

	"github.com/ashtonian/quarry/internal/sqlexec"
)

// NewBackend is the sqlexec.Config New opens the provider from over db, for the corpus,
// which opens the provider its resources run on from it.
func NewBackend(ctx context.Context, db *sql.DB, opts ...Option) (sqlexec.Config, error) {
	o := resolveOptions(opts)
	p, err := o.newBackend(ctx, db, MinSQLiteVersion)
	return p, err
}
