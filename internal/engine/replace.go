package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/backend"
	"github.com/ashtonian/quarry/internal/httpjson"
	"github.com/ashtonian/quarry/internal/sqlplan"
	"github.com/ashtonian/quarry/patch"
	"github.com/ashtonian/quarry/quarryerr"
)

// replaceOp is the operation a replace writes each member with: the whole
// member, a document whole rather than merged, a relation's memberships
// exactly.
const replaceOp = "replace"

// ReplaceRequest is a row's replacement, validated against its resource.
type ReplaceRequest struct {
	// writes replace the members the request names that the replace
	// writes, in member order.
	writes []patch.RawPatchOp
	// parsed is writes validated by the patch schema of the parse that
	// made the request, each typed document resolved for a replace
	// (Members).
	parsed *patch.ParsedPatch
	// resets are the members a replace body left out, a client's or
	// ServerReplaceMap's, that Replace resets (absentMembers), in member
	// order; ServerReplace resets none.
	resets []resetMember
	// options are the parse's, which hold the resets as they hold the
	// operations of a patch.
	options patchOptConfig
	// held are the members the body names that the replace does not write:
	// each must hold the stored value (E2092).
	held []HeldMember
	// schema is the patch schema of the resource whose parser made it.
	schema *patch.PatchSchema
}

// Members is the members req names, by their JSON names, as one JSON
// object: the members it writes, then those it holds to the stored row.
func (req *ReplaceRequest) Members() (json.RawMessage, error) {
	members := make(map[string]any, len(req.writes)+len(req.held))
	for _, op := range req.writes {
		name, err := core.ParsePointer(op.Path)
		if err != nil || len(name) != 1 {
			continue
		}
		members[name[0]] = op.Value
	}
	for _, m := range req.held {
		members[m.name] = m.value
	}
	written, err := writtenMembers("replace", members, req.parsed)
	return written, err
}

// HeldMembers are the members req's body names that a replace of the row of key
// does not write, each of which must hold the stored value, or, one of a key
// column, the value key gives it: the database found the row by that one, which
// may be another spelling of the stored ("abc" for "ABC").
func (r *Core) HeldMembers(req *ReplaceRequest, key Key) ([]HeldMember, error) {
	normalized, err := r.keyColumns().requested(key)
	if err != nil {
		err = fmt.Errorf("quarry: %s: replace: %w", r.Table, err)
		return nil, err
	}
	held := slices.Clone(req.held)
	for i := range held {
		at := slices.Index(r.PK, held[i].column)
		if at < 0 {
			continue
		}
		held[i].addressed, err = json.Marshal(normalized[at])
		if err != nil {
			err = fmt.Errorf("quarry: %s: replace: key column %s: %w", r.Table, held[i].column, err)
			return nil, err
		}
	}
	return held, nil
}

// resetMember is a member of the patch schema a client's replace left out:
// its path's key and schema.
type resetMember struct {
	key  string
	path *patch.PathSchema
}

// HeldMember is a member a replace body names that the replace does not
// write: its JSON name, its column and the value the body gives it.
// clears marks a null of a nullable field whose operations allow no remove
// (patch.PathSchema.RefusesClear), held to the stored NULL rather than
// written: a body carrying back the null a get answered writes nothing,
// and one that would clear a stored value is refused as a patch's clear
// is (E2064). addressed is the JSON of the value the replaced row's key has in
// column, nil for a member of no key column (HeldMembers).
type HeldMember struct {
	name      string
	column    string
	value     any
	clears    bool
	addressed []byte
}

// ParseReplace validates body, one JSON object, as a row's replacement.
func (a *Resource) ParseReplace(body []byte, opts ...PatchOption) (*ReplaceRequest, error) {
	r := a.Core
	members, err := r.decodeMembers(body, "replace")
	if err != nil {
		return nil, err
	}
	req, err := r.replaceOf(members, r.PatchSchema)
	if err != nil {
		return nil, err
	}
	options := newPatchOptConfig(opts)
	_, err = options.hold(req.parsed)
	if err != nil {
		return nil, err
	}
	err = r.resetAbsent(req, members, options)
	if err != nil {
		return nil, err
	}
	return req, nil
}

