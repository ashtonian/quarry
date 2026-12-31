//go:build integration

package writes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryerr"
)

// The cases of what a refused write names of its request: the members that
// gave a unique constraint, the key or a foreign key the values it refuses,
// and the row of a create's batch.

// claim is a row of cl_claims, whose key and unique constraints hold the
// tenant but for the one over two of its members, and whose seal the server
// fills.
type claim struct {
	TenantID string  `json:"-"     db:"tenant_id"`
	ID       string  `json:"id"    db:"id"        quarry:"filter,sort"`
	Code     *string `json:"badge" db:"code"      quarry:"filter,patch"`
	Floor    *string `json:"floor" db:"floor"     quarry:"filter,patch"`
	Desk     *int64  `json:"desk"  db:"desk_no"   quarry:"filter,patch"`
	Seal     string  `json:"seal"  db:"seal"      quarry:"server"`
}

const (
	claimCode = "cl_claims_code"
	claimDesk = "cl_claims_desk"
	claimSeal = "cl_claims_seal"
)

// sealing is the context key of the seal the rows a create writes are given,
// one of their own each without it.
type sealing struct{}

// openClaims opens a fresh database of cl_claims on b, its code comparing
// without case where caseless: t1's c1 (badge A, desk 1 on floor F), c2 (badge
// B, desk 2 on F) and c3 (badge C), and t2's c1.
func openClaims(t *testing.T, b kit.SQLBackend, caseless bool) (*quarry.Provider, *quarry.Resource[claim]) {
	t.Helper()
	p, db := b.Open(t)
	code := kit.Column[*string]("code")
	if caseless {
		code = code.Holding(b.Engine, kit.CaseInsensitiveText(t, b, db))
	}
	b.Load(t, db, kit.SQLTable{Name: "cl_claims", Key: []string{"tenant_id", "id"}, Columns: []kit.SQLColumn{
		kit.Column[string]("tenant_id").Required(), kit.Column[string]("id").Required(), code,
		kit.Column[*string]("floor"), kit.Column[*int64]("desk_no"), kit.Column[string]("seal").Required(),
	}, Unique: []kit.SQLUnique{
		{Name: claimCode, Columns: []string{"tenant_id", "code"}},
		{Name: claimDesk, Columns: []string{"floor", "desk_no"}},
		{Name: claimSeal, Columns: []string{"seal"}},
	}}, [][]any{
		{"t1", "c1", "A", "F", int64(1), "s1"},
		{"t1", "c2", "B", "F", int64(2), "s2"},
		{"t1", "c3", "C", nil, nil, "s3"},
		{"t2", "c1", "D", nil, nil, "s4"},
	})
	var sealed atomic.Int64
	seal := func(ctx context.Context) (any, error) {
		given, ok := ctx.Value(sealing{}).(string)
		if ok {
			return given, nil
		}
		own := "own" + strconv.FormatInt(sealed.Add(1), 10)
		return own, nil
	}
	claims := quarry.MustNew[claim](p, "cl_claims",
		quarry.PrimaryKey("tenant_id", "id"), quarry.TenantColumn("tenant_id"),
		quarry.GeneratedDefault("seal"), quarry.WithDefaultFunc("seal", seal),
		quarry.Unique(claimCode, "tenant_id", "code"), quarry.Unique(claimDesk, "floor", "desk_no"), quarry.Unique(claimSeal, "seal"))
	require.NoError(t, p.Check(t.Context()))
	return p, claims
}

// claimConflict is the conflict on cl_claims' constraint, its key for "".
func claimConflict(constraint string, columns, members []string, index int) kit.Conflict {
	want := kit.Conflict{Table: "cl_claims", Kind: quarryerr.ConstraintUnique, Key: constraint == "", Constraint: constraint, Columns: columns, Members: members, Index: index}
	return want
}

// assertAnswered asserts err is answered status with an error of code whose
// details are want, about field and row index, none for "" and -1.
func assertAnswered(t *testing.T, err error, status int, code quarryerr.Code, want map[string]any, field string, index int) {
	t.Helper()
	coded, ok := exchange.Coded(err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, code.String(), coded.Code)
	assert.Equal(t, want, coded.Details)
	path := ""
	if field != "" {
		path = "/" + field
	}
	assert.Equal(t, path, coded.Path)
	if index < 0 {
		assert.Nil(t, coded.Index)
	} else {
		require.NotNil(t, coded.Index)
		assert.Equal(t, index, *coded.Index)
	}
	res, problemErr := exchange.Problem(err)
	require.NoError(t, problemErr)
	assert.Equal(t, status, res.Status)
}

