package engine

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"

	"github.com/ashtonian/pkg/gowalker"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/httpjson"
	"github.com/ashtonian/quarry/internal/reqbody"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// CreateRequest is one row a create writes, validated against its resource.
type CreateRequest struct {
	// body is the members a create schema validated: a client's, or the
	// key and create members of a server's.
	body *patch.ParsedPatch
	// server is the members only the server writes (`quarry:"server"`),
	// validated by the server patch schema; nil for a client's request.
	server *patch.ParsedPatch
	// members are every member the request names, by its JSON name, a
	// server's included: what a create that merges a conflicting row
	// writes into the existing one (OnConflict, MergeExisting).
	members map[string]any
	// opts are the options the members were validated under, which the
	// merge's patch is held to as well.
	opts []PatchOption
	// serverMade marks a request the server made (ServerCreateMap), whose
	// merge writes what a server's patch writes.
	serverMade bool
}

// Members is the members req writes, by their JSON names, as one JSON
// object.
func (req *CreateRequest) Members() (json.RawMessage, error) {
	members, err := writtenMembers("create", req.members, req.body, req.server)
	return members, err
}

// writtenMembers is members, a write's by their JSON names as its body or
// the server gave them, as one JSON object, each column member as parsed,
// the patches that validated them, write it, in the form the row's JSON
// holds it (core.ToWire): a typed document decoded into its Go type,
// resolved for the write and encoded again, and a scalar normalized, a
// quoted one a JSON string. A relation's members keep the keys given.
func writtenMembers(write string, members map[string]any, parsed ...*patch.ParsedPatch) (json.RawMessage, error) {
	written := make(map[string]any, len(members))
	maps.Copy(written, members)
	for _, p := range parsed {
		if p == nil {
			continue
		}
		for _, op := range p.Operations {
			if op.Schema.Relation != nil {
				continue
			}
			name, err := core.ParsePointer(op.Path)
			if err != nil || len(name) != 1 {
				continue
			}
			value, err := core.ToWire(op.Schema.Wire, op.Value)
			if err != nil {
				err = fmt.Errorf("quarry: %s member %s: %w", write, name[0], err)
				return nil, err
			}
			written[name[0]] = value
		}
	}
	data, err := json.Marshal(written)
	if err != nil {
		err = fmt.Errorf("quarry: encoding %s members: %w", write, err)
		return nil, err
	}
	return data, nil
}

// ParseCreate validates body, one JSON object, as a create of one row.
func (a *Resource) ParseCreate(body []byte, opts ...PatchOption) (*CreateRequest, error) {
	r := a.Core
	members, err := r.decodeMembers(body, "create")
	if err != nil {
		return nil, err
	}
	req, err := r.clientCreate(members, opts)
	return req, err
}

// decodeMembers is body, a request's JSON object, decoded by the JSON
// decoder (core.WithJSONDecoder) into its members: a body over MaxInputSize
// is E2136, one the decoder refuses E2137, and one that is another JSON
// value than an object E2086, each naming request.
func (r *Core) decodeMembers(body []byte, request string) (map[string]any, error) {
	cfg := r.Cfg.Effective()
	if cfg.MaxInputSize > 0 && len(body) > cfg.MaxInputSize {
		err := reqbody.TooLarge(request, cfg.MaxInputSize)
		return nil, err
	}
	// Decoded as any value, so that a body the decoder refuses, such as one
	// cut short or naming a member twice, is told from one that is another
	// JSON value.
	var document any
	err := r.decoder.Decode(body, &document)
	if err != nil {
		err = reqbody.Malformed("invalid JSON syntax in a "+request+" body", err)
		return nil, err
	}
	members, isObject := document.(map[string]any)
	if !isObject {
		err = quarryerr.NewError(quarryerr.CodeInvalidJSON, "a "+request+" body is a JSON object")
		return nil, err
	}
	return members, nil
}

// clientCreate validates members, a client's create body decoded, as
// ParseCreate does.
func (r *Core) clientCreate(members map[string]any, opts []PatchOption) (*CreateRequest, error) {
	err := r.checkCreateMembers(members, r.createSchema)
	if err != nil {
		return nil, err
	}
	body, err := patch.ParseCreateMembers(members, r.createSchema, r.Cfg)
	if err != nil {
		return nil, err
	}
	body, err = applyPatchOptions(body, opts)
	if err != nil {
		return nil, err
	}
	err = r.checkRequired(members)
	if err != nil {
		return nil, err
	}
	err = r.checkWholeKey(members)
	if err != nil {
		return nil, err
	}
	err = r.checkKeyPath(body)
	if err != nil {
		return nil, err
	}
	req := &CreateRequest{body: body, members: members, opts: opts}
	return req, nil
}