// ParseReplaceRequest validates a replace body by its media type.
func (a *Resource) ParseReplaceRequest(contentType string, body io.Reader, opts ...PatchOption) (*ReplaceRequest, error) {
	r := a.Core
	_, err := requestMedia(contentType, "replace", httpjson.MediaType)
	if err != nil {
		return nil, err
	}
	data, err := r.readBody(body, r.Cfg.PatchBodyLimit(), "replace")
	if err != nil {
		return nil, err
	}
	req, err := a.ParseReplace(data, opts...)
	return req, err
}

// replaceOf validates members, a replace body's by their JSON names, as
// ParseReplace does, writing each member schema writes whole: the patch
// schema for a client's body, the server patch schema for the server's
// (ServerReplaceMap), which also writes the members only the server
// writes. It resets none of those members leaves out (resetAbsent).
func (r *Core) replaceOf(members map[string]any, schema *patch.PatchSchema) (*ReplaceRequest, error) {
	req := &ReplaceRequest{schema: r.PatchSchema}
	carried := r.responseColumns()
	for _, name := range slices.Sorted(maps.Keys(members)) {
		pointer := core.FormatPointer(name)
		ps, inSchema := schema.Path(pointer)
		writable := inSchema && writesWhole(ps)
		column, responds := carried[name]
		value := members[name]
		switch {
		case writable && ps.Relation != nil && isNilSlice(value):
			// A get answers a relation field it does not fill as null, and
			// the server's nil slice holds no keys.
			value = []any{}
		case writable && responds && column != "" && ps.RefusesClear(value):
			req.held = append(req.held, HeldMember{name: name, column: column, clears: true})
			continue
		case writable:
		case responds && column != "":
			req.held = append(req.held, HeldMember{name: name, column: column, value: value})
			continue
		case responds:
			err := quarryerr.NewError(quarryerr.CodeMemberNotWritable, fmt.Sprintf("member %q is not written by a replace: the resource stores no column of it", name),
				quarryerr.WithPath(pointer), quarryerr.WithField(name))
			return nil, err
		case inSchema:
			err := quarryerr.NewError(quarryerr.CodeMemberNotWritable, fmt.Sprintf("member %q is not written by a replace: its operations allow no replace", name),
				quarryerr.WithPath(pointer), quarryerr.WithField(name))
			return nil, err
		}
		// A member no field has stays among the writes, so the patch's
		// validation refuses it as a patch refuses it (E2076).
		req.writes = append(req.writes, patch.RawPatchOp{Op: replaceOp, Path: pointer, Value: value, HasValue: true})
	}
	parsed, err := patch.NewParser(schema, r.Cfg).ParseMembers(req.writes)
	if err != nil {
		return nil, err
	}
	req.parsed = parsed
	return req, nil
}

// resetAbsent has req reset the members that members, its body's, leave out
// (replaceResets), each held to options when the replace is composed. The
// members are a client's replace's whichever schema writes req, so a member
// only the server writes that members leave out keeps its stored value.
func (r *Core) resetAbsent(req *ReplaceRequest, members map[string]any, options patchOptConfig) error {
	resets, err := r.replaceResets(members, options.policy)
	if err != nil {
		return err
	}
	req.resets, req.options = resets, options
	return nil
}

// replaceResets are the members of the patch schema a client's replace
// body, members, leaves out that a response carries (responseColumns) and
// that a replace writes (writesWhole), in key order: each is reset at the
// replace. One policy forbids keeps its stored value, a required one too: a
// body that named it would be refused, so leaving it out is the only replace
// its sender may ask for. Any other the replace requires (replaceRequires) is
// E2090, naming the first by member name, as a create's (checkRequired)
// and the clients' do: a key escapes "/" and "~", so key order is not
// member order.
func (r *Core) replaceResets(members map[string]any, policy *patch.PatchPolicyConstraints) ([]resetMember, error) {
	carried := r.responseColumns()
	var resets []resetMember
	var missing []string
	for key, ps := range r.PatchSchema.Paths() {
		name, err := core.ParsePointer(key)
		if err != nil || len(name) != 1 {
			continue
		}
		_, named := members[name[0]]
		if named || !writesWhole(ps) || policy.Forbids(key) {
			continue
		}
		def, declared := r.writes.defaults[ps.SQLColumn]
		defaulted := declared && def.appliesOn(core.WriteReplace)
		_, responds := carried[name[0]]
		if replaceRequires(ps, responds, defaulted) {
			missing = append(missing, name[0])
			continue
		}
		if responds {
			resets = append(resets, resetMember{key: key, path: ps})
		}
	}
	if len(missing) == 0 {
		return resets, nil
	}
	slices.Sort(missing)
	err := quarryerr.NewError(quarryerr.CodeRequiredMember, fmt.Sprintf("a replace body must name member %q", missing[0]),
		quarryerr.WithPath(core.FormatPointer(missing[0])), quarryerr.WithField(missing[0]))
	return nil, err
}

