package patch

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/jsonkeys"
)

// GeneratePatchSchema generates a PatchSchema from struct tags on type T:
// a path for every field tagged `quarry:"patch"`.
func GeneratePatchSchema[T any](g *core.SchemaGenerator) (*PatchSchema, error) {
	patchSchema, err := GeneratePatchSchemaFor(g, reflect.TypeFor[T]())
	return patchSchema, err
}

// GeneratePatchSchemaFor is GeneratePatchSchema of t, a struct type or a
// pointer to one, for a caller that holds the row type as a value.
func GeneratePatchSchemaFor(g *core.SchemaGenerator, t reflect.Type) (*PatchSchema, error) {
	patchSchema, err := generatePatchSchema(g, structOf(t), schemaFields{})
	return patchSchema, err
}

// GenerateServerPatchSchema generates the patch schema of the server's own
// writes: every field GeneratePatchSchema admits, every field tagged
// `quarry:"create"`, which a client writes only when it creates the row, and
// every field tagged `quarry:"server"` — a column only the server sets,
// such as a credential's fingerprint, which a request body must never
// reach. A server field the field-name tag hides (`json:"-"`) is addressed
// by its column.
func GenerateServerPatchSchema[T any](g *core.SchemaGenerator) (*PatchSchema, error) {
	serverPatchSchema, err := GenerateServerPatchSchemaFor(g, reflect.TypeFor[T]())
	return serverPatchSchema, err
}

// GenerateServerPatchSchemaFor is GenerateServerPatchSchema of t, as
// GeneratePatchSchemaFor is GeneratePatchSchema.
func GenerateServerPatchSchemaFor(g *core.SchemaGenerator, t reflect.Type) (*PatchSchema, error) {
	serverPatchSchema, err := generatePatchSchema(g, structOf(t), schemaFields{create: true, server: true})
	return serverPatchSchema, err
}

// GenerateCreateSchema generates the schema of a create body's members:
// every field GeneratePatchSchema admits, every field tagged
// `quarry:"create"`, and the fields of keyColumns, the key columns a
// client names when it creates a row, whatever their tags. Each path is
// the one GeneratePatchSchema or GenerateServerPatchSchema generates for
// its field.
func GenerateCreateSchema[T any](g *core.SchemaGenerator, keyColumns ...string) (*PatchSchema, error) {
	createSchema, err := GenerateCreateSchemaFor(g, reflect.TypeFor[T](), keyColumns...)
	return createSchema, err
}

// GenerateCreateSchemaFor is GenerateCreateSchema of t, as
// GeneratePatchSchemaFor is GeneratePatchSchema.
func GenerateCreateSchemaFor(g *core.SchemaGenerator, t reflect.Type, keyColumns ...string) (*PatchSchema, error) {
	keys := make(map[string]bool, len(keyColumns))
	for _, column := range keyColumns {
		keys[column] = true
	}
	createSchema, err := generatePatchSchema(g, structOf(t), schemaFields{create: true, keys: keys})
	return createSchema, err
}

