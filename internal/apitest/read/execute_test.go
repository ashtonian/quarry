//go:build unit

package read_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/filter/filtersql"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/internal/providertest"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// A resource scoped to a wrapped transaction of its kind of provider is on
// its provider and is a view; one of another kind of provider, or none, is
// refused before it is used. A transaction a provider began, or another
// provider of the kind, needs a database: the corpus's
// In_TransactionsOfItsProvider.
func TestIn_RefusesATransactionOfAnotherKind(t *testing.T) {
	r := quarrytest.ExecItems(fixture.OnSQLite)
	assert.Same(t, fixture.OnSQLite, r.Provider())

	scoped, err := r.In(providertest.Tx(filtersql.SQLite()))
	require.NoError(t, err)
	assert.Same(t, fixture.OnSQLite, scoped.Provider())

	_, err = r.In(providertest.Tx(filtersql.Postgres(filtersql.PostgresConfig{})))
	require.ErrorIs(t, err, quarry.ErrProviderMismatch)
	require.ErrorContains(t, err, "quarry: exec_items: postgres transaction for a resource on sqlite")
	_, err = r.In(nil)
	require.ErrorContains(t, err, "quarry: exec_items: nil transaction")

	devices := quarry.MustNew[quarrytest.UntenantedDevice](fixture.OnPostgres, "devices")
	_, err = devices.In(providertest.Tx(filtersql.SQLite()))
	require.ErrorIs(t, err, quarry.ErrProviderMismatch)
	require.ErrorContains(t, err, "quarry: devices: sqlite transaction for a resource on postgres")
}

// Transact given no function refuses it before it begins a transaction.
func TestTransact_RefusesNoFunction(t *testing.T) {
	err := fixture.OnSQLite.Transact(t.Context(), nil)
	require.EqualError(t, err, "quarry: Transact: nil function")
}

type faultLabel struct {
	ID       string `json:"id"        db:"id"        quarry:"filter"`
	TenantID string `json:"-"         db:"tenant_id"`
	DeviceID int    `json:"device_id" db:"device_id" quarry:"filter"`
	Name     string `json:"name"      db:"name"      quarry:"filter"`
}

type faultDevice struct {
	ID       int    `json:"id"        db:"id"        quarry:"filter"`
	TenantID string `json:"-"         db:"tenant_id"`
	Name     string `json:"name"      db:"name"      quarry:"filter"`
}

type faultBoard struct {
	ID   int    `json:"id"   db:"id"   quarry:"filter"`
	Name string `json:"name" db:"name" quarry:"filter"`
}

type unsignedRow struct {
	ID string `json:"id" db:"id"`
	N  uint64 `json:"n"  db:"n"  quarry:"filter"`
}

