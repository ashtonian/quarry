//go:build integration

package writes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/exchange/exchangetest"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// policyReplace is a replace of i0, whose row holds {"name":"zero",
// "sku":"held","state":"closed","rank":3} and the tag red, under options.
type policyReplace struct {
	name string
	opts []quarry.PatchOption
	body string
	// want is the row and its tags once replaced; code and path what
	// refuses the replace instead, which writes nothing.
	want       replacedItem
	tags       []string
	code, path string
	// parsed marks a refusal of the body's parse rather than the replace.
	parsed bool
}

func policyReplaces(t *testing.T) []policyReplace {
	t.Helper()
	held := func(opts ...patch.PolicyOption) []quarry.PatchOption {
		pc, err := patch.NewPatchPolicyConstraints(opts...)
		require.NoError(t, err)
		options := []quarry.PatchOption{quarry.WithPatchConstraints(pc)}
		return options
	}
	errCleared := errors.New("a SKU is never cleared")
	keepsSKU := func(op *patch.PatchOperation) error {
		if op.Path == "/sku" && op.Value == nil {
			return errCleared
		}
		return nil
	}
	red := []string{"i0:red@t1"}
	cases := []policyReplace{
		{
			name: "forbidden members left out are kept",
			opts: held(patch.ForbidPaths("/sku", "/state", "/rank", "/tags")),
			body: `{"name":"renamed"}`,
			want: replacedItem{Name: "renamed", SKU: new("held"), State: "closed", Rank: 3}, tags: red,
		},
		{
			name: "a required member forbidden is kept",
			opts: held(patch.ForbidPaths("/name")),
			body: `{"sku":"new"}`,
			want: replacedItem{Name: "zero", SKU: new("new"), State: "open", Rank: kit.CreateRank},
		},
		{
			name: "every member forbidden",
			opts: held(patch.ForbidPaths("/**")),
			body: `{}`,
			want: replacedItem{Name: "zero", SKU: new("held"), State: "closed", Rank: 3}, tags: red,
		},
		{
			name: "a pattern below a member forbids it whole",
			opts: held(patch.ForbidPaths("/sku/inner")),
			body: `{"name":"renamed"}`,
			want: replacedItem{Name: "renamed", SKU: new("held"), State: "open", Rank: kit.CreateRank},
		},
		{
			name: "a forbidden member named",
			opts: held(patch.ForbidPaths("/sku")),
			body: `{"name":"renamed","sku":null}`,
			code: string(quarryerr.CodePatchPolicyForbidden), path: "/sku", parsed: true,
		},
		{
			name: "values the resets take",
			opts: held(
				patch.ConstrainValues("/sku", patch.ValueConstraint{AllowedValues: []any{nil, "held"}}),
				patch.ConstrainValues("/state", patch.ValueConstraint{AllowedValues: []any{"open"}}),
				patch.ConstrainValues("/rank", patch.ValueConstraint{Min: new(float64(kit.CreateRank))}),
			),
			body: `{"name":"renamed"}`,
			want: replacedItem{Name: "renamed", State: "open", Rank: kit.CreateRank},
		},
		{
			name: "a null a constraint refuses",
			opts: held(patch.ConstrainValues("/sku", patch.ValueConstraint{AllowedValues: []any{"held"}})),
			body: `{"name":"renamed"}`,
			code: string(quarryerr.CodePatchPolicyValue), path: "/sku",
		},
		{
			name: "a default a constraint refuses",
			opts: held(patch.ConstrainValues("/state", patch.ValueConstraint{DeniedValues: []any{"open"}})),
			body: `{"name":"renamed"}`,
			code: string(quarryerr.CodePatchPolicyValue), path: "/state",
		},
		{
			name: "a generated default a constraint refuses",
			opts: held(patch.ConstrainValues("/rank", patch.ValueConstraint{Max: new(float64(kit.CreateRank - 1))})),
			body: `{"name":"renamed"}`,
			code: string(quarryerr.CodePatchPolicyValue), path: "/rank",
		},
		{
			name: "a reset a validator refuses",
			opts: []quarry.PatchOption{quarry.WithPatchValidators(keepsSKU)},
			body: `{"name":"renamed"}`,
			code: string(quarryerr.CodePatchValueInvalid), path: "/sku",
		},
	}
	return cases
}

// openPolicyReplaces is openReplaces with no member of i0 at its default.
func openPolicyReplaces(t *testing.T, b kit.SQLBackend) replaceFixture {
	t.Helper()
	f := openReplaces(t, b)
	parsed, err := f.items.Table().ParseMergePatch([]byte(`{"state":"closed","rank":3}`))
	require.NoError(t, err)
	_, err = f.items.Update(t.Context(), parsed, quarry.ByID("i0"), quarry.Scope{Tenant: "t1"})
	require.NoError(t, err)
	return f
}