// conflictNamesItsMembers: a create, a patch, a replace and a batch update
// violating the key or a declared unique constraint name the members whose
// values the body gave its columns, in the constraint's order, and answer 409
// with them; a column the server fills names none.
func conflictNamesItsMembers(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		_, claims := openClaims(t, b, false)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		code, desk, key := []string{"tenant_id", "code"}, []string{"floor", "desk_no"}, []string{"tenant_id", "id"}
		create := func(ctx context.Context, body string) error {
			_, err := claims.Create(ctx, kit.Batch(t, claims, body), t1)
			return err
		}
		update := func(body string) error {
			parsed, err := claims.Table().ParseMergePatch([]byte(body))
			require.NoError(t, err)
			_, err = claims.Update(ctx, parsed, quarry.ByKey(quarry.Key{"t1", "c3"}), t1)
			return err
		}

		err := create(ctx, `[{"id":"n1","badge":"A"}]`)
		assert.Equal(t, claimConflict(claimCode, code, []string{"badge"}, 0), kit.ConflictOf(t, err, "insert"))
		assertAnswered(t, err, http.StatusConflict, quarryerr.CodeConflict, map[string]any{"constraint": claimCode, "members": []string{"badge"}, "field": "badge"}, "badge", 0)

		err = create(ctx, `[{"id":"n1","floor":"F","desk":2}]`)
		assert.Equal(t, claimConflict(claimDesk, desk, []string{"floor", "desk"}, 0), kit.ConflictOf(t, err, "insert"))
		assertAnswered(t, err, http.StatusConflict, quarryerr.CodeConflict, map[string]any{"constraint": claimDesk, "members": []string{"floor", "desk"}}, "", 0)

		err = create(ctx, `[{"id":"c1"}]`)
		assert.Equal(t, claimConflict("", key, []string{"id"}, 0), kit.ConflictOf(t, err, "insert"))
		assertAnswered(t, err, http.StatusConflict, quarryerr.CodeConflict, map[string]any{"key": true, "members": []string{"id"}, "field": "id"}, "id", 0)

		err = create(context.WithValue(ctx, sealing{}, "s1"), `[{"id":"n1","badge":"N"}]`)
		assert.Equal(t, claimConflict(claimSeal, []string{"seal"}, nil, 0), kit.ConflictOf(t, err, "insert"), "the server filled the seal")
		assertAnswered(t, err, http.StatusConflict, quarryerr.CodeConflict, map[string]any{"constraint": claimSeal}, "", 0)

		err = update(`{"badge":"A"}`)
		assert.Equal(t, claimConflict(claimCode, code, []string{"badge"}, -1), kit.ConflictOf(t, err, "owner"))
		assertAnswered(t, err, http.StatusConflict, quarryerr.CodeConflict, map[string]any{"constraint": claimCode, "members": []string{"badge"}, "field": "badge"}, "badge", -1)
		err = update(`{"floor":"F","desk":1}`)
		assert.Equal(t, claimConflict(claimDesk, desk, []string{"floor", "desk"}, -1), kit.ConflictOf(t, err, "owner"))

		require.NoError(t, update(`{"floor":"F","desk":3}`))
		err = update(`{"desk":1}`)
		assert.Equal(t, claimConflict(claimDesk, desk, []string{"desk"}, -1), kit.ConflictOf(t, err, "owner"), "the patch gives the desk alone")

		replace, err := claims.Table().ParseReplace([]byte(`{"badge":"B","floor":null,"desk":null}`))
		require.NoError(t, err)
		_, err = claims.Replace(ctx, replace, quarry.Key{"t1", "c3"}, t1)
		assert.Equal(t, claimConflict(claimCode, code, []string{"badge"}, -1), kit.ConflictOf(t, err, "owner"))

		moved, err := claims.Table().ParseMergePatch([]byte(`{"desk":9}`))
		require.NoError(t, err)
		taken, err := claims.Table().ParseMergePatch([]byte(`{"badge":"B"}`))
		require.NoError(t, err)
		_, err = claims.UpdateBatch(ctx, []quarry.RowUpdate{{Key: quarry.Key{"t1", "c1"}, Patch: moved}, {Key: quarry.Key{"t1", "c3"}, Patch: taken}}, t1)
		assert.Equal(t, claimConflict(claimCode, code, []string{"badge"}, -1), kit.ConflictOf(t, err, "owner"))
	})
}

