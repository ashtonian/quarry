package filter

import (
	"cmp"
	"database/sql/driver"
	"encoding"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/filterbase"
)

// rowColumn is the row column a field named name reads, the column the
// read-set checks hold to T's own. Without a column mapper (expr "") it is
// the column the field's SQL names, MappedExpr having held it to an
// identifier; a column tag of "-" leaves the field reading its
// conventional column, which a resource then refuses as none of T's. With
// a mapper it is FieldColumn's: "" for a column that is no identifier or a
// field that is no column, since only the mapper's own SQL reads it.
func rowColumn(g *core.SchemaGenerator, field *core.Field, name, expr string) (string, error) {
	if expr == "" {
		column, err := g.ColumnName(name, field.Tags().Column)
		return column, err
	}
	column, ok, err := g.FieldColumn(field)
	if err == nil && ok {
		return column, nil
	}
	return "", nil
}

// GenerateFilterSchema generates a ResourceSchema from struct tags on type T.
func GenerateFilterSchema[T any](g *core.SchemaGenerator) (*ResourceSchema, error) {
	filterSchema, err := GenerateFilterSchemaFor(g, reflect.TypeFor[T]())
	return filterSchema, err
}

// GenerateFilterSchemaFor is GenerateFilterSchema of t, a struct type or a
// pointer to one, for a caller that holds the row type as a value.
func GenerateFilterSchemaFor(g *core.SchemaGenerator, t reflect.Type) (*ResourceSchema, error) {
	kind := t.Kind()
	if kind == reflect.Pointer {
		t = t.Elem()
	}
	filterSchema, err := generateFilterSchema(g, t)
	return filterSchema, err
}

// filterFields are the fields of one struct type's filter schema, gathered a
// field at a time.
type filterFields struct {
	byName map[string]*FieldSchema
	// candidates are the struct's fields as server policies may name them,
	// in walk order.
	candidates []policyCandidate
	withheld   map[string]*filterbase.WrittenText
}

func generateFilterSchema(g *core.SchemaGenerator, t reflect.Type) (*ResourceSchema, error) {
	kind := t.Kind()
	if kind != reflect.Struct {
		err := fmt.Errorf("expected struct type, got %s", t.Kind())
		return nil, err
	}

	tableName, err := g.TableName(t)
	if err != nil {
		return nil, err
	}
	walk, err := g.StructFields(t)
	if err != nil {
		return nil, err
	}
	gathered := &filterFields{byName: make(map[string]*FieldSchema)}
	for field := range walk.Fields() {
		err = gathered.add(g, walk, tableName, field)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.Label(), err)
			return nil, err
		}
	}

	policyFields, refused := indexPolicyNames(gathered.candidates)
	filterSchema := &ResourceSchema{Name: tableName, Fields: gathered.byName, PolicyFields: policyFields, policyRefused: refused, withheld: gathered.withheld}
	return filterSchema, nil
}

// add gathers field of table, one of walk: as the filter field its tags make
// it, with its document's, or as a column policies alone may name.
func (s *filterFields) add(g *core.SchemaGenerator, walk *core.StructFields, table string, field *core.Field) error {
	tags := field.Tags()
	enum := field.Enum()
	if len(enum) > 0 {
		err := enumField(g, field)
		if err != nil {
			return err
		}
	}
	err := g.CheckDocument(field)
	if err != nil {
		return err
	}
	name := field.External()
	if tags.Relation != "" {
		name = field.RelationName()
	}
	if !tags.Quarry.Filter || name == "" {
		err = checkColumnTags(tags)
		if err != nil {
			return err
		}
		column, ok := policyColumn(g, table, field)
		if ok {
			s.candidates = append(s.candidates, column)
		}
		return nil
	}
	_, exists := s.byName[name]
	if exists {
		err = fmt.Errorf("duplicate filter field name %q", name)
		return err
	}

	fs, err := filterField(g, walk, table, name, field)
	if err != nil {
		return err
	}
	s.byName[name] = fs
	s.candidates = append(s.candidates, requestCandidate(field, fs))
	if core.IsDocument(fs.DataType) {
		err = s.addDocument(g, field, fs)
		return err
	}
	if tags.Paths != "" || tags.Elements != "" {
		err = fmt.Errorf("paths are declared on json or object fields, not %s", fs.DataType)
		return err
	}
	return nil
}