// checkWholeKey refuses members, a create body's under
// ClientOrGeneratedKeys, that name some of the key's members and leave
// another out: E2090 naming the first left out in key order, since a row's
// key is its body's or the KeyGenerator's, never part of each.
func (r *Core) checkWholeKey(members map[string]any) error {
	named := false
	missing := ""
	for _, member := range r.optionalKey {
		_, present := members[member]
		if present {
			named = true
			continue
		}
		if missing == "" {
			missing = member
		}
	}
	if !named || missing == "" {
		return nil
	}
	err := quarryerr.NewError(quarryerr.CodeRequiredMember, fmt.Sprintf("a create body naming part of the key must name member %q", missing),
		quarryerr.WithPath(core.FormatPointer(missing)), quarryerr.WithField(missing))
	return err
}

// checkKeyPath refuses body, a client's create under ClientKeys or
// ClientOrGeneratedKeys, naming a key value no item path carries: one
// whose text is "", "." or "..", which URL parsing drops from a path
// (E2077 on its member). A value its column cannot hold is left to the
// create's own refusal (ErrKeyInvalid).
func (r *Core) checkKeyPath(body *patch.ParsedPatch) error {
	if !r.writes.keys.bodyNames() {
		return nil
	}
	kc := r.keyColumns()
	for _, op := range body.Operations {
		column := slices.Index(kc.names, op.Schema.SQLColumn)
		if column < 0 {
			continue
		}
		types := kc.types[column : column+1]
		normalized, err := corevalue.NormalizeKey(types, core.Key{op.Value})
		if err != nil {
			continue
		}
		text, err := corevalue.CanonicalText(types[0], normalized[0])
		if err != nil {
			continue
		}
		switch text {
		case "", ".", "..":
		default:
			continue
		}
		name, err := core.ParsePointer(op.Path)
		if err != nil {
			return err
		}
		refused := quarryerr.NewError(quarryerr.CodePatchValueInvalid,
			fmt.Sprintf("invalid value for path '%s': key value %q has no item path, since URL parsing drops it from a path", op.Path, text),
			quarryerr.WithPath(op.Path), quarryerr.WithField(name[0]))
		return refused
	}
	return nil
}

// checkCreateMembers refuses a member of members, a create body's, that
// schema does not write (writesWhole) and that names a response field or
// a path of schema: E2091, naming the first in member order. A member no
// field has is left to the members' validation (E2076).
func (r *Core) checkCreateMembers(members map[string]any, schema *patch.PatchSchema) error {
	responseColumns := r.responseColumns()
	for _, name := range slices.Sorted(maps.Keys(members)) {
		pointer := core.FormatPointer(name)
		ps, inSchema := schema.Path(pointer)
		_, responds := responseColumns[name]
		if inSchema && writesWhole(ps) {
			continue
		}
		if !inSchema && !responds {
			continue
		}
		err := quarryerr.NewError(quarryerr.CodeMemberNotWritable, fmt.Sprintf("member %q is not written by a create", name),
			quarryerr.WithPath(pointer), quarryerr.WithField(name))
		return err
	}
	return nil
}

// writesWhole reports whether a create or a replace writes the member of
// path p: one its operations (patch_ops) let a patch replace, since either
// writes the member whole. A member they leave unwritable, an append-only
// array's, is written by the patches that may, never by a body.
func writesWhole(p *patch.PathSchema) bool {
	writes := p.AllowsOp(patch.PatchOpReplace)
	return writes
}

// responseColumns are the JSON members of the fields a response carries
// (maskable), each with its column: "" for a field the resource fills
// from no column of its own.
func (r *Core) responseColumns() map[string]string {
	columns := memberColumns(r.maskable)
	return columns
}

// memberColumns are the JSON members of maskable's fields, each with its
// column ("" for none); nil for no fields.
func memberColumns(maskable map[string]maskField) map[string]string {
	if maskable == nil {
		return nil
	}
	columns := make(map[string]string, len(maskable))
	for _, f := range maskable {
		if f.member != "" {
			columns[f.member] = f.column
		}
	}
	return columns
}

