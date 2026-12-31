package quarryopenapi

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// The components a document holds once, whatever its resources.
const (
	componentProblem        = "Problem"
	componentCode           = "Code"
	componentFailure        = "Failure"
	componentPageInfo       = "PageInfo"
	componentFacetBucket    = "FacetBucket"
	componentRowGroups      = "RowGroups"
	componentCreateIndexes  = "CreateIndexes"
	componentSchemaDocument = "SchemaDocument"
	componentSchemaList     = "SchemaList"
)

// The suffixes of a resource's components after its name: the read shape
// is the name alone.
const (
	suffixRow         = "Row"
	suffixPage        = "Page"
	suffixFilter      = "Filter"
	suffixListBody    = "ListBody"
	suffixCreate      = "Create"
	suffixCreateBatch = "CreateBatch"
	suffixReplace     = "Replace"
	suffixMergePatch  = "MergePatch"
	suffixJSONPatch   = "JSONPatch"
	suffixCreated     = "Created"
	suffixUpdated     = "Updated"
	suffixDeleted     = "Deleted"
	// The answers of a batch hold its failed keys, and leave the rows out
	// under Prefer: return=minimal.
	suffixUpdatedBatch = "UpdatedBatch"
	suffixDeletedBatch = "DeletedBatch"
)

// resourceSuffixes are every suffix a resource's components take.
var resourceSuffixes = []string{ //nolint:gochecknoglobals // read-only
	"", suffixRow, suffixPage, suffixFilter, suffixListBody, suffixCreate, suffixCreateBatch, suffixReplace,
	suffixMergePatch, suffixJSONPatch, suffixCreated, suffixUpdated, suffixDeleted, suffixUpdatedBatch, suffixDeletedBatch,
}

// sharedComponents are the components every document holds.
var sharedComponents = []string{ //nolint:gochecknoglobals // read-only
	componentProblem, componentCode, componentFailure, componentPageInfo, componentFacetBucket,
	componentRowGroups, componentCreateIndexes, componentSchemaDocument, componentSchemaList,
}

// The members of quarry's answers (client.CreateAnswer, PatchAnswer,
// DeleteAnswer, client.Failure, client.Error, filter.Page, quarry.Row).
const (
	memberItems         = "items"
	memberPageInfo      = "page_info"
	memberRelations     = "_relations"
	memberTruncated     = "_truncated"
	memberPathRelations = "_path_relations"
	memberPathTruncated = "_path_truncated"
	memberExpanded      = "_expanded"
	memberFacets        = "facets"
	memberGroups        = "groups"
	memberCreated       = "created"
	memberUpdated       = "updated"
	memberExisting      = "existing"
	memberIndexes       = "indexes"
	memberDeleted       = "deleted"
	memberFailed        = "failed"
)

// extensionQuarry is the extension a resource's read shape carries: what
// OpenAPI has no keyword for (quarryExtension).
const extensionQuarry = "x-quarry"

// quarryExtension is what the native schema document states of a resource
// that no OpenAPI keyword does. The native document, at Schema, stays the
// richer source.
type quarryExtension struct {
	Resource string `json:"resource"`
	// Schema is the path the schema routes serve the resource's native
	// document at, when the document describes them.
	Schema string `json:"schema,omitempty"`
	// Key are the key's columns, in the order an item path names them.
	Key       []string `json:"key,omitempty"`
	Facetable []string `json:"facetable,omitempty"`
	Groupable []string `json:"groupable,omitempty"`
	// Aggregates are each aggregatable field's functions.
	Aggregates map[string][]string          `json:"aggregates,omitempty"`
	Searchable []string                     `json:"searchable,omitempty"`
	Relations  map[string]relationExtension `json:"relations,omitempty"`
}

// relationExtension is one relation of a resource.
type relationExtension struct {
	Kind string `json:"kind"`
	// Target is the related resource; empty for a relation that pairs keys
	// alone.
	Target      string `json:"target,omitempty"`
	Includable  bool   `json:"includable,omitempty"`
	Expandable  bool   `json:"expandable,omitempty"`
	ExpandLimit int    `json:"expand_limit,omitempty"`
}