// replaceRequires reports whether a replace body must name the member of
// path p: one required on replace, or one a response carries (responds)
// that declares no default a replace applies (defaulted) and whose field
// holds no NULL or allows no remove, which a replace that left it out
// could not reset to NULL. A relation's member never is: left out, its
// memberships empty. The schema document's replace section marks each such
// member required.
func replaceRequires(p *patch.PathSchema, responds, defaulted bool) bool {
	if p.Required.Has(core.WriteReplace) {
		return true
	}
	if !responds || p.Relation != nil || defaulted {
		return false
	}
	resettable := p.Nullable() && p.AllowsOp(patch.PatchOpRemove)
	requires := !resettable
	return requires
}

// ServerReplace is quarry.Resource.ServerReplace of rv, a T.
func (r *Core) ServerReplace(rv reflect.Value) (*ReplaceRequest, error) {
	req := &ReplaceRequest{schema: r.PatchSchema}
	for key, ps := range r.ServerPatchSchema.Paths() {
		name, err := core.ParsePointer(key)
		if err != nil || len(name) != 1 || !writesWhole(ps) {
			continue
		}
		value, held, err := r.memberValue(rv, name[0], ps)
		if err != nil {
			return nil, err
		}
		if !held {
			continue
		}
		if ps.Relation != nil && isNilSlice(value) {
			value = []any{}
		}
		if ps.SQLColumn != "" && ps.RefusesClear(value) {
			req.held = append(req.held, HeldMember{name: name[0], column: ps.SQLColumn, clears: true})
			continue
		}
		req.writes = append(req.writes, patch.RawPatchOp{Op: replaceOp, Path: key, Value: value, HasValue: true})
	}
	parsed, err := patch.NewParser(r.ServerPatchSchema, r.Cfg).ParseMembers(req.writes)
	if err != nil {
		return nil, err
	}
	req.parsed = parsed
	return req, nil
}

// ServerReplaceMap is a replace the server makes of values, a replace
// body's members by their JSON names, the members only the server writes
// among them (replaceOf). opts hold the members values leave out alone: the
// ones values name are the server's own.
func (a *Resource) ServerReplaceMap(values map[string]any, opts ...PatchOption) (*ReplaceRequest, error) {
	r := a.Core
	req, err := r.replaceOf(values, r.ServerPatchSchema)
	if err != nil {
		return nil, err
	}
	options := newPatchOptConfig(opts)
	err = r.resetAbsent(req, values, options)
	if err != nil {
		return nil, err
	}
	return req, nil
}

// isNilSlice reports whether v is nil or a nil slice: a relation field
// that holds no keys, whose memberships a server's replace empties.
func isNilSlice(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	isNil := rv.Kind() == reflect.Slice && rv.IsNil()
	return isNil
}

// Replace is quarry.Resource.Replace's result, its rows untyped.
func (r *Core) Replace(ctx context.Context, req *ReplaceRequest, key Key, s Scope, opts []UpdateOption) (RowsUpdate, error) {
	err := r.ready(ctx, s)
	if err != nil {
		return RowsUpdate{}, err
	}
	cfg := newUpdateConfig(opts)
	update, err := r.composeReplaceUpdate(ctx, req, key, s, cfg)
	if err != nil {
		return RowsUpdate{}, err
	}
	held, err := r.HeldMembers(req, key)
	if err != nil {
		return RowsUpdate{}, err
	}
	sink := &updateSink{r: r, keys: 1}
	judge := r.judging(ctx, cfg, update.Options, onePatch(update.Patch))
	sink.judge = func(targets RowSlice) error {
		heldErr := r.JudgeHeld(held, targets)
		if heldErr != nil || judge == nil {
			return heldErr
		}
		judged := judge(targets)
		return judged
	}
	err = r.exec.Update(ctx, update, sink)
	if err != nil {
		err = refusedBy(err)
		return RowsUpdate{}, err
	}
	replaced := sink.result()
	changed := replaced.Changed.Len()
	unchanged := replaced.Unchanged.Len()
	if changed == 0 && unchanged == 0 {
		err = fmt.Errorf("quarry: %s: replace: %w", r.Table, ErrNotFound)
		return RowsUpdate{}, err
	}
	return replaced, nil
}

