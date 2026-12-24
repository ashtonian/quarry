//go:build unit

package read_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/exchange"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/apitest/fixture"
	"github.com/ashtonian/quarry/internal/quarrytest"
	"github.com/ashtonian/quarry/quarryerr"
	"github.com/ashtonian/quarry/quarryplan"
)

// A list's expansions name expandable relations, each mask names its
// target's response fields, and the page holds to the bounds: every
// refusal is the code a client branches on, naming the field or
// parameter.
func TestParseList_Expand(t *testing.T) {
	r := quarrytest.RelationResources(t, fixture.OnPostgres)
	for _, tc := range []struct {
		name         string
		query        url.Values
		code, detail string
		value        string
	}{
		{"an unknown relation", url.Values{filter.ParamExpand: {"gadgets"}}, quarryerr.CodeUnknownField.String(), quarryerr.DetailField, "gadgets"},
		{"a column", url.Values{filter.ParamExpand: {"name"}}, quarryerr.CodeInvalidRelation.String(), quarryerr.DetailField, "name"},
		{"a pair table compared by key", url.Values{filter.ParamExpand: {"zones"}}, quarryerr.CodeInvalidRelation.String(), quarryerr.DetailField, "zones"},
		{"a second hop", url.Values{filter.ParamExpand: {"commands.receipts"}}, quarryerr.CodeUnknownField.String(), quarryerr.DetailField, "commands.receipts"},
		{"a mask of a relation not expanded", url.Values{filter.ParamExpand: {"commands"}, filter.ExpandFieldsParam("tags"): {"label"}}, quarryerr.CodeInvalidListParam.String(), quarryerr.DetailParameter, "fields[tags]"},
		{"a mask of a second hop", url.Values{filter.ParamExpand: {"commands"}, filter.ExpandFieldsParam("commands.receipts"): {"ok"}}, quarryerr.CodeInvalidListParam.String(), quarryerr.DetailParameter, "fields[commands.receipts]"},
		{"a mask naming no field of the target", url.Values{filter.ParamExpand: {"commands"}, filter.ExpandFieldsParam("commands"): {"colour"}}, quarryerr.CodeUnknownField.String(), quarryerr.DetailParameter, "fields[commands]"},
		{"four relations included and expanded", url.Values{filter.ParamExpand: {"commands,type,tags"}, filter.ParamInclude: {"shared_types"}}, quarryerr.CodeInvalidRelation.String(), quarryerr.DetailParameter, filter.ParamExpand},
		{"a page too large to expand", url.Values{filter.ParamExpand: {"commands"}, filter.ParamPageSize: {"501"}}, quarryerr.CodeInvalidListParam.String(), quarryerr.DetailParameter, filter.ParamPageSize},
		{"a mask given twice", url.Values{filter.ParamExpand: {"commands"}, filter.ExpandFieldsParam("commands"): {"id", "status"}}, quarryerr.CodeInvalidListParam.String(), quarryerr.DetailParameter, "fields[commands]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.Devices.Table().ParseList(tc.query)
			var pe *quarryerr.Error
			require.ErrorAs(t, err, &pe)
			assert.Equal(t, tc.code, pe.Code, pe.Message)
			assert.Equal(t, tc.value, pe.Details[tc.detail], pe.Message)
		})
	}

	t.Run("an included relation expanded counts once", func(t *testing.T) {
		req, err := r.Devices.Table().ParseList(url.Values{filter.ParamExpand: {"commands,type"}, filter.ParamInclude: {"commands,tags"}, filter.ExpandFieldsParam("commands"): {" status ,status,"}})
		require.NoError(t, err)
		assert.Equal(t, []string{"commands", "type"}, req.Expand())
		assert.Equal(t, []string{"commands", "tags"}, req.Include())
		assert.Equal(t, []string{"status"}, req.ExpandFields("commands"))
		assert.Nil(t, req.ExpandFields("type"), "no mask carries every field")
	})

	t.Run("a body names the same parameters", func(t *testing.T) {
		req, err := r.Devices.Table().ParseListBody(strings.NewReader(`{"expand":["commands","tags"],"fields[tags]":["label"]}`))
		require.NoError(t, err)
		assert.Equal(t, []string{"commands", "tags"}, req.Expand())
		assert.Equal(t, []string{"label"}, req.ExpandFields("tags"))
		_, err = r.Devices.Table().ParseListBody(strings.NewReader(`{"expand":"commands"}`))
		var pe *quarryerr.Error
		require.ErrorAs(t, err, &pe)
		assert.Equal(t, quarryerr.CodeInvalidListParam.String(), pe.Code)
	})

	t.Run("a facets request takes no expansion", func(t *testing.T) {
		_, err := r.Devices.Table().ParseFacets(url.Values{filter.ParamFacets: {"commands"}, filter.ParamExpand: {"commands"}})
		var pe *quarryerr.Error
		require.ErrorAs(t, err, &pe)
		assert.Equal(t, quarryerr.CodeInvalidListParam.String(), pe.Code)
	})

	t.Run("quarryplan.List compiles no expansion", func(t *testing.T) {
		req, err := r.Devices.Table().ParseList(url.Values{filter.ParamExpand: {"commands"}, filter.ParamFacets: {"commands"}})
		require.NoError(t, err)
		_, err = quarryplan.List(r.Devices.Table(), req, quarrytest.RelationScopeT1())
		require.EqualError(t, err, "quarry: devices: quarryplan.List: the list request expands commands, whose rows List and ListPartial read")
		facets, err := quarryplan.Facets(r.Devices.Table(), req, quarrytest.RelationScopeT1())
		require.NoError(t, err, "a facet reads no expansion")
		assert.NotNil(t, facets)
	})
}