// addShared adds the components every document holds.
func (b *builder) addShared() error {
	codes := quarryerr.Codes()
	enum := make([]any, len(codes))
	var listed strings.Builder
	for i, code := range codes {
		enum[i] = code.String()
		fmt.Fprintf(&listed, "\n- %s: %s", code.String(), code.ErrorMessage())
	}
	code := &Schema{Type: Types{"string"}, Enum: enum, Description: "The codes quarry answers:" + listed.String()}

	problem := &Schema{
		Type:        Types{"object"},
		Description: "A refused request: its code, a message for people, and where in the request the problem is.",
		Required:    []string{"code", "message"},
		Properties: map[string]*Schema{
			"code":    {Type: Types{"string"}, Pattern: problemCodes.String(), Description: "What went wrong: one of Code's for quarry's own refusals, or the application's own code."},
			"message": {Type: Types{"string"}},
			"path":    {Type: Types{"string"}, Description: "The member, field or JSON Pointer the problem is at."},
			"index":   {Type: Types{"integer"}, Minimum: number("0"), Description: "The patch operation or batch row the problem is at."},
			"details": {Type: Types{"object"}},
		},
		AdditionalProperties: Boolean(false),
	}
	failure := &Schema{
		Type:        Types{"object"},
		Description: "A key of a batch that matched no row the scope reaches.",
		Required:    []string{"id", "code", "message"},
		Properties: map[string]*Schema{
			"id":      {Type: Types{"string"}},
			"code":    {Type: Types{"string"}},
			"message": {Type: Types{"string"}},
		},
		AdditionalProperties: Boolean(false),
	}
	count := &Schema{Type: Types{"integer"}, Format: "int64", Minimum: number("0")}
	pageInfo := &Schema{
		Type:     Types{"object"},
		Required: []string{"has_next_page", "has_prev_page"},
		Properties: map[string]*Schema{
			"has_next_page":         {Type: Types{"boolean"}},
			"has_prev_page":         {Type: Types{"boolean"}},
			"start_cursor":          {Type: Types{"string"}, Description: "The cursor of the page before, for a cursor parameter."},
			"end_cursor":            {Type: Types{"string"}, Description: "The cursor of the page after, for a cursor parameter."},
			"total_count":           {Type: Types{"integer"}, Format: "int64", Minimum: number("0"), Description: "The rows the list matches, under include_total."},
			"total_count_estimated": {Type: Types{"boolean"}, Description: "Present, true, when total_count is an estimate."},
			"total_count_at_least":  {Type: Types{"boolean"}, Description: "Present, true, when the resource's bound on a count (list.totals_up_to) stopped total_count: the list matches total_count rows or more."},
		},
		AdditionalProperties: Boolean(false),
	}
	bucket := &Schema{
		Type:                 Types{"object"},
		Required:             []string{"key", "count"},
		Properties:           map[string]*Schema{"key": {Type: Types{"string"}}, "count": count},
		AdditionalProperties: Boolean(false),
	}
	// A key or a value is canonical text, null where there is none.
	texts := &Schema{Type: Types{"object"}, AdditionalProperties: &Schema{Type: Types{"string", "null"}}}
	group := &Schema{
		Type:                 Types{"object"},
		Required:             []string{"key", "count"},
		Properties:           map[string]*Schema{"key": texts, "count": count, "values": texts},
		AdditionalProperties: Boolean(false),
	}
	rowGroups := &Schema{
		Type:        Types{"object"},
		Description: "The matched rows' groups and aggregates; truncated reports more groups than items.",
		Required:    []string{memberItems, "truncated"},
		Properties: map[string]*Schema{
			memberItems: {Type: Types{"array"}, Items: group},
			"truncated": {Type: Types{"boolean"}},
		},
		AdditionalProperties: Boolean(false),
	}
	positions := &Schema{Type: Types{"array"}, Items: &Schema{Type: Types{"integer"}, Minimum: number("0")}}
	indexes := &Schema{
		Type:                 Types{"object"},
		Description:          "The position in the create's body of each row the create made, merged into or left.",
		Required:             []string{memberCreated, memberUpdated, memberExisting},
		Properties:           map[string]*Schema{memberCreated: positions, memberUpdated: positions, memberExisting: positions},
		AdditionalProperties: Boolean(false),
	}
	documents := newShapes(false, documentComponent, b.component)
	document, err := documents.of(reflect.TypeFor[client.Schema](), false)
	if err != nil {
		return err
	}
	document.Description = "A resource's native schema document: its filter, sort, search, patch, create and replace grammars and bounds."
	list := &Schema{
		Type:       Types{"object"},
		Required:   []string{"schemas"},
		Properties: map[string]*Schema{"schemas": {Type: Types{"array"}, Items: RefTo(componentSchemaDocument)}},
	}
	for name, schema := range map[string]*Schema{
		componentCode: code, componentProblem: problem, componentFailure: failure, componentPageInfo: pageInfo,
		componentFacetBucket: bucket, componentRowGroups: rowGroups, componentCreateIndexes: indexes, componentSchemaDocument: document, componentSchemaList: list,
	} {
		_, err = b.component(name, schema)
		if err != nil {
			return err
		}
	}
	return nil
}

