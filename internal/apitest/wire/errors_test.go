//go:build unit

package wire_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

type isEntity struct {
	ID   string `json:"id"   quarry:"filter"`
	Name string `json:"name" quarry:"filter,patch"`
}

// Code identity survives wrapping alongside cause, path and operation index.
func TestError_IsByCode(t *testing.T) {
	p, err := quarry.New[isEntity](fixture.OnSQLite, "is_entities")
	require.NoError(t, err)

	_, err = p.Table().ParseFilter(`{"absent":1}`)
	wrapped := fmt.Errorf("list devices: %w", err)
	require.ErrorIs(t, wrapped, quarryerr.CodeUnknownField)
	require.NotErrorIs(t, wrapped, quarryerr.CodeInvalidOperator)

	_, err = p.Table().ParsePatch([]byte(`[{"op":"replace","path":"/nope","value":1}]`))
	var pe *quarryerr.Error
	require.ErrorAs(t, fmt.Errorf("update: %w", err), &pe)
	require.ErrorIs(t, err, quarryerr.CodePatchFieldNotFound)
	assert.Equal(t, "/nope", pe.Path)
	require.NotNil(t, pe.Index)
	assert.Equal(t, 0, *pe.Index)

	cause := errors.New("decoder failed")
	coded := quarryerr.NewError(quarryerr.CodeInvalidJSON, "", quarryerr.WithCause(cause))
	require.ErrorIs(t, coded, cause, "the cause stays reachable")
	require.ErrorIs(t, coded, quarryerr.CodeInvalidJSON)
	uncoded, alsoUncoded := quarryerr.NewError("", ""), quarryerr.NewError("", "")
	assert.NotErrorIs(t, uncoded, alsoUncoded, "an empty code matches nothing")
}

// Each root sentinel is reached with errors.Is from the call that returns
// it, under one prefix naming the package and the table once; the sentinel
// itself carries none.
func TestRootSentinels_OnePrefixShape(t *testing.T) {
	type device struct {
		ID       string `json:"id"        db:"id"        quarry:"filter"`
		TenantID int64  `json:"tenant_id" db:"tenant_id"`
		Name     string `json:"name"      db:"name"      quarry:"filter,patch"`
	}
	devices := quarry.MustNew[device](fixture.OnSQLite, "devices", quarry.TenantColumn("tenant_id"))
	other := quarry.MustNew[device](fixture.OnSQLite, "devices", quarry.TenantColumn("tenant_id"))
	rename, err := devices.Table().ParseMergePatch([]byte(`{"name":"x"}`))
	require.NoError(t, err)
	foreign, err := other.Table().ParseMergePatch([]byte(`{"name":"x"}`))
	require.NoError(t, err)
	tenant := quarry.Scope{Tenant: "1"}
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResource(reg, devices))
	// A batch's targets are judged against the rows its Current reads, so
	// ErrUpdateBatchTargets comes from a database: the corpus holds it to
	// this shape (UpdateBatch_MissingTargetNamesItsResourceOnce).
	run := func(build func() error) error {
		buildErr := build()
		return buildErr
	}

	for _, tt := range []struct {
		name string
		err  error
		want error
	}{
		{"a list without a tenant", run(func() error { _, err := quarryplan.List(devices.Table(), nil, quarry.Scope{}); return err }), quarry.ErrTenantRequired},
		{"an update without a tenant", run(func() error {
			_, err := quarryplan.Update(devices.Table(), rename, quarry.ByID("a"), quarry.Scope{})
			return err
		}), quarry.ErrTenantRequired},
		{"a tenant the column cannot hold", run(func() error { _, err := quarryplan.List(devices.Table(), nil, quarry.Scope{Tenant: "abc"}); return err }), quarry.ErrTenantInvalid},
		{"no target", run(func() error {
			_, err := quarryplan.Update(devices.Table(), rename, quarry.Target{}, tenant)
			return err
		}), quarry.ErrNoTarget},
		{"a key of another type", run(func() error { _, err := quarryplan.Update(devices.Table(), rename, quarry.ByID(7), tenant); return err }), quarry.ErrKeyInvalid},
		{"one of several keys of another type", run(func() error {
			_, err := quarryplan.Update(devices.Table(), rename, quarry.ByIDs("a", 7), tenant)
			return err
		}), quarry.ErrKeyInvalid},
		{"a key holding U+0000", run(func() error {
			_, err := quarryplan.Update(devices.Table(), rename, quarry.ByID("a\x00b"), tenant)
			return err
		}), quarry.ErrKeyInvalid},
		{"a key of invalid UTF-8", run(func() error {
			_, err := quarryplan.Update(devices.Table(), rename, quarry.ByIDs("a", "\xff"), tenant)
			return err
		}), quarry.ErrKeyInvalid},
		{"a batch key holding U+0000", run(func() error {
			_, err := quarryplan.UpdateBatch(devices.Table(), []quarry.RowUpdate{{Key: quarry.Key{"a\x00"}, Patch: rename}}, tenant)
			return err
		}), quarry.ErrKeyInvalid},
		{"a batch key of another type", run(func() error {
			_, err := quarryplan.UpdateBatch(devices.Table(), []quarry.RowUpdate{{Key: quarry.Key{7}, Patch: rename}}, tenant)
			return err
		}), quarry.ErrKeyInvalid},
		{"a widening scope", run(func() error {
			_, err := quarryplan.Update(devices.Table(), rename, quarry.ByID("a"), quarry.Scope{Tenant: "1", IncludeDeleted: true})
			return err
		}), quarry.ErrWriteScope},
		{"another resource's patch", run(func() error {
			_, err := quarryplan.Update(devices.Table(), foreign, quarry.ByID("a"), tenant)
			return err
		}), quarry.ErrForeign},
		{"a taken name", exchange.RegisterResource(reg, other), exchange.ErrRegistered},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, tt.err, tt.want)
			msg := tt.err.Error()
			assert.True(t, strings.HasPrefix(msg, "quarry: devices: "), msg)
			assert.Equal(t, 1, strings.Count(msg, "quarry:"), msg)
			assert.Equal(t, 1, strings.Count(msg, "devices"), msg)
			assert.NotContains(t, tt.want.Error(), "quarry:")
			_, isCodedError := errors.AsType[*quarryerr.Error](tt.err)
			assert.False(t, isCodedError, "the server's mistake, never the request's")
		})
	}
}