// checkRequired refuses members, a create body's, that leave out a member
// the create schema requires on create (patch.PathSchema.Required): E2090,
// naming the first such member in member order.
func (r *Core) checkRequired(members map[string]any) error {
	var missing []string
	for key, ps := range r.createSchema.Paths() {
		if !ps.Required.Has(core.WriteCreate) {
			continue
		}
		name, err := core.ParsePointer(key)
		if err != nil || len(name) != 1 {
			continue
		}
		_, present := members[name[0]]
		if !present {
			missing = append(missing, name[0])
		}
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	err := quarryerr.NewError(quarryerr.CodeRequiredMember, fmt.Sprintf("a create body must name member %q", missing[0]),
		quarryerr.WithPath(core.FormatPointer(missing[0])), quarryerr.WithField(missing[0]))
	return err
}

// ParseCreateBatch validates body, a JSON array, as a batch create. It is
// read element by element, so a batch of too many rows is refused at the
// first past the limit and a body that does not parse where its text stops
// being JSON.
func (a *Resource) ParseCreateBatch(body []byte, opts ...PatchOption) ([]*CreateRequest, error) {
	r := a.Core
	cfg := r.Cfg.Effective()
	if cfg.MaxInputSize > 0 && len(body) > cfg.MaxInputSize {
		err := reqbody.TooLarge("create", cfg.MaxInputSize)
		return nil, err
	}
	limits, err := r.limits(Limits{})
	if err != nil {
		return nil, err
	}
	dec := jsontext.NewDecoder(bytes.NewReader(body))
	start, err := dec.ReadToken()
	kind := start.Kind()
	if err != nil || kind != '[' {
		err = reqbody.Undecoded(r.decoder, body, "a create batch is a JSON array of objects", err)
		return nil, err
	}
	var (
		reqs    []*CreateRequest
		element jsontext.Value
		req     *CreateRequest
	)
	for dec.PeekKind() != ']' {
		i := len(reqs)
		if i == limits.MaxRows {
			err = quarryerr.NewError(quarryerr.CodeTooManyCreateRows, fmt.Sprintf("a create batch holds at most %d rows", limits.MaxRows),
				quarryerr.WithIndex(i), quarryerr.WithCause(ErrTooManyRows))
			return nil, err
		}
		element, err = dec.ReadValue()
		if err != nil {
			err = reqbody.Malformed("a create batch is a JSON array of objects", err)
			err = batchRowError(err, i)
			return nil, err
		}
		req, err = a.ParseCreate(element, opts...)
		if err != nil {
			err = batchRowError(err, i)
			return nil, err
		}
		reqs = append(reqs, req)
	}
	_, err = dec.ReadToken()
	if err == nil {
		_, err = dec.ReadToken()
	}
	if !errors.Is(err, io.EOF) {
		err = reqbody.Malformed("a create batch is one JSON array", err)
		return nil, err
	}
	return reqs, nil
}

// batchRowError is err, a batch row's, carrying the row's index i when it
// is a *quarryerr.Error that names none.
func batchRowError(err error, i int) error {
	pe, ok := errors.AsType[*quarryerr.Error](err)
	if !ok || pe.Index != nil {
		return err
	}
	indexed := new(*pe)
	indexed.Index = &i
	return indexed
}

// ParseCreateRequest reads a create from an HTTP request body.
func (a *Resource) ParseCreateRequest(contentType string, body io.Reader, opts ...PatchOption) ([]*CreateRequest, error) {
	r := a.Core
	_, err := requestMedia(contentType, "create", httpjson.MediaType)
	if err != nil {
		return nil, err
	}
	data, err := r.readBody(body, r.Cfg.PatchBodyLimit(), "create")
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var reqs []*CreateRequest
		reqs, err = a.ParseCreateBatch(data, opts...)
		return reqs, err
	}
	req, err := a.ParseCreate(data, opts...)
	if err != nil {
		return nil, err
	}
	reqs := []*CreateRequest{req}
	return reqs, nil
}

// ServerCreateMembers are the members ServerCreate takes from row, a T, by
// their JSON names (ServerCreateMap).
func (r *Core) ServerCreateMembers(rv reflect.Value) (map[string]any, error) {
	members := map[string]any{}
	for _, schema := range []*patch.PatchSchema{r.createSchema, r.ServerPatchSchema} {
		for key, ps := range schema.Paths() {
			name, err := core.ParsePointer(key)
			if err != nil || len(name) != 1 {
				continue
			}
			_, done := members[name[0]]
			if done || !writesWhole(ps) {
				continue
			}
			value, held, err := r.memberValue(rv, name[0], ps)
			if err != nil {
				return nil, err
			}
			if held {
				members[name[0]] = value
			}
		}
	}
	r.leaveZeroKey(members)
	return members, nil
}