// documentComponent is the component a struct type the schema document
// holds is described as, once however many places hold it: its name in
// package client below SchemaDocument (client.ValueSchema is
// SchemaDocument.ValueSchema), which no resource's component takes. False
// for the document itself, which is SchemaDocument, and for any other type.
func documentComponent(t reflect.Type) (string, bool, error) {
	document := reflect.TypeFor[client.Schema]()
	held := t.PkgPath() == document.PkgPath() && t != document
	if !held {
		return "", false, nil
	}
	name := componentSchemaDocument + "." + t.Name()
	return name, true, nil
}

// readShape is the reference to r's read shape, its component added on
// first use: a row as an answer writes it, from r's row type, or any
// object for a relation's target no part mounts.
func (b *builder) readShape(r *resource) (*Schema, error) {
	ref := RefTo(r.name)
	if b.doc.Components.Schemas[r.name] != nil {
		return ref, nil
	}
	shape := &Schema{Type: Types{"object"}}
	if r.row != nil {
		row, err := b.answers.row(r.row)
		if err != nil {
			return nil, err
		}
		shape = row
	}
	shape.Description = fmt.Sprintf("A row of %s as an answer writes it. Every member is optional: a field mask leaves members out.", r.table)
	shape.Extensions = map[string]any{extensionQuarry: b.extension(r)}
	_, err := b.component(r.name, shape)
	if err != nil {
		return nil, err
	}
	return ref, nil
}

// extension is r's x-quarry extension.
func (b *builder) extension(r *resource) quarryExtension {
	ext := quarryExtension{Resource: r.table, Key: r.doc.Key}
	if b.schemaRoutes {
		ext.Schema = joinPath(b.schemasPath, "schemas/"+r.table)
	}
	if r.doc.Search != nil && r.doc.Search.Enabled {
		ext.Searchable = r.doc.Search.Fields
	}
	for _, name := range r.filterFields() {
		field := r.doc.Filter.Fields[name]
		if field.Facetable {
			ext.Facetable = append(ext.Facetable, name)
		}
		if field.Groupable {
			ext.Groupable = append(ext.Groupable, name)
		}
		if len(field.Aggregates) > 0 {
			if ext.Aggregates == nil {
				ext.Aggregates = make(map[string][]string)
			}
			ext.Aggregates[name] = field.Aggregates
		}
		if field.Relation == nil {
			continue
		}
		if ext.Relations == nil {
			ext.Relations = make(map[string]relationExtension)
		}
		ext.Relations[name] = relationExtension{
			Kind: field.Relation.Kind, Target: field.Relation.Target,
			Includable: field.Includable, Expandable: field.Expandable, ExpandLimit: field.ExpandLimit,
		}
	}
	return ext
}

// filterFields are r's filter fields' names, in order.
func (r *resource) filterFields() []string {
	if r.doc.Filter == nil {
		return nil
	}
	names := slices.Sorted(maps.Keys(r.doc.Filter.Fields))
	return names
}

// relations are r's relation fields a list or a get may include or
// expand, in order: include names those includable or expandable, expand
// those expandable.
func (r *resource) relations(expandable bool) []string {
	var names []string
	for _, name := range r.filterFields() {
		field := r.doc.Filter.Fields[name]
		if field.Relation == nil {
			continue
		}
		takes := field.Expandable || !expandable && field.Includable
		if takes {
			names = append(names, name)
		}
	}
	return names
}

// paths are the paths of two relations or more r's lists and gets expand,
// in order.
func (r *resource) paths() []string {
	if r.doc.List == nil {
		return nil
	}
	paths := slices.Sorted(maps.Keys(r.doc.List.ExpandPaths))
	return paths
}

// expandable are the names expand takes of r: its expandable relations,
// then its paths.
func (r *resource) expandable() []string {
	names := slices.Concat(r.relations(true), r.paths())
	return names
}

// targetOf is the resource the relation or path name of r's expansions
// reaches.
func (r *resource) targetOf(name string) string {
	field, ok := r.doc.Filter.Fields[name]
	if ok {
		return field.Relation.Target
	}
	target := r.doc.List.ExpandPaths[name].Target
	return target
}

// open reports that a view of r may declare fields r's document does not
// (exchange.RegisterResourceViews): the names a request may give are then
// not all known.
func (b *builder) open(r *resource) bool {
	open := b.reg.HasViews(r.table)
	return open
}

// names is a map's object schema: the members names, each holding value,
// and others only when open.
func names(members []string, value func(name string) (*Schema, error), open bool) (*Schema, error) {
	object := &Schema{Type: Types{"object"}, Properties: make(map[string]*Schema, len(members)), AdditionalProperties: Boolean(open)}
	for _, name := range members {
		member, err := value(name)
		if err != nil {
			return nil, err
		}
		object.Properties[name] = member
	}
	return object, nil
}