// addDocument gathers the paths document field fs declares as fields of their
// own, and gives fs its elements. Where the column holds the text its type
// writes, both are withheld.
func (s *filterFields) addDocument(g *core.SchemaGenerator, field *core.Field, fs *FieldSchema) error {
	record := filterbase.OfField(fs)
	err := declaresBelowWrittenText(record.Written, field.Tags())
	if err != nil {
		return err
	}
	paths, err := documentPathFields(g, field, fs)
	if err != nil {
		return err
	}
	if record.Written.Settled() {
		// The paths of its type's members tagged filter, which declaring
		// the column JSON offers.
		s.withheld = withhold(s.withheld, record.Written, pathNames(paths))
		paths = nil
	}
	for _, p := range paths {
		_, exists := s.byName[p.ExternalName]
		if exists {
			err = fmt.Errorf("path %q collides with another field", p.ExternalName)
			return err
		}
		s.byName[p.ExternalName] = p
		s.candidates = append(s.candidates, policyCandidate{goName: field.GoName(), name: p.ExternalName, request: true, field: p})
	}
	elems, err := documentElements(g, field, fs)
	if err != nil {
		return err
	}
	switch {
	case elems != nil && record.Written.Settled():
		record.Written.Elements = true
	case elems != nil:
		fs.Elements = elems
		fs.AllowedOperators = append(fs.AllowedOperators, OpSome, OpNone, OpEvery)
	}
	return nil
}

// filterField is field, one of walk, as the filter field name of table: all
// its tags declare but its document's paths and elements (addDocument).
func filterField(g *core.SchemaGenerator, walk *core.StructFields, table, name string, field *core.Field) (*FieldSchema, error) {
	tags := field.Tags()
	info, err := g.FieldType(field)
	if err != nil {
		return nil, err
	}
	dataType := info.Type
	// Geo tag overrides field type detection.
	var geo *GeoFieldConfig
	if tags.Geo != "" {
		dataType = core.FieldTypeGeo
		geo, err = parseGeoTag(&tags)
		if err != nil {
			return nil, err
		}
	}
	expr, err := g.MappedExpr(table, name, dataType, tags.Column)
	if err != nil {
		return nil, err
	}
	operators, err := taggedOperators(g, tags, info, dataType)
	if err != nil {
		return nil, err
	}

	fs := &FieldSchema{
		ExternalName:     name,
		Table:            table,
		Expr:             expr,
		DataType:         dataType,
		NumberKind:       info.NumberKind,
		Wire:             field.Wire(),
		Elem:             info.Elem,
		AllowedOperators: operators,
		Indexed:          tags.Indexed,
		EnumValues:       field.Enum(),
		Enum:             info.Enum,
		Label:            tags.Label,
		Description:      tags.Description,
		Facetable:        tags.Quarry.Facet,
		Groupable:        tags.Quarry.Group,
		Searchable:       tags.Quarry.Search,
		Includable:       tags.Quarry.Include,
		GeoConfig:        geo,
	}
	if tags.Relation == "" {
		fs.Column, err = rowColumn(g, field, name, expr)
		if err != nil {
			return nil, err
		}
	}
	fs.FacetSchema, err = taggedFacet(tags, name)
	if err != nil {
		return nil, err
	}
	aggregates, err := taggedAggregates(tags)
	if err != nil {
		return nil, err
	}
	if tags.Relation != "" {
		relation, err := g.RelationTag(walk, field)
		if err != nil {
			return nil, err
		}
		err = relate(fs, relation, tags.FilterOps == "")
		if err != nil {
			return nil, err
		}
	}
	err = applyStorage(g, fs, field)
	if err != nil {
		return nil, err
	}
	record := filterbase.OfField(fs)
	record.Written, err = fieldWrittenText(g, field, fs.DataType)
	if err != nil {
		return nil, err
	}
	if tags.FilterOps == "" {
		// Of its type's defaults, a document whose column holds the text
		// its type writes takes the NULL tests alone (FieldOperators): a
		// request naming another is refused with why (operatorRefusal).
		fs.AllowedOperators = slices.DeleteFunc(fs.AllowedOperators, fs.refuses)
	}
	err = holdCapabilities(fs, tags.Quarry.Aggregate, aggregates)
	if err != nil {
		return nil, err
	}
	if fs.IsScalarArray() {
		fs.Element = newElement(fs)
	}
	return fs, nil
}