// createNamesTheRefusedRow: a create of several rows that the key or a
// declared unique constraint refuses names the first row whose values another
// row holds, and that row's members alone, found by one read once the insert is
// rolled back; one that succeeds reads nothing. A row an OnConflict create
// skips is not the refused one, though a stored row holds its values too. In
// the caller's transaction the read runs there and leaves it usable.
func createNamesTheRefusedRow(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		recorder := &kit.StageRecorder{}
		p, claims := openClaims(t, b.With(kit.Observing(recorder)), false)
		ctx := t.Context()
		t1 := quarry.Scope{Tenant: "t1"}
		code, desk, key := []string{"tenant_id", "code"}, []string{"floor", "desk_no"}, []string{"tenant_id", "id"}
		transaction := []observe.StageName{observe.StageAcquire, observe.StageBegin, observe.StageCommit, observe.StageRollback}
		statements := func(t *testing.T) []observe.StageName {
			t.Helper()
			var names []observe.StageName
			for _, stage := range recorder.Take(t) {
				if stage.Operation == quarry.OperationCreate && !slices.Contains(transaction, stage.Name) {
					names = append(names, stage.Name)
				}
			}
			return names
		}
		recorder.Take(t)

		_, err := claims.Create(ctx, kit.Batch(t, claims, `[{"id":"k1","badge":"K1"},{"id":"k2","badge":"K2"},{"id":"k3","badge":"K3"}]`), t1)
		require.NoError(t, err)
		assert.Equal(t, []observe.StageName{observe.StageInsert}, statements(t), "a create that succeeds asks nothing more")

		for _, tc := range []struct {
			name, body string
			opts       []quarry.CreateOption
			want       kit.Conflict
		}{
			{
				name: "a unique value the third repeats", body: `[{"id":"n1","badge":"X"},{"id":"n2","floor":"F","desk":8},{"id":"n3","badge":"B"}]`,
				want: claimConflict(claimCode, code, []string{"badge"}, 2),
			},
			{
				name: "two members the third repeats", body: `[{"id":"n1","floor":"F"},{"id":"n2","floor":"G","desk":1},{"id":"n3","floor":"F","desk":1}]`,
				want: claimConflict(claimDesk, desk, []string{"floor", "desk"}, 2),
			},
			{
				name: "a key the third repeats", body: `[{"id":"n1"},{"id":"n2"},{"id":"c2"}]`,
				want: claimConflict("", key, []string{"id"}, 2),
			},
			{
				name: "the first of two", body: `[{"id":"n1"},{"id":"n2","badge":"A"},{"id":"n3","badge":"B"}]`,
				want: claimConflict(claimCode, code, []string{"badge"}, 1),
			},
			{
				name: "a row a conflict on the key skips, before the refused one", body: `[{"id":"c1","badge":"A"},{"id":"n2","badge":"B"}]`,
				opts: []quarry.CreateOption{quarry.OnConflict(quarry.KeyConflict, quarry.SkipExisting())},
				want: claimConflict(claimCode, code, []string{"badge"}, 1),
			},
			{
				name: "a key, of a create that skips on another constraint", body: `[{"id":"c1","badge":"A"},{"id":"n2","badge":"X"},{"id":"c3","badge":"Y"}]`,
				opts: []quarry.CreateOption{quarry.OnConflict(claimCode, quarry.SkipExisting())},
				want: claimConflict("", key, []string{"id"}, 2),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, err := claims.Create(ctx, kit.Batch(t, claims, tc.body), t1, tc.opts...)
				assert.Equal(t, tc.want, kit.ConflictOf(t, err, "insert"))
				assert.Equal(t, []observe.StageName{observe.StageInsert, observe.StagePage}, statements(t))
			})
		}

		t.Run("the last row of a batch of several statements", func(t *testing.T) {
			rows := make([]string, 499)
			for i := range rows {
				rows[i] = fmt.Sprintf(`{"id":"bulk%03d","badge":"bulk%03d"}`, i, i)
			}
			rows = append(rows, `{"id":"last","badge":"A"}`)
			_, err := claims.Create(ctx, kit.Batch(t, claims, "["+strings.Join(rows, ",")+"]"), t1, quarry.WithLimits(quarry.Limits{MaxParameters: 900}))
			assert.Equal(t, claimConflict(claimCode, code, []string{"badge"}, 499), kit.ConflictOf(t, err, "insert"))
			recorder.Take(t)
		})

		t.Run("a value a merge writes", func(t *testing.T) {
			_, err := claims.Create(ctx, kit.Batch(t, claims, `[{"id":"c3","badge":"C"},{"id":"c2","badge":"A"}]`), t1, quarry.OnConflict(quarry.KeyConflict, quarry.MergeExisting()))
			assert.Equal(t, claimConflict(claimCode, code, []string{"badge"}, -1), kit.ConflictOf(t, err, "owner"), "no insert was refused")
			recorder.Take(t)
		})

		t.Run("in the caller's transaction", func(t *testing.T) {
			tx, err := p.Begin(ctx)
			require.NoError(t, err)
			defer func() { require.NoError(t, tx.Rollback(ctx)) }()
			in, err := claims.In(tx)
			require.NoError(t, err)
			_, err = in.Create(ctx, kit.Batch(t, claims, `[{"id":"n1","badge":"X"}]`), t1)
			require.NoError(t, err)
			_, err = in.Create(ctx, kit.Batch(t, claims, `[{"id":"n2","badge":"Y"},{"id":"n3","badge":"X"}]`), t1)
			assert.Equal(t, claimConflict(claimCode, code, []string{"badge"}, 1), kit.ConflictOf(t, err, "insert"), "the value the transaction's own create wrote")
			_, err = in.Create(ctx, kit.Batch(t, claims, `[{"id":"n2","badge":"Y"}]`), t1)
			require.NoError(t, err, "the transaction is still usable")
		})
	})
}

