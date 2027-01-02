package patch

import (
	"errors"
	"fmt"
	"maps"
	"reflect"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/reqbody"
	"github.com/ashtonian/quarry/quarryerr"
)

// ParseMergePatch parses a JSON Merge Patch (RFC 7396) body into a
// ParsedPatch, under opts.
func ParseMergePatch(body []byte, schema *PatchSchema, config *core.ParserConfig, opts ...ParseOption) (*ParsedPatch, error) {
	if schema == nil {
		return nil, errNoSchema
	}
	config = config.Effective()

	if config.MaxInputSize > 0 && len(body) > config.MaxInputSize {
		err := reqbody.TooLarge("patch", config.MaxInputSize)
		return nil, err
	}

	var raw map[string]any
	decoder := config.Decoder()
	err := decoder.Decode(body, &raw)
	if err != nil {
		err = reqbody.Undecoded(decoder, body, "a JSON Merge Patch is a JSON object", err)
		return nil, err
	}
	mergePatch, err := ParseMergePatchMap(raw, schema, config, opts...)
	return mergePatch, err
}

// ParseMergePatchMap is ParseMergePatch for a merge patch already decoded,
// or built by the server: a nested map merges into a document member, any
// other value — a Go value of the path's type included (time.Time,
// uuid.UUID, a struct) — replaces, as a map does where the document's type
// codes itself as JSON (core.CustomJSON), and null removes or clears. Null is
// whatever encoding/json writes as null: nil, or a nil pointer, map or
// slice. It avoids the JSON round trip of building a body only to parse it
// again.
func ParseMergePatchMap(raw map[string]any, schema *PatchSchema, config *core.ParserConfig, opts ...ParseOption) (*ParsedPatch, error) {
	mergePatch, err := parseMergeMap(raw, schema, config, newParseConfig(opts))
	return mergePatch, err
}

// parseMergeMap is ParseMergePatchMap of raw, parsed under cfg.
func parseMergeMap(raw map[string]any, schema *PatchSchema, config *core.ParserConfig, cfg parseConfig) (*ParsedPatch, error) {
	if schema == nil {
		return nil, errNoSchema
	}
	config = config.Effective()
	if raw == nil {
		err := quarryerr.NewError(quarryerr.CodeInvalidJSON, "resource merge patch must be an object")
		return nil, err
	}
	raw, _, err := jsonNulls(raw, config.MaxDepth)
	if err != nil {
		tooDeep := quarryerr.NewError(quarryerr.CodeDepthExceeded, fmt.Sprintf("merge patch nests more than %d levels deep", config.MaxDepth),
			quarryerr.WithCause(err))
		return nil, tooDeep
	}
	checker := newValueChecker(schema, config)

	// Bound the patch like the equivalent JSON Patch: a member nested d
	// objects deep is a d-segment pointer (MaxDepth), and every top-level
	// member and every nested object that merges is one operation
	// (MaxOperations). The second bound is what keeps the compiled SQL and
	// its arguments in proportion: scalar members of one object bind as one
	// value however many there are.
	ops, depth := mergeShape(raw, 1)
	if depth > config.MaxDepth {
		err = quarryerr.NewError(quarryerr.CodeDepthExceeded, fmt.Sprintf("merge patch nests %d levels deep; maximum is %d", depth, config.MaxDepth))
		return nil, err
	}
	if schema.MaxOperations > 0 && ops > schema.MaxOperations {
		err = quarryerr.NewError(quarryerr.CodeTooManyOps, fmt.Sprintf("too many operations: %d exceeds maximum %d", ops, schema.MaxOperations))
		return nil, err
	}

	result := &ParsedPatch{operations: make([]*PatchOperation, 0, len(raw)), schema: schema}

	// Sorted walk: map order would make the operation list — and so the SQL
	// SET clause and apply order — vary run to run.
	var failures operationErrors
	for i, key := range corebase.SortedKeys(raw) {
		operation, findings, memberErr := validateMergeMember(schema, checker, key, raw[key], cfg, i)
		if memberErr != nil {
			failures.refuse(memberErr)
			continue
		}
		result.operations = append(result.operations, operation)
		result.findings = append(result.findings, findings...)
		failures.keep(findings)
	}
	err = failures.refusal()
	if err != nil {
		return nil, err
	}

	result.affected = affectedPaths(result.operations)

	return result, nil
}