// taggedOperators are the operators a field of dataType takes: those its
// filter_ops tag names, or its type's defaults, of which an enumerated type
// takes those that compare it whole.
func taggedOperators(g *core.SchemaGenerator, tags core.Tags, info core.TypeInfo, dataType core.FieldType) ([]FilterOperator, error) {
	if tags.FilterOps != "" {
		named, err := parseOperatorList(strings.Split(tags.FilterOps, ","))
		return named, err
	}
	defaults, err := defaultFilterOpsFor(g, dataType)
	if err != nil {
		return nil, err
	}
	if info.Enum != nil {
		defaults = enumOnly(defaults)
	}
	return defaults, nil
}

// taggedFacet is the facet a facet tag declares of the field name, nil where
// there is none.
func taggedFacet(tags core.Tags, name string) (*FacetSchema, error) {
	if tags.Facet == "" {
		return nil, nil
	}
	if !tags.Quarry.Facet {
		err := fmt.Errorf("facet:%q on a field without the facet capability", tags.Facet)
		return nil, err
	}
	facet, err := parseFacetTag(tags.Facet)
	if err != nil {
		err = fmt.Errorf("facet:%q: %w", tags.Facet, err)
		return nil, err
	}
	facet.Field = name
	return facet, nil
}

// taggedAggregates are the functions an aggregate tag declares, none where
// there is no tag.
func taggedAggregates(tags core.Tags) ([]AggregateFunc, error) {
	if tags.Aggregate == "" {
		return nil, nil
	}
	if !tags.Quarry.Aggregate {
		err := fmt.Errorf("aggregate:%q on a field without the aggregate capability", tags.Aggregate)
		return nil, err
	}
	declared, err := parseAggregateTag(tags.Aggregate)
	if err != nil {
		err = fmt.Errorf("aggregate:%q: %w", tags.Aggregate, err)
		return nil, err
	}
	return declared, nil
}

// relate makes fs the field of relation, compared as its target's key, with
// the operators such a key takes where byDefault has its tags name none.
func relate(fs *FieldSchema, relation *core.RelationSchema, byDefault bool) error {
	fs.Elem = ""
	fs.Relation = relation
	if len(relation.TargetColumns) == 1 {
		// Relation operators compare target keys, so values normalize and
		// advertise as the key's type, not "array".
		key := relation.TargetTypes[0]
		fs.DataType, fs.NumberKind, fs.Enum = key.Type, key.NumberKind, key.Enum
		if byDefault {
			fs.AllowedOperators = []FilterOperator{OpEq, OpNe, OpIn, OpNin, OpNull, OpNotNull}
		}
		return nil
	}
	// A key of several columns is no one value: the field compares none, as
	// a declared relation's does, and only asks whether the owner has pairs.
	fs.DataType, fs.NumberKind = core.FieldTypeArray, reflect.Invalid
	if byDefault {
		fs.AllowedOperators = []FilterOperator{OpNull, OpNotNull}
	}
	for _, op := range fs.AllowedOperators {
		if !op.IsNullTest() {
			err := fmt.Errorf("relation target key %s has %d columns, which $%s cannot name; it takes $null", strings.Join(relation.TargetColumns, "+"), len(relation.TargetColumns), op)
			return err
		}
	}
	return nil
}

// holdCapabilities holds fs to what its type takes of its operators and its
// capabilities, and gives it its aggregates: those declared, or its type's,
// where it has the capability. It is asked once storage has settled the
// type, which can make a document field a scalar.
func holdCapabilities(fs *FieldSchema, aggregatable bool, declared []AggregateFunc) error {
	err := CheckOperators(fs)
	if err != nil {
		return err
	}
	if fs.Facetable {
		err = CheckFacet(fs, fs.FacetConfig())
		if err != nil {
			return err
		}
	}
	if fs.Groupable {
		err = CheckGroupable(fs)
		if err != nil {
			return err
		}
	}
	if !aggregatable {
		return nil
	}
	fs.Aggregates, err = aggregatesOf(fs.DataType, declared)
	if err != nil {
		return err
	}
	err = CheckAggregatable(fs)
	return err
}