// leaveZeroKey removes the key's members from members, a ServerCreate's
// of a row, when each holds its type's zero value, so the KeyGenerator
// makes the key of a row that holds none (ClientOrGeneratedKeys).
func (r *Declared) leaveZeroKey(members map[string]any) {
	for _, member := range r.optionalKey {
		value := members[member]
		held := value != nil && !reflect.ValueOf(value).IsZero()
		if held {
			return
		}
	}
	for _, member := range r.optionalKey {
		delete(members, member)
	}
}

// ServerCreateMap is a create the server makes of values.
func (a *Resource) ServerCreateMap(values map[string]any) (*CreateRequest, error) {
	r := a.Core
	bodyMembers := map[string]any{}
	serverMembers := map[string]any{}
	for name, value := range values {
		pointer := core.FormatPointer(name)
		ps, created := r.createSchema.Path(pointer)
		if created && writesWhole(ps) {
			bodyMembers[name] = value
			continue
		}
		serverMembers[name] = value
	}
	err := r.checkCreateMembers(serverMembers, r.ServerPatchSchema)
	if err != nil {
		return nil, err
	}
	body, err := patch.ParseCreateMembers(bodyMembers, r.createSchema, r.Cfg)
	if err != nil {
		return nil, err
	}
	err = r.checkRequired(values)
	if err != nil {
		return nil, err
	}
	err = r.checkWholeKey(values)
	if err != nil {
		return nil, err
	}
	req := &CreateRequest{body: body, members: maps.Clone(values), serverMade: true}
	if len(serverMembers) == 0 {
		return req, nil
	}
	req.server, err = patch.ParseCreateMembers(serverMembers, r.ServerPatchSchema, r.Cfg)
	if err != nil {
		return nil, err
	}
	return req, nil
}

// ServerCreateStruct is a create the server makes of members, a struct.
func (a *Resource) ServerCreateStruct(members any) (*CreateRequest, error) {
	values, err := a.Core.structMembers(members)
	if err != nil {
		return nil, err
	}
	req, err := a.ServerCreateMap(values)
	return req, err
}

// structMembers are the members v, a struct or a pointer to one, encodes as
// JSON, decoded as a create body's are: one its type leaves out (omitzero,
// omitempty) is absent. Text that is not UTF-8 is refused, where encoding/json
// alone would store it changed.
func (r *Core) structMembers(v any) (map[string]any, error) {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer && !rv.IsNil() {
		rv = rv.Elem()
	}
	kind := rv.Kind()
	name := gowalker.TypeText(reflect.TypeOf(v))
	if kind != reflect.Struct {
		err := fmt.Errorf("quarry: %s: ServerCreateStruct takes a struct, not %s", r.Table, name)
		return nil, err
	}
	encoded, err := jsonv2.Marshal(v, json.DefaultOptionsV1(), jsontext.AllowInvalidUTF8(false))
	if err != nil {
		err = fmt.Errorf("quarry: %s: encoding the members of %s: %w", r.Table, name, err)
		return nil, err
	}
	var document any
	err = r.decoder.Decode(encoded, &document)
	if err != nil {
		err = fmt.Errorf("quarry: %s: decoding the members of %s: %w", r.Table, name, err)
		return nil, err
	}
	members, isObject := document.(map[string]any)
	if !isObject {
		err = fmt.Errorf("quarry: %s: ServerCreateStruct takes a struct that encodes as a JSON object, which %s does not", r.Table, name)
		return nil, err
	}
	return members, nil
}

// memberValue is the value row, a reflect.Value of T, holds for member, a
// create schema's path ps: its column's field, or a relation field's;
// false for a relation T declares no field of (Related).
func (r *Declared) memberValue(rv reflect.Value, member string, ps *patch.PathSchema) (any, bool, error) {
	if ps.SQLColumn != "" {
		value, err := r.ColumnValue(rv, ps.SQLColumn)
		held := err == nil
		return value, held, err
	}
	fields, err := core.JSONFieldsOf(r.rowType)
	if err != nil {
		return nil, false, err
	}
	f, ok := fields.External(member)
	if !ok {
		return nil, false, nil
	}
	for rv.Kind() == reflect.Pointer && !rv.IsNil() {
		rv = rv.Elem()
	}
	fv, err := f.Value(rv)
	if err != nil {
		err = fmt.Errorf("quarry: %s: member %s: %w", r.Table, member, err)
		return nil, false, err
	}
	value := fv.Interface()
	return value, true, nil
}
