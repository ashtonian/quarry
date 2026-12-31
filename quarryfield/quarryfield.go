// Package quarryfield declares a row type's fields in code, saying what its
// struct tags would:
//
//	var d Device
//	quarry.MustDefine[Device]("devices",
//		quarry.Fields(&d,
//			quarryfield.Of(&d.ID, quarryfield.Filter(), quarryfield.Sort()),
//			quarryfield.Of(&d.Name, quarryfield.Filter(), quarryfield.Patch(),
//				quarryfield.MaxLen(200), quarryfield.Required(core.WriteCreate|core.WriteReplace)),
//		),
//	)
//
// It serves a row type the application does not own, such as one sqlc or
// protobuf generates, and it names fields where the compiler checks them.
// Each option says what one struct tag does, so a declaration in code and the
// same one in tags generate the same schemas, and each is checked by the same
// rules. A setting is declared once: Define refuses one a field's tag and an
// option both give, or two options give.
//
// What encoding/json reads stays in the json tag: a field's name in requests
// and responses, and whether it is written at all (json:"-"). The members of
// a document declare their own rules (default, required and the bounds) in
// their own types' tags; the paths and elements a resource queries in a
// document can be declared here (Paths, Elements).
package quarryfield

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/patch"
)

// Option is one thing declared of a field, saying what one of its struct
// tags would.
type Option struct {
	settings []core.FieldSetting
}

// Of declares the field that field points to, such as &d.Name of the row d
// given to quarry.Fields: the compiler checks the field's name. A field an
// embedded struct promotes is pointed to the same way.
func Of[F any](field *F, options ...Option) core.FieldDeclaration {
	settings := settingsOf(options)
	declaration := core.DeclareField(field, settings...)
	return declaration
}

func settingsOf(options []Option) []core.FieldSetting {
	var settings []core.FieldSetting
	for _, option := range options {
		settings = append(settings, option.settings...)
	}
	return settings
}

func setting(source, tag, value string) Option {
	option := Option{settings: []core.FieldSetting{{Tag: tag, Value: value, Source: "quarryfield." + source}}}
	return option
}

// invalid is an option whose arguments no tag can hold, which schema
// generation refuses with why.
func invalid(source, tag string, why error) Option {
	option := Option{settings: []core.FieldSetting{{Tag: tag, Source: "quarryfield." + source, Err: why}}}
	return option
}

func capability(source string, c core.Capability) Option {
	option := setting(source, "quarry", string(c))
	return option
}

// Filter lets requests filter by the field, with its type's operators unless
// FilterOps names others (quarry:"filter").
func Filter() Option {
	option := capability("Filter", core.CapabilityFilter)
	return option
}

// Sort lets requests sort by the field (quarry:"sort").
func Sort() Option {
	option := capability("Sort", core.CapabilitySort)
	return option
}

// Patch lets a client write the field on every write (quarry:"patch").
func Patch() Option {
	option := capability("Patch", core.CapabilityPatch)
	return option
}

// Create lets a client write the field when it creates the row, and never
// after (quarry:"create").
func Create() Option {
	option := capability("Create", core.CapabilityCreate)
	return option
}

// Server leaves the field to the server's own writes (quarry:"server").
func Server() Option {
	option := capability("Server", core.CapabilityServer)
	return option
}

// Search includes the field in a list's search (quarry:"search").
func Search() Option {
	option := capability("Search", core.CapabilitySearch)
	return option
}

// Facet lets requests facet by the field, which needs Filter
// (quarry:"facet"). FacetTerms and FacetRanges shape its buckets.
func Facet() Option {
	option := capability("Facet", core.CapabilityFacet)
	return option
}

// Group lets a list group its rows by the field, which needs Filter
// (quarry:"group").
func Group() Option {
	option := capability("Group", core.CapabilityGroup)
	return option
}

