//go:build integration

package quarrypgx_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/quarrypgx"
	"github.com/ashtonian/quarry/quarrypgx/internal/pgtest"
)

type ruledOrder struct {
	ID string `json:"id" db:"id"`
}

type ruledLine struct {
	ID      string  `json:"id"       db:"id"`
	OrderID *string `json:"order_id" db:"order_id"`
}

// Check holds a has-many's delete rule and a belongs-to to a foreign key
// PostgreSQL enforces. It records a NOT ENFORCED one and never acts on it, so
// the key carries out no rule and holds no reference, and leaves the rows as
// Orphan and Unenforced declare.
func TestCheck_HoldsARelationToAnEnforcedForeignKey(t *testing.T) {
	hasMany := func(rule quarry.DeleteRule) quarry.ModelRelation {
		orders, lines := quarry.MustDefine[ruledOrder]("ruled_orders"), quarry.MustDefine[ruledLine]("ruled_lines")
		related := quarry.Related(orders, "lines", quarry.HasMany(lines, "order_id", quarry.OnDelete(rule)))
		return related
	}
	belongsTo := func(opts ...quarry.RelationOption) quarry.ModelRelation {
		orders, lines := quarry.MustDefine[ruledOrder]("ruled_orders"), quarry.MustDefine[ruledLine]("ruled_lines")
		related := quarry.Related(lines, "order", quarry.BelongsTo(orders, "order_id", opts...))
		return related
	}
	const (
		key         = "its foreign key ruled_lines_order (order_id) REFERENCES ruled_orders (id) ON DELETE "
		notEnforced = " NOT ENFORCED; the database acts on no foreign key that is NOT ENFORCED"
	)
	for _, tt := range []struct {
		name     string
		relation quarry.ModelRelation
		action   string
		// enforced and unenforced are what each key's refusal says; "" for a
		// relation the check takes.
		enforced, unenforced string
	}{
		{name: "Restrict", relation: hasMany(quarry.Restrict), action: "RESTRICT", unenforced: key + "RESTRICT" + notEnforced},
		{name: "Cascade", relation: hasMany(quarry.Cascade), action: "CASCADE", unenforced: key + "CASCADE" + notEnforced},
		{name: "SetNull", relation: hasMany(quarry.SetNull), action: "SET NULL", unenforced: key + "SET NULL" + notEnforced},
		{name: "Orphan", relation: hasMany(quarry.Orphan), action: "CASCADE", enforced: key + "CASCADE"},
		{name: "BelongsTo", relation: belongsTo(), action: "NO ACTION", unenforced: key + "NO ACTION" + notEnforced},
		{name: "BelongsTo, Unenforced", relation: belongsTo(quarry.Unenforced()), action: "NO ACTION", enforced: key + "NO ACTION"},
	} {
		for enforcement, refused := range map[string]string{"ENFORCED": tt.enforced, "NOT ENFORCED": tt.unenforced} {
			t.Run(tt.name+" over a key "+enforcement, func(t *testing.T) {
				pool := pgtest.PostgresPool(t)
				ctx := pgtest.Context(t)
				_, err := pool.Exec(ctx, `CREATE TABLE ruled_orders (id text PRIMARY KEY);
					CREATE TABLE ruled_lines (id text PRIMARY KEY, order_id text,
						CONSTRAINT ruled_lines_order FOREIGN KEY (order_id) REFERENCES ruled_orders (id) ON DELETE `+tt.action+" "+enforcement+")")
				require.NoError(t, err)
				provider, err := quarrypgx.New(ctx, pool)
				require.NoError(t, err)
				model, err := quarry.NewModel(tt.relation)
				require.NoError(t, err)
				_, err = model.Bind(provider)
				require.NoError(t, err)
				err = provider.Check(ctx)
				if refused == "" {
					require.NoError(t, err)
					return
				}
				require.ErrorContains(t, err, refused)
			})
		}
	}
}