// A sentinel names what is wrong for whichever write raised it: a target
// that names nothing is no update's alone, and a restore a declaration
// cannot serve is not its provider's to support.
func TestRootSentinels_NameWhatIsWrongForEachWrite(t *testing.T) {
	type device struct {
		ID   string `json:"id"   db:"id"   quarry:"filter"`
		Name string `json:"name" db:"name" quarry:"filter,patch"`
	}
	devices := quarry.MustNew[device](fixture.OnSQLite, "devices")
	rename, err := devices.Table().ParseMergePatch([]byte(`{"name":"x"}`))
	require.NoError(t, err)
	const noTarget = "quarry: devices: the target names no key and no filter"

	_, err = quarryplan.Update(devices.Table(), rename, quarry.Target{}, quarry.Scope{})
	require.ErrorIs(t, err, quarry.ErrNoTarget)
	require.EqualError(t, err, noTarget)
	_, err = quarryplan.Delete(devices.Table(), quarry.Target{}, quarry.Scope{})
	require.ErrorIs(t, err, quarry.ErrNoTarget)
	require.EqualError(t, err, noTarget)

	_, err = quarryplan.Restore(devices.Table(), quarry.ByID("a"), quarry.Scope{})
	require.ErrorIs(t, err, quarry.ErrUnsupported)
	require.EqualError(t, err, "quarry: devices: restore: the resource declares no deleted column (DeletedColumn): not supported")
}

func TestQuarryCodesCatalog(t *testing.T) {
	codes := quarryerr.Codes()
	require.NotEmpty(t, codes)
	seen := make(map[quarryerr.Code]bool)
	for _, code := range codes {
		assert.False(t, seen[code], "duplicate code %s", code)
		seen[code] = true
		assert.NotEmpty(t, code.ErrorMessage(), code)
		assert.Contains(t, []int{400, 401, 403, 404, 409, 412, 413, 415, 422, 428, 499, 500, 503, 504}, exchange.Status(code), code)
		assert.True(t, code.IsErrorUserFacing(), code)
	}
	assert.Contains(t, seen, quarryerr.Code("E2061"))
	assert.Contains(t, seen, quarryerr.Code("E2064"))
}

// A retired code is one a release raised and quarry raises no longer. Its
// identifier never names another error: a client that branches on it, or a
// log that recorded it, would read the new error as the old one.
func TestCodeCatalog_NeverReusesARetiredCode(t *testing.T) {
	type retiredCode struct {
		Code         string `json:"code"`
		Status       int    `json:"status"`
		Message      string `json:"message"`
		LastReleased string `json:"last_released"`
	}
	data, err := os.ReadFile("../../../testdata/retired_error_codes.json")
	require.NoError(t, err)
	var retired []retiredCode
	err = json.Unmarshal(data, &retired)
	require.NoError(t, err)
	require.NotEmpty(t, retired)
	catalog := make(map[string]bool)
	for _, code := range quarryerr.Codes() {
		catalog[code.String()] = true
	}
	seen := make(map[string]bool)
	for _, code := range retired {
		assert.False(t, catalog[code.Code], "%s was retired after %s and names no other error", code.Code, code.LastReleased)
		assert.False(t, seen[code.Code], "%s is listed twice", code.Code)
		assert.NotZero(t, code.Status, code.Code)
		assert.NotEmpty(t, code.Message, code.Code)
		assert.NotEmpty(t, code.LastReleased, code.Code)
		seen[code.Code] = true
	}
}

