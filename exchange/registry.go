package exchange

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/ashtonian/quarry"
	"github.com/ashtonian/quarry/client"
	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/patch"
)

// ErrRegistered is a registration under a name the registry already holds.
var ErrRegistered = engine.ErrRegistered

// SchemaRegistry is the schema document's source: the schemas of each
// registered resource, served by SchemaFor, SchemaForContext and the
// accessors, and by SchemaRoutes. A name is registered once. It is safe for
// concurrent use.
type SchemaRegistry engine.SchemaRegistry

// NewSchemaRegistry creates an empty registry.
func NewSchemaRegistry() *SchemaRegistry {
	schemaRegistry := engine.NewSchemaRegistry()
	converted := (*SchemaRegistry)(schemaRegistry)
	return converted
}

// RegisterResource registers res's schemas under its table: its filter
// schema (the relations its model declares included), patch, sort and
// search schemas, the resource's own, not copies. A table another resource
// over it registered is ErrRegistered, and the registry is unchanged:
// register the one resource whose grammar discovery describes. A view
// (quarry.Resource.WithPaths, In), a value for one request, is not
// registered, and a nil resource is refused.
func RegisterResource[T any](r *SchemaRegistry, res *quarry.Resource[T]) error {
	table := tableOf(res)
	err := registerTable(r, table)
	return err
}

// registerTable registers the resource of table as RegisterResource does.
func registerTable(r *SchemaRegistry, table *quarry.Table) error {
	err := registrable(table)
	if err != nil {
		return err
	}
	entry := engine.ResourceEntry(engine.Of(table).Core)
	err = (*engine.SchemaRegistry)(r).Add(entry)
	return err
}

// RegisterResources registers every resource of rs, the resources a
// quarry.Model bound, as RegisterResource registers one, in the model's
// member order. It registers all or none: a table already registered, or
// two members over one table, is ErrRegistered, and the registry is
// unchanged.
func RegisterResources(r *SchemaRegistry, rs *quarry.Resources) error {
	err := engine.RegisterResources((*engine.SchemaRegistry)(r), rs)
	return err
}

// RegisterResourceViews registers res as RegisterResource does, with view,
// the function that picks the view of res a request sees: res itself, or
// one of its views (quarry.Resource.WithPaths) declaring the paths the
// request may name, such as its tenant's custom fields. SchemaForContext,
// and so the schema routes, serve the document of the resource view returns
// for the request's context; SchemaFor serves res's. Parse the request's
// lists and patches with the resource the same function returns, so that
// discovery and parsing agree on what a request may name.
//
// view runs on every discovery request, concurrently, so it must be safe
// for concurrent use. A resource caches its document, so a view built per
// request builds its document per request; return a view held per set of
// declarations to serve its cached one. view's error fails the request: a
// parse error is answered as its problem (SchemaRoutes), so an unknown
// tenant can be E2078, and any other 500/E2121. A resource it returns that
// is neither res nor a view of it fails the request too. A nil view is
// refused at registration.
func RegisterResourceViews[T any](r *SchemaRegistry, res *quarry.Resource[T], view ViewFunc[T]) error {
	table := tableOf(res)
	views := untypedViews(view)
	err := registerViews(r, table, views.pick)
	return err
}

// registerViews registers the resource of table as RegisterResourceViews
// does, pick being the table of the view a request sees; nil is no
// function.
func registerViews(r *SchemaRegistry, table *quarry.Table, pick func(ctx context.Context) (*quarry.Table, error)) error {
	err := registrable(table)
	if err != nil {
		return err
	}
	base := engine.Of(table)
	c := base.Core
	if pick == nil {
		err = fmt.Errorf("quarry: %s: registering views without the function that picks a request's view", c.Table)
		return err
	}
	entry := engine.ResourceEntry(c)
	entry.View = func(ctx context.Context) (engine.RegistryEntry, error) {
		v, viewErr := pick(ctx)
		if viewErr != nil {
			return engine.RegistryEntry{}, viewErr
		}
		// A view function may return nil, which is no view of the resource.
		isView := v != nil && engine.Of(v).IsViewOf(base)
		if !isView {
			viewErr = fmt.Errorf("the view function returned a resource that is neither %s nor a view of it", c.Table)
			return engine.RegistryEntry{}, viewErr
		}
		viewEntry := engine.ResourceEntry(engine.Of(v).Core)
		return viewEntry, nil
	}
	addErr := (*engine.SchemaRegistry)(r).Add(entry)
	return addErr
}

// registrable refuses a resource the registry cannot register.
func registrable(table *quarry.Table) error {
	if table == nil {
		err := errors.New("quarry: registering a nil resource")
		return err
	}
	c := engine.Of(table).Core
	if c.View {
		err := fmt.Errorf("quarry: %s: a view (WithPaths, In) is a value for one request and is not registered", c.Table)
		return err
	}
	return nil
}