// Aggregate lets a list aggregate the field's values by funcs, count with
// them, or by every function its type takes when funcs names none, which
// needs Filter (quarry:"aggregate", aggregate).
func Aggregate(funcs ...filter.AggregateFunc) Option {
	option := capability("Aggregate", core.CapabilityAggregate)
	if len(funcs) == 0 {
		return option
	}
	names := make([]string, len(funcs))
	for i, fn := range funcs {
		names[i] = string(fn)
	}
	named := setting("Aggregate", "aggregate", strings.Join(names, ","))
	option.settings = append(option.settings, named.settings...)
	return option
}

// Include lets requests include the field's related keys, which needs Filter
// (quarry:"include").
func Include() Option {
	option := capability("Include", core.CapabilityInclude)
	return option
}

// Exclude grants nothing, and keeps a document's members out of sorts
// (quarry:"-").
func Exclude() Option {
	option := setting("Exclude", "quarry", "-")
	return option
}

// FilterOps names the operators a filter may apply to the field, in place of
// its type's defaults (filter_ops). Naming none is refused.
func FilterOps(ops ...filter.FilterOperator) Option {
	if len(ops) == 0 {
		option := invalid("FilterOps", "filter_ops", errors.New("names at least one operator; without the option the field takes its type's defaults"))
		return option
	}
	names := make([]string, len(ops))
	for i, op := range ops {
		names[i] = string(op)
	}
	option := setting("FilterOps", "filter_ops", strings.Join(names, ","))
	return option
}

// PatchOps names the operations a patch may apply to the field, in place of
// its type's defaults (patch_ops). Naming none is refused.
func PatchOps(ops ...patch.PatchOp) Option {
	if len(ops) == 0 {
		option := invalid("PatchOps", "patch_ops", errors.New("names at least one operation; without the option the field takes its type's defaults"))
		return option
	}
	names := make([]string, len(ops))
	for i, op := range ops {
		names[i] = string(op)
	}
	option := setting("PatchOps", "patch_ops", strings.Join(names, ","))
	return option
}

// SortDefault makes the field the order of a list that names none
// (sort_default).
func SortDefault(direction filter.SortDirection) Option {
	option := setting("SortDefault", "sort_default", string(direction))
	return option
}

// FacetTerms facets the field by its values, the limit most common ones; 0
// takes the default (facet:"terms:N").
func FacetTerms(limit int) Option {
	value := string(filter.FacetTerms)
	if limit != 0 {
		value += ":" + strconv.Itoa(limit)
	}
	option := setting("FacetTerms", "facet", value)
	return option
}

// Range is one bucket of a range facet: Between or AtLeast.
type Range struct {
	text string
}

// Between is the bucket of the values from min up to max.
func Between(min, max float64) Range {
	bucket := Range{text: number(min) + "-" + number(max)}
	return bucket
}

// AtLeast is the bucket of the values from min on.
func AtLeast(min float64) Range {
	bucket := Range{text: number(min) + "+"}
	return bucket
}

func number(v float64) string {
	text := strconv.FormatFloat(v, 'f', -1, 64)
	return text
}

// FacetRanges facets the field by these buckets, which may not overlap
// (facet:"range:0-50,50+").
func FacetRanges(ranges ...Range) Option {
	texts := make([]string, len(ranges))
	for i, r := range ranges {
		texts[i] = r.text
	}
	option := setting("FacetRanges", "facet", string(filter.FacetTypeRange)+":"+strings.Join(texts, ","))
	return option
}

// Indexed says the database indexes the field (indexed:"true").
func Indexed() Option {
	option := setting("Indexed", "indexed", "true")
	return option
}

// Label names the field for a person, in the schema document (label).
func Label(text string) Option {
	option := setting("Label", "label", text)
	return option
}

// Description says what the field holds, in the schema document
// (description).
func Description(text string) Option {
	option := setting("Description", "description", text)
	return option
}