// check holds what the replace left, err its error, to tc.
func (tc policyReplace) check(t *testing.T, b kit.SQLBackend, f replaceFixture, before replacedItem, err error) {
	t.Helper()
	got := f.get(t, "i0")
	if tc.code != "" {
		var refused *quarryerr.Error
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, tc.code, refused.Code)
		assert.Equal(t, tc.path, refused.Path)
		assert.Equal(t, before, got, "nothing is written")
		assert.Equal(t, []string{"i0:red@t1"}, f.pairs(t, b))
		return
	}
	require.NoError(t, err)
	written := replacedItem{Name: got.Name, SKU: got.SKU, State: got.State, Rank: got.Rank}
	assert.Equal(t, tc.want, written)
	assert.ElementsMatch(t, tc.tags, f.pairs(t, b))
}

// replaceHoldsItsResetsToThePolicy: a replace changes nothing a patch parsed
// under the same options could not. A member the policy forbids that the body
// leaves out keeps its stored value, and every other the replace resets is
// judged by the value it is reset to. So does the server's replace of the
// members the body names (ServerReplaceMap) under those options.
func replaceHoldsItsResetsToThePolicy(t *testing.T, engine kit.Engine, by replaceBy) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		key, t1 := quarry.Key{"i0"}, quarry.Scope{Tenant: "t1"}
		for _, tc := range policyReplaces(t) {
			t.Run(tc.name, func(t *testing.T) {
				f := openPolicyReplaces(t, b)
				before := f.get(t, "i0")
				req, err := f.items.Table().ParseReplace([]byte(tc.body), tc.opts...)
				if tc.parsed {
					tc.check(t, b, f, before, err)
					return
				}
				require.NoError(t, err)
				_, err = replacing(by, f.db, f.items).Replace(t.Context(), req, key, t1)
				tc.check(t, b, f, before, err)
			})
			if tc.parsed {
				continue
			}
			t.Run(tc.name+", by the server", func(t *testing.T) {
				f := openPolicyReplaces(t, b)
				before := f.get(t, "i0")
				parsed, err := f.items.Table().ParseReplace([]byte(tc.body), tc.opts...)
				require.NoError(t, err)
				members, err := parsed.Members()
				require.NoError(t, err)
				var values map[string]any
				require.NoError(t, json.Unmarshal(members, &values))
				req, err := f.items.Table().ServerReplaceMap(values, tc.opts...)
				require.NoError(t, err)
				_, err = replacing(by, f.db, f.items).Replace(t.Context(), req, key, t1)
				tc.check(t, b, f, before, err)
			})
		}
		t.Run("the server's own member is held to no policy", func(t *testing.T) {
			f := openPolicyReplaces(t, b)
			opts := policyReplaces(t)[0].opts
			req, err := f.items.Table().ServerReplaceMap(map[string]any{"name": "renamed", "state": "open"}, opts...)
			require.NoError(t, err)
			_, err = replacing(by, f.db, f.items).Replace(t.Context(), req, key, t1)
			require.NoError(t, err)
			got := f.get(t, "i0")
			assert.Equal(t, "open", got.State, "named by the server")
			assert.Equal(t, int64(3), got.Rank, "left out and forbidden")
		})
	})
}

// replaceRouteHoldsItsResetsToThePolicy: PUT {item} parsed under
// exchange.WithPatchOptions writes and refuses what Resource.Replace does.
func replaceRouteHoldsItsResetsToThePolicy(t *testing.T, engine kit.Engine) {
	kit.RunOn(t, engine, func(t *testing.T, b kit.SQLBackend) {
		for _, tc := range policyReplaces(t) {
			t.Run(tc.name, func(t *testing.T) {
				f := openPolicyReplaces(t, b)
				before := f.get(t, "i0")
				routes, err := exchange.Routes(f.items, func(context.Context, exchange.Request) (quarry.Scope, error) {
					scope := quarry.Scope{Tenant: "t1"}
					return scope, nil
				}, exchange.WithPatchOptions(func(context.Context, exchange.Request) ([]quarry.PatchOption, error) {
					return tc.opts, nil
				}))
				require.NoError(t, err)
				router, err := exchangetest.NewRouter(exchangetest.Mount{Prefix: "/items", Routes: routes})
				require.NoError(t, err)
				res, err := exchangetest.Record(t.Context(), router, exchangetest.Request{
					Method: http.MethodPut, Path: "/items/i0", ContentType: "application/json", Body: json.RawMessage(tc.body),
				})
				require.NoError(t, err)
				if tc.code == "" {
					require.Equal(t, http.StatusOK, res.Status, string(res.Body))
					tc.check(t, b, f, before, nil)
					return
				}
				require.Equal(t, http.StatusUnprocessableEntity, res.Status, string(res.Body))
				var problem struct {
					Code string `json:"code"`
					Path string `json:"path"`
				}
				require.NoError(t, json.Unmarshal(res.Body, &problem), string(res.Body))
				tc.check(t, b, f, before, quarryerr.NewError(quarryerr.Code(problem.Code), "", quarryerr.WithPath(problem.Path)))
			})
		}
	})
}