// GenerateSortSchema generates a SortSchema from struct tags on type T.
func GenerateSortSchema[T any](g *core.SchemaGenerator) (*SortSchema, error) {
	sortSchema, err := GenerateSortSchemaFor(g, reflect.TypeFor[T]())
	return sortSchema, err
}

// GenerateSortSchemaFor is GenerateSortSchema of t, as
// GenerateFilterSchemaFor is GenerateFilterSchema.
func GenerateSortSchemaFor(g *core.SchemaGenerator, t reflect.Type) (*SortSchema, error) {
	kind := t.Kind()
	if kind == reflect.Pointer {
		t = t.Elem()
	}
	sortSchema, err := generateSortSchema(g, t)
	return sortSchema, err
}

func generateSortSchema(g *core.SchemaGenerator, t reflect.Type) (*SortSchema, error) {
	tKind := t.Kind()
	if tKind != reflect.Struct {
		err := fmt.Errorf("expected struct type, got %s", t.Kind())
		return nil, err
	}

	tableName, err := g.TableName(t)
	if err != nil {
		return nil, err
	}
	walk, err := g.StructFields(t)
	if err != nil {
		return nil, err
	}
	fields := make(map[string]*SortFieldSchema)
	var withheld map[string]*filterbase.WrittenText
	var defaultField string
	var defaultDir SortDirection

	for field := range walk.Fields() {
		tags := field.Tags()
		info, err := g.FieldType(field)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.Label(), err)
			return nil, err
		}

		// One sort grammar: a scalar field is sortable when it opts in
		// with quarry:"…,sort".
		if !tags.Quarry.Excluded {
			dt := info.Type
			if core.IsDocument(dt) {
				withheld, err = addDocSortPaths(g, fields, withheld, tableName, field, dt)
				if err != nil {
					err = fmt.Errorf("field %s: %w", field.Label(), err)
					return nil, err
				}
			}
		}
		if !tags.Quarry.Sort {
			if tags.SortDefault != "" {
				err = fmt.Errorf("field %s: sort_default:%q on a field without the sort capability", field.Label(), tags.SortDefault)
				return nil, err
			}
			continue
		}
		if tags.Relation != "" {
			// A relation has no row column to sort or resume a cursor on.
			err = fmt.Errorf("field %s: relation fields are not sortable", field.Label())
			return nil, err
		}
		fieldName := field.External()
		if fieldName == "" {
			continue
		}
		ft := field.Type()
		nullable := core.IsNullableType(ft)
		fieldType, kind := info.Type, info.NumberKind
		if !sortable(ft, fieldType) {
			// A cursor carries a scalar per key; a document, array or geo
			// value has no portable order, and an interval or network
			// value's text order is not its order.
			err = fmt.Errorf("field %s: %s fields are not sortable", field.Label(), fieldType)
			return nil, err
		}
		if fieldType == core.FieldTypeObject {
			// A struct orders as the scalar its column holds, as it filters
			// (applyStorage). Only its declaration names that scalar: an
			// undeclared one would order as the database orders the
			// column (PostgreSQL text by its collation), not as its
			// cursor compares.
			scalar, err := ScalarStorage(g, field)
			if err != nil {
				err = fmt.Errorf("field %s: %w", field.Label(), err)
				return nil, err
			}
			if scalar.Type == "" {
				err = fmt.Errorf("field %s: a struct sorts as the scalar its column holds: declare it with storage:\"scalar:<type>\" (<type> is %s)", field.Label(), pathTypeNames)
				return nil, err
			}
			fieldType, kind = scalar.Type, scalar.NumberKind
		}
		// A mapper sees the field's own type, as the filter schema's does.
		expr, err := g.MappedExpr(tableName, fieldName, info.Type, tags.Column)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.Label(), err)
			return nil, err
		}
		column, err := g.ColumnName(fieldName, tags.Column)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.Label(), err)
			return nil, err
		}
		fields[fieldName] = &SortFieldSchema{
			Table:      tableName,
			Column:     column,
			Expr:       expr,
			DataType:   fieldType,
			NumberKind: kind,
			Enum:       info.Enum,
			Nullable:   nullable,
			Indexed:    tags.Indexed,
		}

		defaultTag := tags.SortDefault
		if defaultTag != "" {
			if defaultField != "" {
				err = fmt.Errorf("field %s: sort_default:%q: %s already declares the default sort", field.Label(), defaultTag, defaultField)
				return nil, err
			}
			switch SortDirection(defaultTag) {
			case SortAsc, SortDesc:
				defaultField, defaultDir = fieldName, SortDirection(defaultTag)
			default:
				err = fmt.Errorf("field %s: sort_default:%q is neither %q nor %q", field.Label(), defaultTag, SortAsc, SortDesc)
				return nil, err
			}
		}
	}

	maxFields := g.SortMaxFields()
	if maxFields <= 0 {
		maxFields = 3 // default
	}
	sortSchema := &SortSchema{
		Fields: fields, DefaultField: defaultField, DefaultDir: defaultDir, MaxFields: maxFields, withheld: withheld,
	}
	return sortSchema, nil
}

