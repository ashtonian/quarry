package fleet

import (
	"fmt"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/examples/sqlc/internal/onestructdb"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryfield"
)

// DefineModel is Define over sqlc's generated model instead of Device: the
// one-struct form. The model is generated, so what Device says in tags is
// declared here, where the compiler checks every field it names.
func DefineModel() (*quarry.Definition[onestructdb.Device], error) {
	devices, err := quarry.Define[onestructdb.Device](devicesTable, quarry.TenantColumn(tenantColumn), quarry.PageSize(defaultPageSize, maxPageSize),
		quarry.CreatedAt("created_at"), quarry.VersionColumn("version"), modelFields())
	if err != nil {
		err = fmt.Errorf("devices resource over sqlc's model: %w", err)
		return nil, err
	}
	return devices, nil
}

func modelFields() quarry.ResourceOption {
	written := core.WriteCreate | core.WriteReplace
	var d onestructdb.Device
	fields := quarry.Fields(&d,
		quarryfield.Of(&d.ID, quarryfield.Filter(), quarryfield.Sort()),
		quarryfield.Of(&d.Name, quarryfield.Filter(), quarryfield.Sort(), quarryfield.Patch(), quarryfield.Required(written),
			quarryfield.FilterOps(filter.OpEq, filter.OpILike, filter.OpContains)),
		quarryfield.Of(&d.Kind, quarryfield.Filter(), quarryfield.Facet(), quarryfield.Create(), quarryfield.Required(core.WriteCreate),
			quarryfield.Enum("sensor", "gateway", "camera"), quarryfield.FacetTerms(10)),
		quarryfield.Of(&d.Firmware, quarryfield.Filter(), quarryfield.Sort(), quarryfield.Patch(), quarryfield.Required(written)),
		quarryfield.Of(&d.Online, quarryfield.Filter(), quarryfield.Facet(), quarryfield.Patch()),
		quarryfield.Of(&d.CreatedAt, quarryfield.Filter(), quarryfield.Sort()),
	)
	return fields
}