// BuildReplace is the update quarryplan.Replace's plan runs.
func (r *Core) BuildReplace(ctx context.Context, req *ReplaceRequest, key Key, s Scope, opts []UpdateOption) (*UpdatePlan, error) {
	cfg := newUpdateConfig(opts)
	err := cfg.unjudged(r.Table, "quarryplan.Replace")
	if err != nil {
		return nil, err
	}
	update, err := r.composeReplaceUpdate(ctx, req, key, s, cfg)
	if err != nil {
		return nil, err
	}
	compiled, err := sqlplan.CompileUpdate(r.dialect, update)
	if err != nil {
		return nil, err
	}
	plan := r.updatePlan(compiled, update)
	return plan, nil
}

// composeReplaceUpdate composes req over the row of key under s as the
// update Replace runs (composeReplace, composeUpdate), reported under
// OperationReplace, and judged (backend.UpdateRequest.Judged) when the
// body named members the replace does not write. The DefaultFuncs of the
// members it resets read the instant the update stamps from (WriteTime).
func (r *Core) composeReplaceUpdate(ctx context.Context, req *ReplaceRequest, key Key, s Scope, cfg UpdateConfig) (backend.UpdateRequest, error) {
	now := r.Cfg.Now()
	parsed, err := r.composeReplace(withWriteTime(ctx, now), req)
	if err != nil {
		return backend.UpdateRequest{}, err
	}
	update, _, err := r.composeUpdate(parsed, ByKey(key), s, cfg, now)
	if err != nil {
		return backend.UpdateRequest{}, err
	}
	update.Operation = OperationReplace
	update.Judged = update.Judged || len(req.held) > 0
	return update, nil
}

// composeReplace is req as the patch Update runs: its writes, then each
// member it resets (absentMembers), held to the server patch schema.
func (r *Core) composeReplace(ctx context.Context, req *ReplaceRequest) (*patch.ParsedPatch, error) {
	if req == nil || req.schema != r.PatchSchema {
		err := fmt.Errorf("quarry: %s: replace: %w", r.Table, ErrForeign)
		return nil, err
	}
	resets, resetting, err := r.absentMembers(ctx, req.resets)
	if err != nil {
		err = fmt.Errorf("quarry: %s: replace: %w", r.Table, err)
		return nil, err
	}
	_, err = req.options.hold(resetting)
	if err != nil {
		return nil, err
	}
	ops := slices.Concat(req.writes, resets)
	parsed, err := patch.NewParser(r.ServerPatchSchema, r.Cfg).ParseMembers(ops)
	return parsed, err
}

// absentMembers are the operations that reset resets, the members a
// replace body left out: a relation's memberships emptied, a column's
// value its default (Default, GeneratedDefault's DefaultFunc called with
// ctx) or NULL. A DefaultFunc that fails, or a default its field does not
// take, is the server's error, never the request's. The patch is those
// operations parsed, for a policy to judge.
func (r *Core) absentMembers(ctx context.Context, resets []resetMember) ([]patch.RawPatchOp, *patch.ParsedPatch, error) {
	ops := make([]patch.RawPatchOp, 0, len(resets))
	for _, m := range resets {
		value, err := r.resetValue(ctx, m.path)
		if err != nil {
			return nil, nil, err
		}
		ops = append(ops, patch.RawPatchOp{Op: replaceOp, Path: m.key, Value: value, HasValue: true})
	}
	parsed, err := patch.NewParser(r.ServerPatchSchema, r.Cfg).ParseMembers(ops)
	if err != nil {
		err = fmt.Errorf("a reset member is not a value its field takes: %s", err.Error())
		return nil, nil, err
	}
	return ops, parsed, nil
}