// --- Defaults ---

// defaultFilterOps maps FieldType to the operators a bare `quarry:"filter"`
// field gets; each is a subset of typeOperators. It is unexported so no
// caller can change another's defaults; DefaultFilterOps returns a copy.
//
// `$in` and `$nin` come as a pair. JSON documents default to containment,
// and arrays to containment and element conditions (`$some` / `$none` /
// `$every`), which every backend evaluates.
// Struct-typed (object) fields get no default: a struct the database holds
// as a scalar declares it with `storage:"scalar:<type>"` and takes that
// type's defaults, and a document opts in with filter_ops.
var defaultFilterOps = map[core.FieldType][]FilterOperator{ //nolint:gochecknoglobals // read-only
	core.FieldTypeString:    {OpEq, OpNe, OpContains, OpLike, OpILike, OpIn, OpNin},
	core.FieldTypeInt:       {OpEq, OpNe, OpGt, OpGte, OpLt, OpLte, OpIn, OpNin},
	core.FieldTypeFloat:     {OpEq, OpNe, OpGt, OpGte, OpLt, OpLte, OpIn, OpNin},
	core.FieldTypeDecimal:   {OpEq, OpNe, OpGt, OpGte, OpLt, OpLte, OpIn, OpNin},
	core.FieldTypeBool:      {OpEq, OpNe},
	core.FieldTypeTimestamp: {OpEq, OpNe, OpGt, OpGte, OpLt, OpLte},
	core.FieldTypeDate:      {OpEq, OpNe, OpGt, OpGte, OpLt, OpLte},
	core.FieldTypeTime:      {OpEq, OpNe, OpGt, OpGte, OpLt, OpLte},
	core.FieldTypeInterval:  {OpEq, OpNe, OpIn, OpNin},
	core.FieldTypeInet:      {OpEq, OpNe, OpIn, OpNin},
	core.FieldTypeCIDR:      {OpEq, OpNe, OpIn, OpNin},
	core.FieldTypeMACAddr:   {OpEq, OpNe, OpIn, OpNin},
	core.FieldTypeUUID:      {OpEq, OpNe, OpIn, OpNin},
	core.FieldTypeJSON:      {OpEq, OpNe, OpContains, OpHasKey, OpExists, OpNull},
	core.FieldTypeArray:     {OpContains, OpSome, OpNone, OpEvery, OpNull},
	core.FieldTypeGeo:       {OpNear, OpWithin},
}

// defaultFilterOpsFor returns a fresh copy of the default operators for a
// field type: GeneratorOptions.DefaultFilterOps when it names the type,
// otherwise the package defaults. Every schema owns its slice, so
// configuring one resource's operators cannot change another's.
func defaultFilterOpsFor(g *core.SchemaGenerator, ft core.FieldType) ([]FilterOperator, error) {
	names, ok := g.DefaultFilterOps(ft)
	if ok {
		ops, err := parseOperatorList(names)
		if err != nil {
			err = fmt.Errorf("DefaultFilterOps[%s]: %w", ft, err)
			return nil, err
		}
		return ops, nil
	}
	filterOpsFor := slices.Clone(defaultFilterOps[ft])
	return filterOpsFor, nil
}