// structOf is t, or the struct a pointer t points to.
func structOf(t reflect.Type) reflect.Type {
	kind := t.Kind()
	if kind == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// schemaFields picks the fields a generated schema holds beside the
// `quarry:"patch"` ones: those tagged create, those tagged server, and
// those whose column keys names.
type schemaFields struct {
	create, server bool
	keys           map[string]bool
}

// holds reports whether the schema holds field.
func (s schemaFields) holds(g *core.SchemaGenerator, field *core.Field) (bool, error) {
	caps := field.Tags().Quarry
	switch {
	case caps.Patch, s.create && caps.Create, s.server && caps.Server:
		return true, nil
	case len(s.keys) == 0:
		return false, nil
	}
	column, ok, err := g.FieldColumn(field)
	if err != nil {
		err = fmt.Errorf("field %s: %w", field.Label(), err)
		return false, err
	}
	held := ok && s.keys[column]
	return held, nil
}

// serverFieldName returns the patch path name of a server field: its
// external name, or its column when the field-name tag hides it. ok is false
// for a field that is not a server field.
func serverFieldName(g *core.SchemaGenerator, field *core.Field) (name string, ok bool) {
	tags := field.Tags()
	if !tags.Quarry.Server {
		return "", false
	}
	external := field.External()
	if external != "" {
		name = field.External()
		return name, true
	}
	col, ok, err := g.FieldColumn(field)
	ok = ok && err == nil
	return col, ok
}

func generatePatchSchema(g *core.SchemaGenerator, t reflect.Type, fields schemaFields) (*PatchSchema, error) {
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
	paths := make(map[string]*PathSchema)
	for field := range walk.Fields() {
		// Every field's, held or not: a rule tag a schema would leave
		// unread is refused rather than ignored.
		err = checkRuleTags(g, field)
		if err != nil {
			return nil, err
		}
		held, err := fields.holds(g, field)
		if err != nil {
			return nil, err
		}
		if !held {
			continue
		}
		err = checkWrittenField(field)
		if err != nil {
			return nil, err
		}
		name := fields.pathName(g, field)
		if name == "" {
			continue
		}
		schema, err := fields.path(g, walk, name, field)
		if err != nil {
			err = fmt.Errorf("field %s: %w", field.Label(), err)
			return nil, err
		}
		path := core.FormatPointer(name)
		_, duplicate := paths[path]
		if duplicate {
			err = fmt.Errorf("field %s: duplicate patch path %q", field.Label(), path)
			return nil, err
		}
		paths[path] = schema
	}

	patchSchema, err := NewPatchSchema(tableName, paths)
	return patchSchema, err
}

// checkRuleTags refuses a field whose rule tags, its document's members'
// among them, do not apply to it.
func checkRuleTags(g *core.SchemaGenerator, field *core.Field) error {
	err := field.CheckMemberRules()
	if err == nil {
		err = g.CheckDocument(field)
	}
	if err != nil {
		err = fmt.Errorf("field %s: %w", field.Label(), err)
		return err
	}
	return nil
}

// checkWrittenField refuses a field no request could write: its path would be
// offered and then fail every write. A value decodes into the field's type
// and is stored as that type encodes, so a member encoding/json cannot
// decode, or writes without its own method, fails it too, and so do the
// rules its document's members declare (rulesOf), which every write of the
// field reads.
func checkWrittenField(field *core.Field) error {
	err := field.CheckWritable()
	if err != nil {
		return err
	}
	err = jsonkeys.CheckDecodable(field.Type())
	if err == nil {
		err = jsonkeys.CheckEncodable(field.Type())
	}
	tags := field.Tags()
	if err == nil && tags.Relation == "" {
		_, err = rulesOf(field.Type())
	}
	if err != nil {
		err = fmt.Errorf("field %s: %w", field.Label(), err)
		return err
	}
	return nil
}

// pathName is the name field's path has: its external name, a server field's
// (serverFieldName) or its relation's. It is "" for a field with none, which
// has no path.
func (s schemaFields) pathName(g *core.SchemaGenerator, field *core.Field) string {
	name := field.External()
	tags := field.Tags()
	if s.server && tags.Quarry.Server {
		name, _ = serverFieldName(g, field)
	}
	if name == "" {
		name = field.RelationName()
	}
	return name
}

// path is the path name of field, one of walk: what a patch may do to it, and
// what the values it writes are held to.
func (s schemaFields) path(g *core.SchemaGenerator, walk *core.StructFields, name string, field *core.Field) (*PathSchema, error) {
	tags := field.Tags()
	info, err := g.FieldType(field)
	if err != nil {
		return nil, err
	}
	operations, err := fieldOperations(g, field, info.Type)
	if err != nil {
		return nil, err
	}
	column, err := g.ColumnName(name, tags.Column)
	if err != nil {
		return nil, err
	}
	validators, err := fieldValidators(field, info)
	if err != nil {
		return nil, err
	}
	schema := &PathSchema{
		AllowedOps: operations,
		DataType:   info.Type,
		SQLType:    info.SQLType,
		GoType:     field.Type(),
		Wire:       field.Wire(),
		SQLColumn:  column,
		Validators: validators,
		EnumValues: field.Enum(),
		Bounds:     field.Bounds(),
		Required:   field.MemberRules().Required,
	}
	if tags.Relation != "" {
		relation, err := g.RelationTag(walk, field)
		if err != nil {
			return nil, err
		}
		related, err := relationPath(g, field, relation, schema)
		return related, err
	}
	if s.keys[column] {
		schema.Required |= core.WriteCreate
	}
	return schema, nil
}

// relationPath is schema, field's path, as the path of relation: it takes the
// verbs that change a relation's membership and no column, so that
// ComposePatch splits it into RelationOps instead of assigning one. A target
// key of several columns has its membership's path, whose keys are arrays of
// a value per column, as a declared relation's.
func relationPath(g *core.SchemaGenerator, field *core.Field, relation *core.RelationSchema, schema *PathSchema) (*PathSchema, error) {
	if len(relation.TargetColumns) != 1 {
		membership, err := tagMembership(g, field, relation)
		if err != nil {
			return nil, err
		}
		membership.Required = schema.Required
		return membership, nil
	}
	err := checkRelationKeyType(field.Type())
	if err != nil {
		return nil, err
	}
	schema.AllowedOps = relationPatchOps()
	schema.Relation = relation
	schema.SQLColumn = ""
	return schema, nil
}

// fieldOperations are the operations a field of dataType takes: those its
// patch_ops tag names, or those of its type's defaults that apply to it.
func fieldOperations(g *core.SchemaGenerator, field *core.Field, dataType core.FieldType) ([]PatchOp, error) {
	t := field.Type()
	nullable := acceptsNull(t, field.Bounds())
	tags := field.Tags()
	if tags.PatchOps != "" {
		tagged, err := taggedOperations(field, nullable)
		return tagged, err
	}
	operations, configured, err := defaultOpsFor(g, dataType)
	if err != nil {
		return nil, err
	}
	if isFixedArray(t) {
		// A fixed-size array cannot grow.
		operations = withoutOp(operations, PatchOpArrayAppend)
	}
	switch {
	case !nullable:
		// Only advertise what applies: removing a non-nullable field has no
		// representation on any backend.
		operations = withoutOp(operations, PatchOpRemove)
	case !configured && len(operations) > 0 && !slices.Contains(operations, PatchOpRemove):
		// A nullable scalar can be cleared: a merge-patch null or a remove
		// sets it to NULL.
		operations = append(operations, PatchOpRemove)
	}
	return operations, nil
}

// withoutOp is operations, which it changes, without op.
func withoutOp(operations []PatchOp, op PatchOp) []PatchOp {
	kept := slices.DeleteFunc(operations, func(o PatchOp) bool {
		dropped := o == op
		return dropped
	})
	return kept
}

// taggedOperations are the operations field's patch_ops tag names, each one
// that applies to it.
func taggedOperations(field *core.Field, nullable bool) ([]PatchOp, error) {
	tags := field.Tags()
	t := field.Type()
	bounds := field.Bounds()
	var operations []PatchOp
	for name := range strings.SplitSeq(tags.PatchOps, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		op := PatchOp(name)
		if !IsValidOp(op) {
			err := fmt.Errorf("unknown patch operation %q", name)
			return nil, err
		}
		if op == PatchOpRemove && !nullable && tags.Relation == "" {
			if mustHoldElement(t, bounds) {
				err := fmt.Errorf("patch operation remove empties the array, which minitems %d refuses", *bounds.MinItems)
				return nil, err
			}
			err := fmt.Errorf("%w (core.IsNullableType: a pointer, slice, map or interface, or a type whose zero value writes NULL and scans NULL back, such as sql.NullString), got %s", ErrRemoveNeedsNull, gowalker.TypeText(t))
			return nil, err
		}
		if op == PatchOpArrayAppend && isFixedArray(t) {
			err := fmt.Errorf("array_append cannot grow a fixed-size array (%s)", gowalker.TypeText(t))
			return nil, err
		}
		operations = append(operations, op)
	}
	return operations, nil
}

// fieldValidators are the checks field's enum and bounds make of a value of
// it, whose type is info. It refuses bounds that do not apply to the field.
func fieldValidators(field *core.Field, info core.TypeInfo) ([]Validator, error) {
	var validators []Validator
	enum := field.Enum()
	if len(enum) > 0 {
		validators = append(validators, enumValidator(enum))
	}
	bounds := field.Bounds()
	if bounds.IsZero() {
		return validators, nil
	}
	tags := field.Tags()
	if tags.Relation != "" {
		err := errors.New("minlen, maxlen, min, max, numeric, minitems and maxitems do not apply to a relation")
		return nil, err
	}
	err := bounds.Check(info, columnType(field.Type()))
	if err != nil {
		return nil, err
	}
	if bounds.BoundsValues() {
		validators = append(validators, boundsValidator(bounds, info))
	}
	return validators, nil
}

// defaultOpsFor returns a fresh copy of the default operations for a field
// type: GeneratorOptions.DefaultPatchOps when it names the type (configured),
// otherwise the package defaults. Every schema owns its slice — sharing the
// package-level slice let configuring one resource rewrite another's allowed
// operations, and race with its requests.
func defaultOpsFor(g *core.SchemaGenerator, ft core.FieldType) (ops []PatchOp, configured bool, err error) {
	names, ok := g.DefaultPatchOps(ft)
	if ok {
		ops := make([]PatchOp, 0, len(names))
		for _, name := range names {
			op := PatchOp(strings.TrimSpace(name))
			if !IsValidOp(op) {
				err = fmt.Errorf("DefaultPatchOps[%s]: unknown patch operation %q", ft, name)
				return nil, true, err
			}
			ops = append(ops, op)
		}
		return ops, true, nil
	}
	patchOps := slices.Clone(defaultPatchOps[ft])
	return patchOps, false, nil
}

// isFixedArray reports a Go array type (pointers followed): a value of
// exactly its length, never more.
func isFixedArray(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	ok := t.Kind() == reflect.Array
	return ok
}

// defaultPatchOps maps FieldType to standard patch operators. It is
// unexported so no caller can change another's defaults; DefaultPatchOps
// returns a copy.
//
// FieldTypeArray includes PatchOpArrayAppend so
// every array-shaped field gets atomic single-statement append for
// free. Concrete fields can override via a `patch_ops:"…"` struct
// tag if they need to lock down to a narrower verb set.
var defaultPatchOps = map[core.FieldType][]PatchOp{
	core.FieldTypeString:    {PatchOpReplace},
	core.FieldTypeInt:       {PatchOpReplace},
	core.FieldTypeFloat:     {PatchOpReplace},
	core.FieldTypeDecimal:   {PatchOpReplace},
	core.FieldTypeBool:      {PatchOpReplace},
	core.FieldTypeTimestamp: {PatchOpReplace},
	core.FieldTypeDate:      {PatchOpReplace},
	core.FieldTypeTime:      {PatchOpReplace},
	core.FieldTypeInterval:  {PatchOpReplace},
	core.FieldTypeInet:      {PatchOpReplace},
	core.FieldTypeCIDR:      {PatchOpReplace},
	core.FieldTypeMACAddr:   {PatchOpReplace},
	core.FieldTypeUUID:      {PatchOpReplace},
	core.FieldTypeBytes:     {PatchOpReplace},
	core.FieldTypeJSON:      {PatchOpReplace, PatchOpAdd, PatchOpRemove},
	core.FieldTypeArray:     {PatchOpReplace, PatchOpAdd, PatchOpRemove, PatchOpArrayAppend},
	core.FieldTypeObject:    {PatchOpReplace, PatchOpAdd, PatchOpRemove},
}

// DefaultPatchOps returns a defensive copy of the package's default
// FieldType -> patch-ops map. Callers can mutate the returned map without
// affecting the package-level defaults or other callers.
func DefaultPatchOps() map[core.FieldType][]PatchOp {
	out := make(map[core.FieldType][]PatchOp, len(defaultPatchOps))
	for k, v := range defaultPatchOps {
		ops := make([]PatchOp, len(v))
		copy(ops, v)
		out[k] = ops
	}
	return out
}

// relationPatchOps returns the allowed-ops subset for a relation-patch
// path: replace / add / remove. JSON Patch's move / copy / test have no
// translation to setting, extending or shrinking a membership, so the parser
// refuses them on a generated relation path (E2064); ComposePatch refuses
// one a hand-built schema allows (E2117).
func relationPatchOps() []PatchOp {
	patchOps := []PatchOp{PatchOpReplace, PatchOpAdd, PatchOpRemove}
	return patchOps
}

// RelationKey is a target key column as a membership's keys hold it: the
// column's Go type, and the form its values travel in, core.WireString for
// one tagged json:",string", whose values are JSON strings ("5"), as
// responses write them.
type RelationKey struct {
	Type reflect.Type
	Wire core.Wire
}

// RelationPath is the patch path of a relation's membership: replace, add
// and remove of target keys, routed to RelationOps. key are the target key's
// columns in key order. A one-column key's keys are values of its type, so
// the path's value is a slice of them; a longer key's keys are JSON arrays
// of a value per column, normalized to core.Key values. A key is never
// null, so no column's type may be nullable.
func RelationPath(rel *core.RelationSchema, key ...RelationKey) (*PathSchema, error) {
	if len(key) == 0 {
		err := errors.New("a relation's membership names its target key's columns")
		return nil, err
	}
	if len(key) == 1 {
		goType := reflect.SliceOf(key[0].Type)
		err := checkRelationKeyType(goType)
		if err != nil {
			return nil, err
		}
		schema := &PathSchema{AllowedOps: relationPatchOps(), DataType: core.TypeOf(goType).Type, GoType: goType, Wire: key[0].Wire, Relation: rel}
		return schema, nil
	}
	for _, k := range key {
		err := checkRelationKeyType(reflect.SliceOf(k.Type))
		if err != nil {
			return nil, err
		}
	}
	schema := &PathSchema{AllowedOps: relationPatchOps(), DataType: core.FieldTypeArray, Relation: rel, RelationKey: slices.Clone(key)}
	return schema, nil
}

// tagMembership is the membership path of a tagged relation whose target
// key has several columns (RelationPath), each column's keys typed, and
// travelling, as the field of the element struct holding it
// (core.SchemaGenerator.RelationTargetFields).
func tagMembership(g *core.SchemaGenerator, field *core.Field, rel *core.RelationSchema) (*PathSchema, error) {
	targets, err := g.RelationTargetFields(field, rel)
	if err != nil {
		return nil, err
	}
	keys := make([]RelationKey, len(targets))
	for i, target := range targets {
		keys[i] = RelationKey{Type: target.Type(), Wire: target.Wire()}
	}
	membership, err := RelationPath(rel, keys...)
	return membership, err
}

// checkRelationKeyType refuses a membership type that is not a slice of
// keys that cannot be null.
func checkRelationKeyType(t reflect.Type) error {
	kind := t.Kind()
	if kind != reflect.Slice {
		err := fmt.Errorf("a relation's membership is a slice of keys, not %s", gowalker.TypeText(t))
		return err
	}
	elem := t.Elem()
	if core.IsNullableType(elem) {
		err := fmt.Errorf("a relation's keys are never null, and %s's element %s can hold null; declare a key type without one", gowalker.TypeText(t), gowalker.TypeText(t.Elem()))
		return err
	}
	return nil
}
