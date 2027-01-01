package quarry

import (
	"io"
	"reflect"

	"github.com/ashtonian/quarry/internal/engine"
	"github.com/ashtonian/quarry/patch"
)

// The patch media types ParsePatchRequest reads.
const (
	// MediaTypeMergePatch is a JSON Merge Patch (RFC 7396).
	MediaTypeMergePatch = engine.MediaTypeMergePatch
	// MediaTypeJSONPatch is a JSON Patch (RFC 6902).
	MediaTypeJSONPatch = engine.MediaTypeJSONPatch
)

// ParsePatchRequest validates a patch request: the value of its
// Content-Type header and its body, as a transport hands them over
// (exchange's update routes read a patch with it). The media type names
// the grammar: MediaTypeMergePatch, or
// application/json as clients send by default, is a JSON Merge Patch
// (ParseMergePatch), and MediaTypeJSONPatch a JSON Patch (ParsePatch). Any
// other media type, or none, is E2123, so a body is never read in a grammar
// its sender did not name.
//
// The body is read no further than its limit (core.ParserConfig's
// PatchBodyLimit): MaxInputSize, the size the patch parsers hold a body to,
// or 1 MiB when MaxInputSize is unlimited, and a longer one is E2136. A
// read that fails is a *quarryerr.BodyReadError.
func (t *Table) ParsePatchRequest(contentType string, body io.Reader, opts ...PatchOption) (*patch.ParsedPatch, error) {
	parsedPatch, err := engine.Of(t).ParsePatchRequest(contentType, body, opts...)
	return parsedPatch, err
}

// ParsePatch validates and parses a JSON Patch document.
func (t *Table) ParsePatch(body []byte, opts ...PatchOption) (*patch.ParsedPatch, error) {
	parsedPatch, err := engine.Of(t).ParsePatch(body, opts...)
	return parsedPatch, err
}

// ParseMergePatch validates and parses a JSON Merge Patch (RFC 7396) body.
func (t *Table) ParseMergePatch(body []byte, opts ...PatchOption) (*patch.ParsedPatch, error) {
	parsedPatch, err := engine.Of(t).ParseMergePatch(body, opts...)
	return parsedPatch, err
}

// MergePatchMap validates a JSON Merge Patch given as a map — decoded
// elsewhere, or built in code — exactly as ParseMergePatch validates its
// body: a nested map merges, any other value (a Go value of the path's type
// included) replaces, nil removes. No JSON round trip.
func (t *Table) MergePatchMap(m map[string]any, opts ...PatchOption) (*patch.ParsedPatch, error) {
	parsedPatch, err := engine.Of(t).MergePatchMap(m, opts...)
	return parsedPatch, err
}

// ServerMergePatchMap is MergePatchMap for a write the server makes, which
// may also set the `quarry:"server"` fields (ParseServerMergePatch).
func (t *Table) ServerMergePatchMap(m map[string]any) (*patch.ParsedPatch, error) {
	parsedPatch, err := engine.Of(t).ServerMergePatchMap(m)
	return parsedPatch, err
}

// ServerPatchMap is a patch the server makes of values, members by their
// JSON names, each written whole: a map[string]any replaces the document its
// field holds, nested maps included, where ServerMergePatchMap merges it into
// that document. nil clears the field, as a patch's null does (NULL, or a map
// field's {}), or ends a relation's memberships. A
// member left out is left as it is. It may set the `quarry:"server"` fields,
// and each value is held to what a replace of its field in a JSON Patch is
// (ValidateServerOperations).
func (t *Table) ServerPatchMap(values map[string]any) (*patch.ParsedPatch, error) {
	parsedPatch, err := engine.Of(t).ServerPatchMap(values)
	return parsedPatch, err
}

// ValidateOperations validates JSON Patch operations built in code against
// the patch schema, as ParsePatch validates a body: paths, operations,
// value types, limits. Use it instead of assembling a ParsedPatch by hand.
func (t *Table) ValidateOperations(ops []patch.RawPatchOp, opts ...PatchOption) (*patch.ParsedPatch, error) {
	parsedPatch, err := engine.Of(t).ValidateOperations(ops, opts...)
	return parsedPatch, err
}