// texts is an array of strings.
func texts() *Schema {
	array := &Schema{Type: Types{"array"}, Items: &Schema{Type: Types{"string"}}}
	return array
}

// relatedMembers are the members a page (owners) or a row (!owners)
// carries beside its items for what the request includes and expands:
// _relations, each relation's keys, by owner on a page; _truncated, the
// relations, or each relation's owners, cut at the per-owner cap; and
// _expanded, each expanded relation's rows by key. A path's keys are by
// owner, the rows the shorter path expands: on a page beside the relations',
// on a row in _path_relations and _path_truncated.
func (b *builder) relatedMembers(r *resource, owners bool) (map[string]*Schema, error) {
	open := b.open(r)
	byOwner := func(string) (*Schema, error) {
		owned := &Schema{Type: Types{"object"}, AdditionalProperties: texts()}
		return owned, nil
	}
	ownerTexts := func(string) (*Schema, error) {
		owned := texts()
		return owned, nil
	}
	rows := func(name string) (*Schema, error) {
		targetResource, err := b.resource(r.targetOf(name))
		if err != nil {
			return nil, err
		}
		shape, err := b.readShape(targetResource)
		if err != nil {
			return nil, err
		}
		byKey := &Schema{Type: Types{"object"}, AdditionalProperties: shape}
		return byKey, nil
	}
	expanded, err := names(r.expandable(), rows, open)
	if err != nil {
		return nil, err
	}
	members := map[string]*Schema{memberExpanded: expanded}
	if owners {
		keyed := slices.Concat(r.relations(false), r.paths())
		members[memberRelations], err = names(keyed, byOwner, open)
		if err != nil {
			return nil, err
		}
		members[memberTruncated], err = names(keyed, ownerTexts, open)
		return members, err
	}
	members[memberRelations], err = names(r.relations(false), ownerTexts, open)
	if err != nil {
		return nil, err
	}
	named := make([]any, 0)
	for _, name := range r.relations(false) {
		named = append(named, name)
	}
	element := &Schema{Type: Types{"string"}}
	if !open {
		element.Enum = named
	}
	members[memberTruncated] = &Schema{Type: Types{"array"}, Items: element}
	paths := r.paths()
	if len(paths) == 0 {
		return members, nil
	}
	members[memberPathRelations], err = names(paths, byOwner, open)
	if err != nil {
		return nil, err
	}
	members[memberPathTruncated], err = names(paths, ownerTexts, open)
	return members, err
}

// rowSchema is a get's answer: r's read shape, with the related keys and
// rows the request includes and expands.
func (b *builder) rowSchema(r *resource) (*Schema, error) {
	ref, err := b.readShape(r)
	if err != nil {
		return nil, err
	}
	members, err := b.relatedMembers(r, false)
	if err != nil {
		return nil, err
	}
	row := &Schema{
		Description: fmt.Sprintf("A row of %s, with the related keys and rows the request includes and expands.", r.table),
		AllOf:       []*Schema{ref},
		Type:        Types{"object"},
		Properties:  members,
	}
	named, err := b.component(r.name+suffixRow, row)
	return named, err
}

// pageSchema is a list's answer: a page of r's rows (filter.Page).
func (b *builder) pageSchema(r *resource) (*Schema, error) {
	ref, err := b.readShape(r)
	if err != nil {
		return nil, err
	}
	members, err := b.relatedMembers(r, true)
	if err != nil {
		return nil, err
	}
	members[memberItems] = &Schema{Type: Types{"array"}, Items: ref}
	members[memberPageInfo] = RefTo(componentPageInfo)
	if slices.Contains(r.doc.Operations, string(quarry.OperationFacets)) {
		buckets := func(string) (*Schema, error) {
			array := &Schema{Type: Types{"array"}, Items: RefTo(componentFacetBucket)}
			return array, nil
		}
		members[memberFacets], err = names(r.facetable(), buckets, b.open(r))
		if err != nil {
			return nil, err
		}
	}
	groupable, aggregates := r.groupable(), r.aggregates()
	if len(groupable) > 0 || len(aggregates) > 0 {
		members[memberGroups] = RefTo(componentRowGroups)
	}
	page := &Schema{
		Description:          fmt.Sprintf("A page of %s: its rows, the cursors either side, and what the request includes, expands, facets and groups.", r.table),
		Type:                 Types{"object"},
		Required:             []string{memberItems, memberPageInfo},
		Properties:           members,
		AdditionalProperties: Boolean(false),
	}
	named, err := b.component(r.name+suffixPage, page)
	return named, err
}