// createNamesTheRefusedRowAsCompared: a value the database holds equal to one
// spelled otherwise, a stored one or an earlier row's of the batch, is told by
// how its column compares.
func createNamesTheRefusedRowAsCompared(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		_, claims := openClaims(t, b, true)
		t1 := quarry.Scope{Tenant: "t1"}
		for name, body := range map[string]string{
			"a stored value":         `[{"id":"n1","badge":"x"},{"id":"n2","badge":"a"}]`,
			"an earlier row's value": `[{"id":"n1","badge":"x"},{"id":"n2","badge":"X"}]`,
		} {
			t.Run(name, func(t *testing.T) {
				_, err := claims.Create(t.Context(), kit.Batch(t, claims, body), t1)
				assert.Equal(t, claimConflict(claimCode, []string{"tenant_id", "code"}, []string{"badge"}, 1), kit.ConflictOf(t, err, "insert"))
			})
		}
	})
}

// referenceNamesItsMembers: a create and an update whose foreign key the
// database refuses name the constraint and the members the body gave its
// columns by, on the databases that name it, and answer 409 with both; one the
// server's row still references names the constraint alone. SQLite names
// neither.
func referenceNamesItsMembers(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		f := openReferences(t, b, "tenant")
		ctx := t.Context()
		a := quarry.Scope{Tenant: "a"}
		patch, err := f.products.Table().ParseMergePatch([]byte(`{"supplier_id":"s9"}`))
		require.NoError(t, err)
		violated := func(t *testing.T, err error) quarryerr.ConstraintError {
			t.Helper()
			assertReferenceRefused(t, err)
			ce, _ := errors.AsType[*quarryerr.ConstraintError](err)
			got := *ce
			got.Err = nil
			return got
		}
		want := func(index int, members ...string) quarryerr.ConstraintError {
			ce := quarryerr.ConstraintError{Table: "rf_products", Kind: quarryerr.ConstraintReference, Index: index}
			if b.PostgresFamily() {
				ce.Constraint, ce.Columns, ce.Members = "rf_products_supplier", []string{"tenant_id", "supplier_id"}, members
			}
			return ce
		}

		_, err = f.products.Create(ctx, kit.Batch(t, f.products, `[{"id":"p2","name":"two","supplier_id":"s9"}]`), a)
		assert.Equal(t, want(0, "supplier_id"), violated(t, err))
		details, field := map[string]any(nil), ""
		if b.PostgresFamily() {
			details, field = map[string]any{"constraint": "rf_products_supplier", "members": []string{"supplier_id"}, "field": "supplier_id"}, "supplier_id"
		}
		assertAnswered(t, err, http.StatusConflict, quarryerr.CodeReferenceViolated, details, field, 0)
		_, err = f.products.Update(ctx, patch, quarry.ByID("p1"), a)
		assert.Equal(t, want(-1, "supplier_id"), violated(t, err))

		_, err = f.suppliers.Delete(ctx, quarry.ByID("s1"), a, quarry.Hard())
		restricted := quarryerr.ConstraintError{Table: "rf_suppliers", Kind: quarryerr.ConstraintReference, Index: -1}
		if b.PostgresFamily() {
			restricted.Constraint = "rf_products_supplier"
		}
		assert.Equal(t, restricted, violated(t, err), "a delete gives no value")
	})
}