func TestCodeCatalog_MatchesItsWireSnapshot(t *testing.T) {
	type entry struct {
		Code    string `json:"code"`
		Status  int    `json:"status"`
		Message string `json:"message"`
	}
	codes := quarryerr.Codes()
	slices.Sort(codes)
	got := make([]entry, len(codes))
	for i, code := range codes {
		got[i] = entry{code.String(), exchange.Status(code), code.ErrorMessage()}
	}
	encoded, err := json.Marshal(got)
	require.NoError(t, err)
	want, err := os.ReadFile("../../../testdata/error_codes.json")
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(encoded))
}

// exchange answers each code with its status, an undefined code as
// invalid input.
func TestStatus_AnswersEachCode(t *testing.T) {
	assert.Equal(t, http.StatusUnprocessableEntity, exchange.Status("E9999"))
	assert.Equal(t, http.StatusBadRequest, exchange.Status(quarryerr.CodeInvalidUUID))
	assert.Equal(t, http.StatusNotFound, exchange.Status(quarryerr.CodeSchemaNotFound))
	assert.Equal(t, http.StatusConflict, exchange.Status(quarryerr.CodeStoredValueDiffers))
}

// tagMarker is a tag value an error must not repeat: reflect writes an
// unnamed struct type with its fields' tags, values included.
const tagMarker = "tag-value-marker"

// markedRow is an unnamed struct type, as a row type may be.
type markedRow = struct {
	ID string `json:"id" db:"id" note:"tag-value-marker"`
}

type markedDocRow struct {
	ID  string `json:"id" db:"id"`
	Doc struct {
		Kind string `json:"kind" note:"tag-value-marker"`
	} `json:"doc" db:"doc" quarry:"patch"`
}

type markedFilterRow struct {
	ID   string `json:"id" db:"id"`
	Meta struct {
		X int `json:"x" note:"tag-value-marker"`
	} `json:"meta" db:"meta" quarry:"filter"`
}

// An error naming a row, document, patch-target or filter-field type names
// it as gowalker.TypeText writes it: without its fields' tags.
func TestTypeText_ErrorsLeaveOutTagValues(t *testing.T) {
	docs := func(t *testing.T) *quarry.Resource[markedDocRow] {
		t.Helper()
		r, err := quarry.New[markedDocRow](fixture.OnPostgres, "docs", quarry.ColumnType("doc", core.SQLJSONB), quarry.CustomizeSchemas(func(s quarry.Schemas) error {
			err := s.Patch.AddPath("/doc/*", &patch.PathSchema{AllowedOps: []patch.PatchOp{patch.PatchOpReplace}, DataType: core.FieldTypeAny, SQLColumn: "doc"})
			return err
		}))
		require.NoError(t, err)
		return r
	}
	for _, tt := range []struct {
		name string
		err  func(t *testing.T) error
		want string
	}{
		{
			name: "row type",
			err: func(t *testing.T) error {
				_, err := quarry.New[markedRow](fixture.OnPostgres, "rows", quarry.TenantColumn("tenant_id"))
				return err
			},
			want: `tenant column "tenant_id" is not a column of struct { ID string }`,
		},
		{
			name: "stored document type",
			err: func(t *testing.T) error {
				scanner, err := quarryplan.NewRowScanner(docs(t))
				require.NoError(t, err)
				_, err = scanner.Scan(fixture.ScanStrings(`{"Kind":"x"}`))
				return err
			},
			want: `JSON member "/Kind" is noncanonical for struct { Kind string }; use "kind"`,
		},
		{
			name: "patch target member",
			err: func(t *testing.T) error {
				_, err := docs(t).Table().ParsePatch([]byte(`[{"op":"replace","path":"/doc/nope","value":1}]`))
				return err
			},
			want: `invalid member '/doc/nope' at index 0: unknown member "nope"`,
		},
		{
			name: "filter field type",
			err: func(t *testing.T) error {
				_, err := quarry.New[markedFilterRow](fixture.OnPostgres, "filters", quarry.ColumnType("meta", core.SQLDate))
				return err
			},
			want: `column "meta" declares a civil date; use rowtype.Date, not struct { X int }`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.err(t)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), tagMarker)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}