// answerSchema is a write's answer, an object of rows under members, of
// which it always holds required (client.CreateAnswer, PatchAnswer,
// DeleteAnswer), with extra's members beside them.
func (b *builder) answerSchema(r *resource, suffix, description string, rows, required []string, extra map[string]*Schema) (*Schema, error) {
	ref, err := b.readShape(r)
	if err != nil {
		return nil, err
	}
	properties := make(map[string]*Schema, len(rows)+len(extra))
	for _, member := range rows {
		properties[member] = &Schema{Type: Types{"array"}, Items: ref}
	}
	maps.Copy(properties, extra)
	answer := &Schema{
		Description:          description,
		Type:                 Types{"object"},
		Required:             required,
		Properties:           properties,
		AdditionalProperties: Boolean(false),
	}
	if extra[memberFailed] != nil {
		// A minimal batch with no failures is a bodyless 204. A full
		// answer may carry both the rows and the failed keys.
		one := 1
		answer.AnyOf = []*Schema{
			{Required: rows},
			{Required: []string{memberFailed}, Properties: map[string]*Schema{
				memberFailed: {MinItems: &one},
			}},
		}
	}
	named, err := b.component(r.name+suffix, answer)
	return named, err
}

// member is the schema of a body member's value, as the document states
// it; a document member of a row type b knows is described by its Go type,
// and the rules the body's write holds its members to are stated on it
// (withMemberRules). types are the write's.
func (b *builder) member(r *resource, name string, v client.ValueSchema, types *shapes) (*Schema, error) {
	val := bodyValue(v)
	document := val.dataType == core.FieldTypeObject || val.dataType == core.FieldTypeJSON
	if document {
		shape, err := r.memberShape(types, name)
		if err != nil {
			return nil, err
		}
		val.object = shape
	}
	schema := val.schema()
	schema = b.withMemberRules(schema, v)
	return schema, nil
}

// withMemberRules is s, the schema of a value v describes, with the rules v
// states of the members below it, as the schema document states them for
// the body's write: each member's constraints and default, and each it
// requires among its object's required, at any depth, through a list's
// items and a map's values. A member s does not describe, where no Go type
// is known, is described by the document alone. s is the caller's own:
// shapes builds each schema anew. Where s refers to a component, the
// component states them, once: a type's rules are those of its tags
// wherever a write holds it.
func (b *builder) withMemberRules(s *Schema, v client.ValueSchema) *Schema {
	component, referred := componentOf(s)
	if referred {
		ruled := len(v.Members) > 0 || v.Element != nil || v.Values != nil
		if ruled && !b.ruled[component] {
			b.ruled[component] = true
			b.withMemberRules(b.doc.Components.Schemas[component], v)
		}
		return s
	}
	if len(v.Members) > 0 && s.Properties == nil {
		s.Properties = make(map[string]*Schema, len(v.Members))
	}
	for _, name := range slices.Sorted(maps.Keys(v.Members)) {
		member := v.Members[name]
		s.Properties[name] = b.memberWithRules(s.Properties[name], member)
		if member.Required && !slices.Contains(s.Required, name) {
			s.Required = append(s.Required, name)
		}
	}
	if v.Element != nil {
		s.Items = b.withMemberRules(orStated(s.Items, *v.Element), *v.Element)
	}
	if v.Values != nil {
		s.AdditionalProperties = b.withMemberRules(orStated(s.AdditionalProperties, *v.Values), *v.Values)
	}
	return s
}

// memberWithRules is the schema of document member m, whose Go type
// describes it as shape (nil where none is known), with m's rules: a
// document keeps its shape, its element counts and the rules below it
// stated on it, and any other value is the one the document states, its
// enum and bounds included. Its default is m's.
func (b *builder) memberWithRules(shape *Schema, m client.BodyFieldSchema) *Schema {
	val := bodyValue(m.ValueSchema)
	document := val.dataType == core.FieldTypeObject || val.dataType == core.FieldTypeJSON
	var s *Schema
	switch {
	case document && shape != nil:
		s = val.counted(shape)
	default:
		val.object = shape
		s = val.schema()
	}
	s = b.withMemberRules(s, m.ValueSchema)
	if len(m.Default) > 0 {
		s.Default = m.Default
	}
	return s
}

// orStated is s, or where there is none the schema of a value v describes.
func orStated(s *Schema, v client.ValueSchema) *Schema {
	if s != nil && s.boolean == nil {
		return s
	}
	stated := bodyValue(v).schema()
	return stated
}