// Column names the field's column, "-" for a field that is none (the column
// tag, db by default).
func Column(name string) Option {
	option := setting("Column", core.ColumnSetting, name)
	return option
}

// Enum limits a string field, or each element of an array of strings, to
// values (enum).
func Enum(values ...string) Option {
	if len(values) == 0 {
		option := invalid("Enum", core.ConstraintEnum, fmt.Errorf("an enum lists at least one value"))
		return option
	}
	option := setting("Enum", core.ConstraintEnum, core.FormatEnumTag(values))
	return option
}

// MinLen is the fewest characters the field holds, or bytes of a byte field
// (minlen).
func MinLen(n int) Option {
	option := setting("MinLen", core.ConstraintMinLen, strconv.Itoa(n))
	return option
}

// MaxLen is the most characters the field holds, or bytes of a byte field
// (maxlen).
func MaxLen(n int) Option {
	option := setting("MaxLen", core.ConstraintMaxLen, strconv.Itoa(n))
	return option
}

// Min is the least value the field holds, an exact decimal such as "0.01"
// (min).
func Min(value string) Option {
	option := setting("Min", core.ConstraintMin, value)
	return option
}

// Max is the greatest value the field holds, an exact decimal (max).
func Max(value string) Option {
	option := setting("Max", core.ConstraintMax, value)
	return option
}

// Numeric declares the digits a decimal field holds, as numeric(precision,
// scale) does (numeric).
func Numeric(precision, scale int) Option {
	option := setting("Numeric", core.ConstraintNumeric, strconv.Itoa(precision)+","+strconv.Itoa(scale))
	return option
}

// MinItems is the fewest elements the array holds (minitems).
func MinItems(n int) Option {
	option := setting("MinItems", core.ConstraintMinItems, strconv.Itoa(n))
	return option
}

// MaxItems is the most elements the array holds (maxitems).
func MaxItems(n int) Option {
	option := setting("MaxItems", core.ConstraintMaxItems, strconv.Itoa(n))
	return option
}

// Required names the whole writes that must give the field a value, such as
// core.WriteCreate|core.WriteReplace (required).
func Required(ops core.WriteOperations) Option {
	option := setting("Required", core.TagRequired, ops.String())
	return option
}

// Storage says how a document's column holds it (storage).
func Storage(storage filter.JSONStorage) Option {
	option := setting("Storage", "storage", string(storage))
	return option
}

// EnumStorage declares the column a database enum of the field's Enum
// values, in their order (storage:"enum").
func EnumStorage() Option {
	option := setting("EnumStorage", "storage", core.StorageEnum)
	return option
}

// ScalarStorage declares the scalar a struct field's column holds, which it
// then filters and sorts as (storage:"scalar:<type>").
func ScalarStorage(t core.FieldType) Option {
	option := setting("ScalarStorage", "storage", "scalar:"+string(t))
	return option
}

// Geo declares the field a point stored as storage says (geo).
func Geo(storage filter.GeoStorageType) Option {
	option := setting("Geo", "geo", string(storage))
	return option
}

// GeoSRID is the spatial reference of a geometry column (geo_srid).
func GeoSRID(srid int) Option {
	option := setting("GeoSRID", "geo_srid", strconv.Itoa(srid))
	return option
}

// GeoMembers names the latitude and longitude members of a point stored as
// JSON (geo_lat, geo_lon).
func GeoMembers(lat, lon string) Option {
	latitude := setting("GeoMembers", "geo_lat", "$."+lat)
	longitude := setting("GeoMembers", "geo_lon", "$."+lon)
	option := Option{settings: append(latitude.settings, longitude.settings...)}
	return option
}

// Junction is the join table of a relation a field holds the target keys of.
type Junction struct {
	// Table is the join table.
	Table string
	// SourceColumns are the join table's columns holding the owner's key, and
	// TargetColumns those holding the target's, one a column of each key.
	SourceColumns []string
	TargetColumns []string
	// OwnerKey are the owner's columns SourceColumns pair with; ["id"] when
	// nil.
	OwnerKey []string
	// TenantColumn is the join table's tenant column, "" for one with none.
	TenantColumn string
}

