package patch

import (
	"github.com/ashtonian/quarry/core"
)

// Input is a parsed patch or an encoded merge document awaiting schema validation.
type Input interface {
	prepare(*PatchSchema, *core.ParserConfig) (*ParsedPatch, error)
}

func (p *ParsedPatch) prepare(_ *PatchSchema, _ *core.ParserConfig) (*ParsedPatch, error) {
	return p, nil
}

// mergeBody is a merge document encoded from a Go value, or why it has none.
type mergeBody struct {
	data []byte
	err  error
}

func (m mergeBody) prepare(s *PatchSchema, cfg *core.ParserConfig) (*ParsedPatch, error) {
	_, located := unfitOf(m.err)
	if located {
		err := operationFailures(invalidValue(m.err), PatchOpReplace, "", position{})
		return nil, err
	}
	if m.err != nil {
		return nil, m.err
	}
	p, err := ParseMergePatch(m.data, s, cfg)
	return p, err
}

// Prepare validates a merge body or returns an already parsed patch. The caller
// must check ownership of the parsed result against its permitted schemas.
func Prepare(body Input, s *PatchSchema, cfg *core.ParserConfig) (*ParsedPatch, error) {
	if body == nil {
		return nil, nil
	}
	p, err := body.prepare(s, cfg)
	return p, err
}

// Merge encodes a Go merge-patch value once. Validation uses the destination's
// schema. A text of value that is not valid UTF-8, at any depth and member names
// included, is E2077 at its member, as [ParseMergePatchMap] refuses it. What
// takes the input returns that error, or the one of a value that has no JSON
// form, and writes nothing.
func Merge(value any) Input {
	data, err := encodeJSON(value)
	body := mergeBody{data: data, err: err}
	return body
}