// componentOf is the component s refers to, or does where it is not null
// (nullable); false for a schema of its own.
func componentOf(s *Schema) (string, bool) {
	value := withoutNull(s)
	name, refers := strings.CutPrefix(value.Ref, componentRef(""))
	return name, refers
}

// memberShape is the schema of r's row member name, by its Go type; nil
// when b knows no row type of r, or the row has no such member.
func (r *resource) memberShape(s *shapes, name string) (*Schema, error) {
	if r.row == nil {
		return nil, nil
	}
	row := r.row
	for row.Kind() == reflect.Pointer {
		row = row.Elem()
	}
	fields, err := core.JSONFieldsOf(row)
	if err != nil {
		return nil, err
	}
	for f := range fields.Fields() {
		external := f.External()
		if f.Hidden() || external != name {
			continue
		}
		quoted := f.HasFieldNameOption("string")
		shape, err := s.of(f.Type(), quoted)
		return shape, err
	}
	return nil, nil
}

// createSchema is one row of a create's body (client.BodySchema): the
// members it writes, those it must name required. A document with no
// create section writes no member: the body is an empty object.
func (b *builder) createSchema(r *resource) (*Schema, error) {
	body := r.doc.Create
	if body == nil {
		body = &client.BodySchema{}
	}
	object, err := b.bodyObject(r, body.Fields, nil, b.creates)
	if err != nil {
		return nil, err
	}
	object.Description = fmt.Sprintf("A row a create of %s writes.", r.table)
	if len(body.Refused) > 0 {
		object.Description += " It may not name " + strings.Join(body.Refused, ", ") + "."
	}
	named, err := b.component(r.name+suffixCreate, object)
	return named, err
}

// replaceSchema is a replace's body (client.ReplaceSchema): the members it
// writes, and those it holds, which it may carry as stored. A document
// with no replace section neither writes nor holds a member: the body is
// an empty object.
func (b *builder) replaceSchema(r *resource) (*Schema, error) {
	body := r.doc.Replace
	if body == nil {
		body = &client.ReplaceSchema{}
	}
	object, err := b.bodyObject(r, body.Fields, body.Held, b.replaces)
	if err != nil {
		return nil, err
	}
	object.Description = fmt.Sprintf("A row of %s whole, as a replace writes it: a writable member left out resets.", r.table)
	if len(body.Held) > 0 {
		object.Description += " " + strings.Join(body.Held, ", ") + " are held: each may be left out or carry its stored value."
	}
	named, err := b.component(r.name+suffixReplace, object)
	return named, err
}

// bodyObject is a create or replace body's object: fields, each required
// as the document states, of the write's types; and held, each the stored
// value an answer writes, which the write's member rules do not hold.
func (b *builder) bodyObject(r *resource, fields map[string]client.BodyFieldSchema, held []string, types *shapes) (*Schema, error) {
	object := &Schema{Type: Types{"object"}, Properties: make(map[string]*Schema, len(fields)+len(held)), AdditionalProperties: Boolean(false)}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		field := fields[name]
		value, err := b.member(r, name, field.ValueSchema, types)
		if err != nil {
			err = fmt.Errorf("member %s: %w", name, err)
			return nil, err
		}
		if len(field.Default) > 0 {
			value.Default = field.Default
		}
		object.Properties[name] = value
		if field.Required {
			object.Required = append(object.Required, name)
		}
	}
	for _, name := range held {
		shape, err := r.memberShape(b.answers, name)
		if err != nil {
			return nil, err
		}
		if shape == nil {
			shape = &Schema{}
		}
		object.Properties[name] = shape
	}
	return object, nil
}

// patchMembers are the top-level members a patch writes, by member name:
// each patch path's, unescaped from its JSON Pointer.
func patchMembers(paths map[string]client.PatchPathSchema) (map[string]client.PatchPathSchema, error) {
	members := make(map[string]client.PatchPathSchema, len(paths))
	for pointer, path := range paths {
		name, ok := strings.CutPrefix(pointer, "/")
		if !ok || strings.Contains(name, "/") {
			err := fmt.Errorf("patch path %q is no member's JSON Pointer", pointer)
			return nil, err
		}
		name = strings.ReplaceAll(strings.ReplaceAll(name, "~1", "/"), "~0", "~")
		members[name] = path
	}
	return members, nil
}