// An expansion is declared on a relation that can carry its rows: one
// grouped by the owner's key, a belongs-to naming its target by key, a
// positive limit, a limit only beside Expandable, and a target whose key
// names one row: the model checks it with no provider. MaxExpandRows is positive.
func TestRelated_Expandable(t *testing.T) {
	commands := quarry.MustDefine[quarrytest.RelCommand]("commands", quarry.TenantColumn("tenant_id"))
	unverified := quarry.MustDefine[quarrytest.RelCommand]("commands", quarry.TenantColumn("tenant_id"), quarry.UnverifiedKey())
	for _, tc := range []struct {
		name    string
		rel     quarry.Relation
		wantErr string
	}{
		{"a limit without Expandable", quarry.HasMany(commands, "device_id", quarry.ExpandLimit(3)), `quarry: devices: relation "rel": ExpandLimit caps an expansion, and the relation is not Expandable`},
		{"a limit below one", quarry.HasMany(commands, "device_id", quarry.Expandable(), quarry.ExpandLimit(-1)), `quarry: devices: relation "rel": ExpandLimit -1 is not positive`},
		{"a limit of none", quarry.HasMany(commands, "device_id", quarry.Expandable(), quarry.ExpandLimit(0)), `quarry: devices: relation "rel": ExpandLimit 0 is not positive`},
		{"a has-many on another owner column", quarry.HasMany(commands, "device_id", quarry.References("name"), quarry.Expandable()), `quarry: devices: relation "rel": an expansion groups related rows by the owner's key (id), and the relation correlates on name`},
		{"a belongs-to referencing another target column", quarry.BelongsTo(commands, "name", quarry.References("status"), quarry.Expandable()), `quarry: devices: relation "rel": an expansion names a belongs-to's target by its key (id), and the foreign key references status`},
		{"a target whose key is unverified", quarry.HasMany(unverified, "device_id", quarry.Expandable()), `quarry: devices: relation "rel": an expansion names each row of commands by its key, and commands is declared UnverifiedKey, whose key several rows may have`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			devices := quarry.MustDefine[quarrytest.RelDevice]("devices", quarry.TenantColumn("tenant_id"))
			_, err := quarry.NewModel(quarry.Related(devices, "rel", tc.rel))
			require.EqualError(t, err, tc.wantErr)
		})
	}
	_, err := quarry.New[quarrytest.RelDevice](fixture.OnPostgres, "devices", quarry.MaxExpandRows(0))
	require.EqualError(t, err, "quarry: devices: MaxExpandRows 0 is not positive")

	devices := quarry.MustDefine[quarrytest.RelDevice]("devices", quarry.TenantColumn("tenant_id"))
	model := quarry.MustModel(quarry.Related(devices, "commands", quarry.HasMany(commands, "device_id", quarry.Expandable())))
	bound := quarrytest.BindModel(t, model, fixture.OnPostgres)
	reg := exchange.NewSchemaRegistry()
	require.NoError(t, exchange.RegisterResources(reg, bound))
	f := reg.SchemaFor("devices").Filter.Fields["commands"]
	require.NotNil(t, f)
	assert.True(t, f.Expandable, "the schema document lists the expansion")
	assert.False(t, f.Includable, "an expansion does not make its relation includable")
	target := reg.SchemaFor(f.Relation.Target)
	require.NotNil(t, target, "the relation names the target's registered schema")
	assert.Contains(t, target.Mask.Fields, "status", "whose mask lists what fields[commands] may name")
}