// FilterSchema returns a copy of the filter schema for the named resource:
// changing it changes nothing a registered resource parses.
func (r *SchemaRegistry) FilterSchema(resource string) (*filter.ResourceSchema, bool) {
	schema, ok := (*engine.SchemaRegistry)(r).FilterSchema(resource)
	return schema, ok
}

// PatchSchema returns a copy of the patch schema for the named resource.
func (r *SchemaRegistry) PatchSchema(resource string) (*patch.PatchSchema, bool) {
	schema, ok := (*engine.SchemaRegistry)(r).PatchSchema(resource)
	return schema, ok
}

// SortSchema returns a copy of the sort schema for the named resource;
// false for one without sort fields.
func (r *SchemaRegistry) SortSchema(resource string) (*filter.SortSchema, bool) {
	schema, ok := (*engine.SchemaRegistry)(r).SortSchema(resource)
	return schema, ok
}

// SearchSchema returns a copy of the search schema for the named resource;
// false for one without search fields.
func (r *SchemaRegistry) SearchSchema(resource string) (*filter.SearchSchema, bool) {
	schema, ok := (*engine.SchemaRegistry)(r).SearchSchema(resource)
	return schema, ok
}

// HasViews reports whether resource is registered with
// RegisterResourceViews: the document a request sees, and a view
// function's error, depend on the request, so neither may be served to
// another. It is false for a name not registered.
func (r *SchemaRegistry) HasViews(resource string) bool {
	hasViews := (*engine.SchemaRegistry)(r).HasViews(resource)
	return hasViews
}

// ResourceNames returns all registered resource names, sorted.
func (r *SchemaRegistry) ResourceNames() []string {
	resourceNames := (*engine.SchemaRegistry)(r).ResourceNames()
	return resourceNames
}

// SchemaFor builds an independent metadata snapshot for the given resource:
// the registered resource's document, a resource registered with
// RegisterResourceViews included; nil for a name not registered. Changing
// the response does not change the registered schemas. Its revision is
// computed once per resource, not per call.
func (r *SchemaRegistry) SchemaFor(resource string) *client.Schema {
	schema := (*engine.SchemaRegistry)(r).SchemaFor(resource)
	return schema
}

// SchemaForContext is the schema document a request with ctx sees: for a
// resource registered with RegisterResourceViews, the document of the view
// its view function returns for ctx; for any other, SchemaFor's. A name not
// registered is a parse error matching quarryerr.CodeSchemaNotFound, and a view
// function's error is returned wrapped.
func (r *SchemaRegistry) SchemaForContext(ctx context.Context, resource string) (*client.Schema, error) {
	schema, err := (*engine.SchemaRegistry)(r).SchemaForContext(ctx, resource)
	return schema, err
}

// EncodedSchema is a schema document as the schema routes serve it,
// encoded once and shared by every request that sees it: its revision and
// its compact JSON. It is read-only; SchemaForContext builds the document
// as a value to change.
type EncodedSchema engine.EncodedSchema

// Revision is the document's revision (client.Schema.Revision).
func (s EncodedSchema) Revision() string {
	revision := engine.EncodedSchema(s).Revision()
	return revision
}

// ETag is the revision as the strong entity tag a schema route sends in
// its ETag header (RFC 9110 §8.8.3): the revision in double quotes.
func (s EncodedSchema) ETag() string {
	eTag := engine.EncodedSchema(s).ETag()
	return eTag
}

// Len is the length of the document's JSON in bytes.
func (s EncodedSchema) Len() int {
	lenValue := engine.EncodedSchema(s).Len()
	return lenValue
}

// WriteTo writes the document's JSON to w, without the newline
// json.Encoder writes after a value.
func (s EncodedSchema) WriteTo(w io.Writer) (int64, error) {
	writeTo, err := engine.EncodedSchema(s).WriteTo(w)
	return writeTo, err
}

// MarshalJSON is the document's JSON, a copy the caller owns.
func (s EncodedSchema) MarshalJSON() ([]byte, error) {
	marshalJSON, err := engine.EncodedSchema(s).MarshalJSON()
	return marshalJSON, err
}

// EncodedSchemaForContext is SchemaForContext's document encoded, for a
// handler that writes it without building or encoding it per request
// (SchemaRoutes): the JSON json.Marshal gives for the document
// SchemaForContext returns. A resource's document, and a view's, is built
// and encoded on its first request only; a view function that builds a view
// per request (quarry.Resource.WithPaths) builds its document per request,
// so hold one view per set of declarations it returns. Its errors are
// SchemaForContext's, and an error matching quarryerr.CodeSchemaEncodingFailed
// for a document that does not encode.
func (r *SchemaRegistry) EncodedSchemaForContext(ctx context.Context, resource string) (EncodedSchema, error) {
	schema, err := (*engine.SchemaRegistry)(r).EncodedSchemaForContext(ctx, resource)
	converted := EncodedSchema(schema)
	return converted, err
}