// DefaultFilterOps returns a defensive copy of the package's default
// FieldType -> operators map. Callers can mutate the returned map without
// affecting the package-level defaults or other callers.
func DefaultFilterOps() map[core.FieldType][]FilterOperator {
	out := make(map[core.FieldType][]FilterOperator, len(defaultFilterOps))
	for k, v := range defaultFilterOps {
		ops := make([]FilterOperator, len(v))
		copy(ops, v)
		out[k] = ops
	}
	return out
}

// sortable reports whether a keyset can order and resume on a field: a scalar
// type, or a struct whose value reduces to one (driver.Valuer,
// encoding.TextMarshaler), which its storage tag declares.
func sortable(t reflect.Type, ft core.FieldType) bool {
	switch ft {
	case core.FieldTypeString, core.FieldTypeInt, core.FieldTypeFloat, core.FieldTypeDecimal,
		core.FieldTypeBool, core.FieldTypeTimestamp, core.FieldTypeDate, core.FieldTypeTime, core.FieldTypeUUID:
		return true
	case core.FieldTypeObject:
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		pt := reflect.PointerTo(t)
		ok := t.Implements(valuerType) || pt.Implements(valuerType) ||
			t.Implements(textMarshalerType) || pt.Implements(textMarshalerType)
		return ok
	}
	return false
}

var (
	valuerType        = reflect.TypeFor[driver.Valuer]()          //nolint:gochecknoglobals // read-only
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]() //nolint:gochecknoglobals // read-only
)

// addDocSortPaths adds the path sort keys a document field declares to
// fields. Where the field's column holds the text its type writes
// (filterbase.WrittenText), it refuses a paths tag and returns withheld with
// the names of the keys its type's members' sort tags imply instead, which
// declaring the column JSON offers.
func addDocSortPaths(g *core.SchemaGenerator, fields map[string]*SortFieldSchema, withheld map[string]*filterbase.WrittenText, tableName string, field *core.Field, dt core.FieldType) (map[string]*filterbase.WrittenText, error) {
	name := field.External()
	if name == "" {
		return withheld, nil
	}
	expr, err := g.MappedExpr(tableName, name, dt, field.Tags().Column)
	if err != nil {
		return nil, err
	}
	column, err := g.ColumnName(name, field.Tags().Column)
	if err != nil {
		return nil, err
	}
	scalar, err := ScalarStorage(g, field)
	if err != nil {
		return nil, err
	}
	written, err := fieldWrittenText(g, field, cmp.Or(scalar.Type, dt))
	if err != nil {
		return nil, err
	}
	err = declaresBelowWrittenText(written, field.Tags())
	if err != nil {
		return nil, err
	}
	keys, err := docSortPaths(g, field, dt, tableName, column, expr)
	if err != nil {
		return nil, err
	}
	if written.Settled() {
		withheld = withhold(withheld, written, corebase.SortedKeys(keys))
		return withheld, nil
	}
	for n, k := range keys {
		_, dup := fields[n]
		if dup {
			err = fmt.Errorf("sort path %q collides with another sort field", n)
			return nil, err
		}
		fields[n] = k
	}
	return withheld, nil
}

// enumField refuses an enum on a field whose values are not strings: the
// allowlist is text, compared with a string value or each element of an
// array of strings, and on any other type it would be read and never
// checked.
func enumField(g *core.SchemaGenerator, field *core.Field) error {
	tags := field.Tags()
	if tags.Geo != "" {
		err := errEnumType(core.FieldTypeGeo, "")
		return err
	}
	info, err := g.FieldType(field)
	if err != nil {
		return err
	}
	if !enumApplies(info.Type, info.Elem) {
		err = errEnumType(info.Type, info.Elem)
		return err
	}
	return nil
}

// enumApplies reports whether an enum constrains values of t (elements of
// elem for an array): string fields and arrays of strings.
func enumApplies(t, elem core.FieldType) bool {
	ok := t == core.FieldTypeString || t == core.FieldTypeArray && elem == core.FieldTypeString
	return ok
}

func errEnumType(t, elem core.FieldType) error {
	if t == core.FieldTypeArray {
		t = core.FieldType("array of " + string(elem))
	}
	err := fmt.Errorf("enum on a %s field; enum takes string fields and arrays of strings", t)
	return err
}