// validateMergeMember validates value as the member key of a merge patch
// and returns the operation it is, the index-th, with the findings cfg
// keeps of it.
func validateMergeMember(schema *PatchSchema, checker valueChecker, key string, value any, cfg parseConfig, index int) (*PatchOperation, []Finding, error) {
	path := core.FormatPointer(key)
	err := corevalue.CheckText(key)
	var pathSchema *PathSchema
	if err == nil {
		pathSchema, err = matchPath(schema, path)
	}
	if err != nil {
		err = quarryerr.NewError(quarryerr.CodePatchFieldNotFound, fmt.Sprintf("path '%s': %v", path, err),
			quarryerr.WithPath(path), quarryerr.WithCause(err))
		return nil, nil, err
	}
	// RFC 7396: null removes the member, any other value replaces it, and
	// only an object in the patch merges. A Go value normalizes to an object
	// too (a struct) but replaces the member whole, as an object does whose
	// type codes itself (codesItself).
	op := PatchOpReplace
	written := columnValue(pathSchema, normalizeNilPointer(value), 1)
	if written == nil && pathSchema.Relation == nil {
		op = PatchOpRemove
	}
	_, object := value.(map[string]any)
	merges := object && !codesItself(pathSchema.GoType)
	sent := value
	value, wholes, failures := checker.check(pathSchema, op, value, 1, true, operationPatch)
	// A member has no index its client wrote: its path names it.
	var named position
	if cfg.refuses(pathSchema, op, failures) {
		err = operationFailures(failures, op, path, named)
		return nil, nil, err
	}
	findings := findingsOf(failures, index, op, path, named)
	mergeMember := &PatchOperation{Op: op, Path: path, tokens: []string{key}, Value: value, Schema: pathSchema, Merge: merges, absent: wholes.absent, replaced: wholes.replaced}
	merged, object := value.(map[string]any)
	if merges && object && pathSchema.GoType != nil {
		mergeMember.emptiable = mergeEmptiable(pathSchema.GoType, merged, nil)
	}
	if merges && mergeWritesWhole(pathSchema) {
		var refused []stepFailure
		// From the object sent: the normalized one fills what it writes
		// whole with zero values where a whole write resolves it.
		mergeMember.mergedWhole, refused, err = mergedWhole(pathSchema, sent)
		if err != nil {
			err = operationFailures(invalidValue(err), op, path, named)
			return nil, nil, err
		}
		if len(refused) > 0 {
			mergeMember.wholeRefusal = wholeRefusal(refused[0], op, path)
		}
	}
	return mergeMember, findings, nil
}

// noDocument is why a merge writes its object whole where its column holds
// none.
const noDocument = "the field holds no document, so the merge writes its object whole"

// noObject is why a merge writes its object at member, a pointer's tokens
// below its field, whole where the document holds none.
func noObject(member []string) string {
	reason := fmt.Sprintf("the document holds no object at %s, so the merge writes it whole", core.FormatPointer(member...))
	return reason
}

// wholeRefusal is failure, of the merged object a merge, op of path, writes
// whole where its column holds no object (mergedWhole), as the update that
// meets such a column fails: the parse cannot tell whether it will, and a
// merge into a stored document leaves the members it does not name as
// they are. A Precondition carries one refusal, so it is the first of the
// object's.
func wholeRefusal(failure stepFailure, op PatchOp, path string) *quarryerr.Error {
	failure.cause = fmt.Errorf("%s: %w", noDocument, failure.cause)
	refusal := operationFailure(failure, op, path, position{})
	return refusal
}

// jsonNulls returns obj with each member encoding/json writes as null — a
// nil pointer, map or slice — as nil, in nested objects too, and whether it
// replaced any. obj itself is returned, never modified, when none is there.
// An object nested more than limit levels below obj, as every level of a
// map that holds itself is, is refused (errNestedTooDeep): mergeShape,
// which bounds the patch's depth, walks only a patch this one has.
func jsonNulls(obj map[string]any, limit int) (map[string]any, bool, error) {
	if limit < 0 {
		return nil, false, errNestedTooDeep
	}
	var out map[string]any
	for k, v := range obj {
		var n any
		switch tv := v.(type) {
		case nil:
			continue
		case map[string]any:
			if tv != nil {
				nested, changed, err := jsonNulls(tv, limit-1)
				if err != nil {
					return nil, false, err
				}
				if !changed {
					continue
				}
				n = nested
			}
		default:
			rv := reflect.ValueOf(v)
			kind := rv.Kind()
			switch kind {
			case reflect.Pointer, reflect.Map, reflect.Slice:
				if !rv.IsNil() {
					continue
				}
			default:
				continue
			}
		}
		if out == nil {
			out = maps.Clone(obj)
		}
		out[k] = n
	}
	if out == nil {
		return obj, false, nil
	}
	return out, true, nil
}

// errNestedTooDeep is jsonNulls' refusal of an object nested past its limit.
var errNestedTooDeep = errors.New("object nested past the depth limit")

// mergeShape returns the operations a merge object at depth costs — each of
// its members at the top level, and below that each member that is itself
// an object — and the depth of its deepest member. Arrays replace whole, so
// objects inside them do not merge and are not counted.
func mergeShape(obj map[string]any, depth int) (ops, deepest int) {
	deepest = depth
	for _, v := range obj {
		nested, isObject := v.(map[string]any)
		if depth == 1 || isObject {
			ops++
		}
		if !isObject {
			continue
		}
		subOps, subDepth := mergeShape(nested, depth+1)
		ops += subOps
		deepest = max(deepest, subDepth)
	}
	if len(obj) == 0 {
		deepest = depth - 1
	}
	return ops, deepest
}