// mergePatchSchema is a JSON Merge Patch of r (RFC 7396): a member of each
// path whose operations replace or add, null where they remove, and a
// document member any JSON, since a merge reaches into it.
func (b *builder) mergePatchSchema(r *resource) (*Schema, error) {
	members, err := patchMembers(r.doc.Patch.Paths)
	if err != nil {
		return nil, err
	}
	object := &Schema{
		Description:          fmt.Sprintf("A JSON Merge Patch of a row of %s: each member written, null clearing one that takes a remove.", r.table),
		Type:                 Types{"object"},
		Properties:           make(map[string]*Schema, len(members)),
		AdditionalProperties: Boolean(false),
	}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		path := members[name]
		writes := slices.Contains(path.AllowedOps, string(patch.PatchOpReplace)) || slices.Contains(path.AllowedOps, string(patch.PatchOpAdd))
		if !writes {
			continue
		}
		v := bodyValue(path.ValueSchema)
		v.nullable = path.Nullable && slices.Contains(path.AllowedOps, string(patch.PatchOpRemove)) && !path.Required
		document := v.dataType == core.FieldTypeObject || v.dataType == core.FieldTypeJSON
		if !document {
			object.Properties[name] = v.schema()
			continue
		}
		// A merge writes a list whole, so it holds the list's counts.
		merged := v.counted(&Schema{})
		if !v.nullable {
			merged.Not = &Schema{Type: Types{"null"}}
		}
		object.Properties[name] = merged
	}
	named, err := b.component(r.name+suffixMergePatch, object)
	return named, err
}

// jsonPatchSchema is a JSON Patch of r (RFC 6902): its operations, each
// naming an operation some path takes on a patchable path.
func (b *builder) jsonPatchSchema(r *resource) (*Schema, error) {
	pointers := slices.Sorted(maps.Keys(r.doc.Patch.Paths))
	paths := make([]any, len(pointers))
	var ops []string
	for i, pointer := range pointers {
		paths[i] = pointer
		for _, op := range r.doc.Patch.Paths[pointer].AllowedOps {
			if !slices.Contains(ops, op) {
				ops = append(ops, op)
			}
		}
	}
	slices.Sort(ops)
	opEnum := make([]any, len(ops))
	for i, op := range ops {
		opEnum[i] = op
	}
	properties := map[string]*Schema{
		"op":    {Type: Types{"string"}, Enum: opEnum},
		"path":  {Type: Types{"string"}, Enum: paths},
		"value": {Description: "The value the path takes, of the path's type; a relation's keys for its add and remove."},
	}
	transfers := slices.Contains(ops, string(patch.PatchOpMove)) || slices.Contains(ops, string(patch.PatchOpCopy))
	if transfers {
		properties["from"] = &Schema{Type: Types{"string"}, Enum: paths}
	}
	operation := &Schema{Type: Types{"object"}, Required: []string{"op", "path"}, Properties: properties}
	array := &Schema{
		Description: fmt.Sprintf("A JSON Patch of a row of %s: each operation on a path that takes it.", r.table),
		Type:        Types{"array"},
		Items:       operation,
	}
	if r.doc.Patch.MaxOperations > 0 {
		array.MaxItems = &r.doc.Patch.MaxOperations
	}
	named, err := b.component(r.name+suffixJSONPatch, array)
	return named, err
}

// nameEnum is an array of the names given, or of any names when open.
func nameEnum(given []string, open bool) *Schema {
	element := &Schema{Type: Types{"string"}}
	if !open {
		enum := make([]any, len(given))
		for i, name := range given {
			enum[i] = name
		}
		element.Enum = enum
	}
	array := &Schema{Type: Types{"array"}, Items: element}
	return array
}

// maskEnum is a response field mask of fields: their names, or
// filter.EveryField alone.
func maskEnum(fields []string, open bool) *Schema {
	names := append(slices.Clone(fields), filter.EveryField)
	mask := nameEnum(names, open)
	return mask
}