// What the server supplies and cannot build — a policy-scoped relation
// without its policy, a tenant-scoped pair table without a tenant, a policy
// naming a field the resource lacks or holding a value of the wrong shape —
// is the server's fault: a plain error matching its sentinel, which
// exchange.Problem declines, so the application logs it and answers its
// own 500 instead of telling the client its request was invalid.
func TestPlanList_ServerFaultsAreNoCodedError(t *testing.T) {
	labels := quarry.MustDefine[faultLabel]("labels", quarry.TenantColumn("tenant_id"))
	devicesDef := quarry.MustDefine[faultDevice]("devices", quarry.TenantColumn("tenant_id"))
	boardsDef := quarry.MustDefine[faultBoard]("boards")
	model := quarry.MustModel(
		quarry.Related(devicesDef, "labels", quarry.HasMany(labels, "device_id", quarry.PolicyScoped(), quarry.Indexed())),
		quarry.Related(boardsDef, "labels", quarry.ManyToMany(labels,
			quarry.Junction{Table: "board_labels", Source: []string{"board_id"}, Target: []string{"label_id"}, Tenant: "tenant_id"}, quarry.Indexed())),
	)
	bound := quarrytest.BindModel(t, model, fixture.OnPostgres)
	devices := quarry.Of(bound, devicesDef)
	boards := quarry.Of(bound, boardsDef)

	build := func(t *testing.T, r interface {
		quarryplan.Resource
		ParseListInput(quarry.ListInput, ...quarry.ListParseOption) (*quarry.ListRequest, error)
	}, f string, scope quarry.Scope) error {
		t.Helper()
		req, err := r.ParseListInput(quarry.ListInput{Filter: f})
		require.NoError(t, err, "the request is valid")
		_, err = quarryplan.List(r, req, scope)
		return err
	}
	policy := func(c *filter.PolicyConstraint) *filter.PolicyConstraints {
		constraints := &filter.PolicyConstraints{Constraints: []*filter.PolicyConstraint{c}}
		return constraints
	}
	for _, tt := range []struct {
		name     string
		err      func(t *testing.T) error
		sentinel error
	}{
		{"a policy-scoped relation built without the target's policy", func(t *testing.T) error {
			err := build(t, devices, `{"labels":{"$some":{"name":"x"}}}`, quarry.Scope{Tenant: "t1"})
			return err
		}, filtersql.ErrRelatedPolicyRequired},
		{"a tenant-scoped pair table on a resource built without a tenant", func(t *testing.T) error {
			err := build(t, boards, `{"labels":"l1"}`, quarry.Scope{})
			return err
		}, filtersql.ErrRelationTenantRequired},
		{"a policy naming a field the resource lacks", func(t *testing.T) error {
			err := build(t, devices, `{"name":"a"}`, quarry.Scope{Tenant: "t1", Policy: policy(&filter.PolicyConstraint{Field: "owner_org", Operator: filter.OpEq, Value: "o"})})
			return err
		}, filter.ErrPolicyInvalid},
		{"a policy $in with a scalar", func(t *testing.T) error {
			err := build(t, devices, `{"name":"a"}`, quarry.Scope{Tenant: "t1", Policy: policy(&filter.PolicyConstraint{Field: "name", Operator: filter.OpIn, Value: "a"})})
			return err
		}, filter.ErrPolicyInvalid},
		{"a policy operator the field's type does not take", func(t *testing.T) error {
			err := build(t, devices, `{"name":"a"}`, quarry.Scope{Tenant: "t1", Policy: policy(&filter.PolicyConstraint{Field: "id", Operator: filter.OpLike, Value: "a%"})})
			return err
		}, filter.ErrPolicyInvalid},
		{"a policy negating an empty group", func(t *testing.T) error {
			err := build(t, devices, `{"name":"a"}`, quarry.Scope{Tenant: "t1", Policy: &filter.PolicyConstraints{And: []*filter.PolicyConstraints{{Not: true}}}})
			return err
		}, filter.ErrPolicyInvalid},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.err(t)
			require.ErrorIs(t, err, tt.sentinel)
			_, isCodedError := errors.AsType[*quarryerr.Error](err)
			assert.False(t, isCodedError, "%v", err)

			problem, unanswered := exchange.Problem(err)
			assert.Equal(t, err, unanswered, "the error is the server's to answer")
			assert.Zero(t, problem.Status, "no problem answers it")
		})
	}
}

// A request value above the 64-bit signed integers every provider stores is
// the request's E2073, as a typed field's Go kind refuses one: an unsigned
// field parses it, and no row holds it.
func TestPlanList_AnUnsignedOperandNoProviderStores(t *testing.T) {
	for _, on := range []*quarry.Provider{fixture.OnSQLite, fixture.OnPostgres} {
		rows := quarry.MustNew[unsignedRow](on, "rows")
		for _, f := range []string{
			`{"n":18446744073709551615}`,
			`{"n":{"$gt":9223372036854775808}}`,
			`{"n":{"$in":[1,18446744073709551615]}}`,
		} {
			req, err := rows.ParseListInput(quarry.ListInput{Filter: f})
			require.NoError(t, err, f)
			_, err = quarryplan.List(rows, req, quarry.Scope{})
			require.ErrorIs(t, err, quarryerr.CodeValueTypeMismatch, f)
			require.ErrorIs(t, err, corevalue.ErrIntegerBeyondStorage, f)
			pe, ok := errors.AsType[*quarryerr.Error](err)
			require.True(t, ok, f)
			assert.Equal(t, "n", pe.Details[quarryerr.DetailField], f)
		}
	}
}