// Relation declares the field the keys of a relation's targets, held in j
// (relation).
func Relation(j Junction) Option {
	columns := func(names []string) (string, error) {
		for _, name := range names {
			if !core.IsIdentifier(name) {
				err := fmt.Errorf("%q is not a SQL identifier", name)
				return "", err
			}
		}
		text := strings.Join(names, "+")
		return text, nil
	}
	ownerKey := j.OwnerKey
	if ownerKey == nil {
		ownerKey = []string{core.DefaultPrimaryKey}
	}
	tenant := "-"
	if j.TenantColumn != "" {
		tenant = j.TenantColumn
	}
	parts := make([]string, 0, 5)
	for _, names := range [][]string{{j.Table}, j.SourceColumns, j.TargetColumns, ownerKey, {tenant}} {
		if len(names) == 1 && names[0] == "-" {
			parts = append(parts, "-")
			continue
		}
		part, err := columns(names)
		if err != nil {
			option := invalid("Relation", "relation", err)
			return option
		}
		parts = append(parts, part)
	}
	option := setting("Relation", "relation", strings.Join(parts, ","))
	return option
}

// RelationName names a relation field the json tag hides (relation_name).
func RelationName(name string) Option {
	option := setting("RelationName", "relation_name", name)
	return option
}

// Path declares a typed member of a document field, as an entry of its paths
// or elements tag does.
type Path struct {
	// Member is the member's name, or names joined by "." for a nested one.
	Member string
	// Type is the member's type; FieldTypeArray for an array of Elem.
	Type core.FieldType
	Elem core.FieldType
	// Sort, Facet and Indexed make a path a sort key, facet it by its terms
	// and say the database indexes it. An element's path takes none of them
	// but Indexed.
	Sort, Facet, Indexed bool
	// Group and Aggregate let a list group its rows by the path and
	// aggregate its values by every function its type takes. An element's
	// path takes neither.
	Group, Aggregate bool
}

func (p Path) entry() (string, error) {
	for _, part := range []string{p.Member, string(p.Type), string(p.Elem)} {
		if strings.ContainsAny(part, ":;") {
			err := fmt.Errorf("path %q: a member and its types hold no \":\" or \";\"", p.Member)
			return "", err
		}
	}
	fieldType := string(p.Type)
	if p.Type == core.FieldTypeArray {
		fieldType = "[]" + string(p.Elem)
	}
	entry := p.Member + ":" + fieldType
	var capabilities []string
	if p.Sort {
		capabilities = append(capabilities, string(core.CapabilitySort))
	}
	if p.Facet {
		capabilities = append(capabilities, string(core.CapabilityFacet))
	}
	if p.Group {
		capabilities = append(capabilities, string(core.CapabilityGroup))
	}
	if p.Aggregate {
		capabilities = append(capabilities, string(core.CapabilityAggregate))
	}
	if p.Indexed {
		capabilities = append(capabilities, "indexed")
	}
	if len(capabilities) > 0 {
		entry += ":" + strings.Join(capabilities, "+")
	}
	return entry, nil
}

func pathsOption(source, tag string, paths []Path) Option {
	entries := make([]string, len(paths))
	for i, p := range paths {
		entry, err := p.entry()
		if err != nil {
			option := invalid(source, tag, err)
			return option
		}
		entries[i] = entry
	}
	option := setting(source, tag, strings.Join(entries, ";"))
	return option
}

// Paths declares the members of a document field requests filter by (paths).
func Paths(paths ...Path) Option {
	option := pathsOption("Paths", "paths", paths)
	return option
}

// Elements declares the members of a JSON array's elements a filter's
// element conditions read (elements).
func Elements(paths ...Path) Option {
	option := pathsOption("Elements", "elements", paths)
	return option
}