// resetValue is the value a replace resets the member of path ps to: no
// keys for a relation, else its column's default on replace, or NULL.
func (r *Core) resetValue(ctx context.Context, ps *patch.PathSchema) (any, error) {
	if ps.Relation != nil {
		return []any{}, nil
	}
	def, declared := r.writes.defaults[ps.SQLColumn]
	if !declared || !def.appliesOn(core.WriteReplace) {
		return nil, nil
	}
	if def.kind != defaultGenerated {
		return def.value, nil
	}
	fn := r.bindings.defaultFuncs[ps.SQLColumn]
	value, err := fn(ctx)
	if err != nil {
		err = fmt.Errorf("DefaultFunc of column %s: %w", ps.SQLColumn, err)
		return nil, err
	}
	return value, nil
}

// JudgeHeld refuses targets, a replace's row as it stands under its lock,
// when a member held, one the body named that the replace does not write,
// differs from the stored value (sameStoredValue), and from the one the replace
// is addressed by (HeldMember.addressed): E2092, naming the first in member
// order.
func (r *Core) JudgeHeld(held []HeldMember, targets RowSlice) error {
	for i := range targets.Len() {
		err := r.judgeRow(held, targets.at(i))
		if err != nil {
			return err
		}
	}
	return nil
}

// judgeRow is JudgeHeld of one row.
func (r *Core) judgeRow(held []HeldMember, row reflect.Value) error {
	for _, m := range held {
		stored, err := r.ColumnValue(row, m.column)
		if err != nil {
			return err
		}
		storedJSON, err := json.Marshal(stored)
		if err != nil {
			err = fmt.Errorf("quarry: %s: member %s: stored value: %w", r.Table, m.name, err)
			return err
		}
		sentJSON, err := json.Marshal(m.value)
		if err != nil {
			err = fmt.Errorf("quarry: %s: member %s: %w", r.Table, m.name, err)
			return err
		}
		same, err := sameStoredValue(r.columnTypeInfo(m.column), storedJSON, sentJSON)
		if err != nil {
			err = fmt.Errorf("quarry: %s: member %s: %w", r.Table, m.name, err)
			return err
		}
		if !same && m.addressed != nil {
			same, err = sameStoredValue(r.columnTypeInfo(m.column), m.addressed, sentJSON)
			if err != nil {
				err = fmt.Errorf("quarry: %s: member %s: the key's value: %w", r.Table, m.name, err)
				return err
			}
		}
		if same {
			continue
		}
		pointer := core.FormatPointer(m.name)
		if m.clears {
			refused := quarryerr.NewError(quarryerr.CodeOpNotAllowed, fmt.Sprintf("member %q is null, which clears the stored value, and its operations allow no remove", m.name),
				quarryerr.WithPath(pointer), quarryerr.WithField(m.name))
			return refused
		}
		refused := quarryerr.NewError(quarryerr.CodeStoredValueDiffers, fmt.Sprintf("member %q is not written by a replace, and its value is not the stored one", m.name),
			quarryerr.WithPath(pointer), quarryerr.WithField(m.name))
		return refused
	}
	return nil
}

// sameStoredValue reports whether sent, a replace body member's JSON, holds
// the value stored, the JSON a get answers for the member, of a column of
// type t: whether the two have one stored text (storedText), so 5.0 for an
// integer, a timestamp at the same instant, a UUID in either case or a
// document with its members in another order is the stored value. A sent
// value that is no JSON is not the stored one.
func sameStoredValue(t core.TypeInfo, stored, sent []byte) (bool, error) {
	storedValue, err := storedText(t, stored)
	if err != nil {
		err = fmt.Errorf("stored value: %w", err)
		return false, err
	}
	sentValue, err := storedText(t, sent)
	if err != nil {
		return false, nil
	}
	same := storedValue == sentValue
	return same, nil
}

// numberText is the JSON number literal data holds, as a number or as a
// string that spells one; false for any other value.
func numberText(data []byte) (string, bool) {
	text, ok := jsonScalar(data)
	if !ok || text == "" {
		return "", false
	}
	// A JSON number starts with a minus or a digit; json.Valid then holds
	// the rest of it to the grammar, which no literal true, null or string
	// passes from that start.
	start := text[0]
	numeric := start == '-' || ('0' <= start && start <= '9')
	if !numeric || !json.Valid([]byte(text)) {
		return "", false
	}
	return text, true
}

func jsonScalar(data []byte) (string, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var v any
	err := decoder.Decode(&v)
	if err != nil {
		return "", false
	}
	switch s := v.(type) {
	case string:
		return s, true
	case json.Number:
		text := s.String()
		return text, true
	}
	return "", false
}