// ValidateServerOperations is ValidateOperations for a write the server
// makes, against the server patch schema.
func (t *Table) ValidateServerOperations(ops []patch.RawPatchOp) (*patch.ParsedPatch, error) {
	parsedPatch, err := engine.Of(t).ValidateServerOperations(ops)
	return parsedPatch, err
}

// ParseServerMergePatch parses a JSON Merge Patch the server itself writes:
// it may also set the `quarry:"server"` fields — columns only the server
// sets, such as a rotated credential's fingerprint. Never pass it a request
// body; ParseMergePatch is the request path. The result applies through the
// same repositories, ApplyValidatedPatch included.
func (t *Table) ParseServerMergePatch(body []byte) (*patch.ParsedPatch, error) {
	parsedPatch, err := engine.Of(t).ParseServerMergePatch(body)
	return parsedPatch, err
}

// ApplyValidatedPatch applies an already-parsed patch to target and returns
// the patched value, never mutating target (patch.Applier). A patch this
// resource did not parse, by hand or against another schema, is ErrForeign,
// and one with findings (WithPatchFindings) ErrUnjudged.
func (r *Resource[T]) ApplyValidatedPatch(parsed *patch.ParsedPatch, target T) (T, error) {
	var zero T
	c := engine.Of(r.table).Core
	err := c.OwnsPatch(parsed, "patch")
	if err != nil {
		return zero, err
	}
	out := target
	err = c.RowApplier.ApplyParsed(parsed, reflect.ValueOf(&out).Elem())
	if err != nil {
		return zero, err
	}
	return out, nil
}

// ApplyPatch validates a JSON Patch document and applies it to a struct.
func (r *Resource[T]) ApplyPatch(body []byte, target T, opts ...PatchOption) (T, error) {
	var zero T
	parsed, err := r.table.ParsePatch(body, opts...)
	if err != nil {
		return zero, err
	}
	applyPatch, err := r.ApplyValidatedPatch(parsed, target)
	return applyPatch, err
}

// PatchOption configures a patch or create body's parse: the policy and
// the request's validators it is held to (patch.ApplyPolicy).
type PatchOption = engine.PatchOption

// WithPatchFindings keeps the declared constraints a patch breaks (an enum,
// a bound, an element count, a null for a column that holds none), and the
// members of a typed document it could leave as the document's type never
// writes them (patch.Finding.Member), as the patch's findings
// (patch.ParsedPatch.Findings) rather than refuse the body, so that the
// function of the update's Judge option is the one judge of the row it would
// leave. Everything else a parse refuses it still refuses, with the same
// error: the grammar, an unknown member, an operation a field does not
// allow, a value of another type, and the policy and validators of the other
// options (patch.WithFindings).
//
// A patch with findings is written by an update with Judge alone: any
// other write, ApplyValidatedPatch and a build are ErrUnjudged. The option
// changes a patch's parse, not a create's or replace's, whose bodies are
// refused as ever.
func WithPatchFindings() PatchOption {
	option := engine.WithPatchFindings()
	return option
}

// WithPatchConstraints holds the parsed operations to pc: its forbidden
// paths, value constraints and validators. A replace's operations include
// the resets of the members its body leaves out (Table.ParseReplace). A later
// WithPatchConstraints replaces an earlier one.
func WithPatchConstraints(pc *patch.PatchPolicyConstraints) PatchOption {
	option := engine.WithPatchConstraints(pc)
	return option
}

// WithPatchValidators holds every parsed operation to validators, after
// the policy's own (WithPatchConstraints): a request's checks, each
// closing over the application's identity of the caller. Repeated, it
// adds to the validators in order. A nil validator fails the parse as a
// server error.
func WithPatchValidators(validators ...patch.PatchValidator) PatchOption {
	option := engine.WithPatchValidators(validators...)
	return option
}

// Merge supplies an application merge-patch struct to Update or
// quarryplan.Update, which parses it and refuses the constraints it breaks:
// parse it first (MergePatchMap with WithPatchFindings) to leave them to
// Judge. A text in value that is not valid UTF-8 is refused with E2077 at its
// member, and nothing is written.
func Merge(value any) patch.Input {
	input := engine.Merge(value)
	return input
}