// listBodySchema is a list's body, the POST of its query (quarry's
// ParseListBody): the list parameters as members.
func (b *builder) listBodySchema(r *resource) (*Schema, error) {
	filterName, err := b.filterName(r.table)
	if err != nil {
		return nil, err
	}
	open := b.open(r)
	includeTotal := totalsSchema(r)
	includeTotal.Description = totalsDescription(r)
	properties := map[string]*Schema{
		filter.ParamFilter:       RefTo(filterName),
		filter.ParamSort:         {Type: Types{"string"}, Description: "The sort fields, comma-separated, each descending after a \"-\"."},
		filter.ParamCursor:       {Type: Types{"string"}},
		filter.ParamPageSize:     {Type: Types{"integer"}, Minimum: number("0"), Description: "Rows per page, at most the resource's maximum; 0 for the facets, the groups or the total alone."},
		filter.ParamIncludeTotal: includeTotal,
		filter.ParamInclude:      nameEnum(r.relations(false), open),
		filter.ParamExpand:       nameEnum(r.expandable(), open),
	}
	offset := offsetSchema(r)
	if offset != nil {
		offset.Description = offsetDescription
		properties[filter.ParamOffset] = offset
	}
	if r.keepsDeletedRows() {
		properties[filter.ParamIncludeDeleted] = &Schema{Type: Types{"boolean"}}
	}
	search := r.doc.Search
	if search != nil && search.Enabled {
		properties[filter.ParamSearch] = &Schema{Type: Types{"string"}}
	}
	if r.doc.Mask != nil {
		properties[filter.ParamFields] = maskEnum(r.doc.Mask.Fields, open)
	}
	if slices.Contains(r.doc.Operations, string(quarry.OperationFacets)) {
		facets := nameEnum(r.facetable(), open)
		facets.Description = facetsDescription(r)
		properties[filter.ParamFacets] = facets
	}
	for _, param := range b.groupingParameters(r) {
		param.schema.Description = param.description
		properties[param.name] = param.schema
	}
	expandFields, err := b.expandFields(r)
	if err != nil {
		return nil, err
	}
	maps.Copy(properties, expandFields)
	body := &Schema{
		Description:          fmt.Sprintf("A list of %s as one JSON document, the list parameters as its members.", r.table),
		Type:                 Types{"object"},
		Properties:           properties,
		AdditionalProperties: Boolean(false),
	}
	named, err := b.component(r.name+suffixListBody, body)
	return named, err
}

// facetable are r's facetable fields, in order.
func (r *resource) facetable() []string {
	var facetable []string
	for _, name := range r.filterFields() {
		if r.doc.Filter.Fields[name].Facetable {
			facetable = append(facetable, name)
		}
	}
	return facetable
}

// groupable are r's groupable fields, in order.
func (r *resource) groupable() []string {
	var groupable []string
	for _, name := range r.filterFields() {
		if r.doc.Filter.Fields[name].Groupable {
			groupable = append(groupable, name)
		}
	}
	return groupable
}

// aggregates are the aggregates r takes, "field:function", in the fields'
// order.
func (r *resource) aggregates() []string {
	var aggregates []string
	for _, name := range r.filterFields() {
		for _, fn := range r.doc.Filter.Fields[name].Aggregates {
			aggregates = append(aggregates, name+":"+fn)
		}
	}
	return aggregates
}

// groupingParameter is one list parameter of a grouping: an array of
// names, sent comma-separated in a query, or the integer group_limit.
type groupingParameter struct {
	name, description string
	schema            *Schema
}

// groupingParameters are the grouping parameters r's list takes: none
// without a groupable or an aggregatable field.
func (b *builder) groupingParameters(r *resource) []groupingParameter {
	var params []groupingParameter
	groupable := r.groupable()
	aggregates := r.aggregates()
	if len(groupable) > 0 {
		terms := "Up to " + strconv.Itoa(filter.MaxGroupTerms) + " terms to group by, of " + strings.Join(groupable, ", ") +
			"; a date or a timestamp by calendar unit in UTC (created_at:day; hour, day, week, month, quarter or year), a number by width (price:100)." + aggregatedRowsBound(r)
		params = append(params, groupingParameter{filter.ParamGroupBy, terms, &Schema{Type: Types{"array"}, Items: &Schema{Type: Types{"string"}}}})
	}
	if len(aggregates) > 0 {
		schema := nameEnum(aggregates, b.open(r))
		schema.MaxItems = &r.doc.List.MaxAggregates
		params = append(params, groupingParameter{filter.ParamAggregate, "Aggregates over each group, or without group_by over every matched row." + aggregatedRowsBound(r), schema})
	}
	if len(groupable) == 0 {
		return params
	}
	limit := "The most groups answered; above " + strconv.Itoa(r.doc.List.MaxGroups) + ", that many."
	params = append(params,
		groupingParameter{filter.ParamGroupSort, "count, a group_by term or an aggregate to order groups by, each descending after a \"-\".", &Schema{Type: Types{"array"}, Items: &Schema{Type: Types{"string"}}}},
		groupingParameter{filter.ParamGroupLimit, limit, &Schema{Type: Types{"integer"}, Minimum: number("1")}},
	)
	return params
}

// expandFields are the field masks of r's expandable relations and paths, by
// their parameter (filter.ExpandFieldsParam): each an array of the target's
// mask fields.
func (b *builder) expandFields(r *resource) (map[string]*Schema, error) {
	masks := make(map[string]*Schema)
	for _, name := range r.expandable() {
		target, err := b.resource(r.targetOf(name))
		if err != nil {
			return nil, err
		}
		var fields []string
		if target.doc.Mask != nil {
			fields = target.doc.Mask.Fields
		}
		masks[filter.ExpandFieldsParam(name)] = nameEnum(fields, b.open(target))
	}
	return masks, nil
}
