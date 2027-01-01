package engine

import (
	"fmt"

	"github.com/ashtonian/quarry/patch"
)

// ParsePatch validates and parses a JSON Patch document.
func (a *Resource) ParsePatch(body []byte, opts ...PatchOption) (*patch.ParsedPatch, error) {
	r := a.Core
	cfg := newPatchOptConfig(opts)
	parsed, err := patch.NewParser(r.PatchSchema, r.Cfg, cfg.parse...).Parse(body)
	if err != nil {
		return nil, err
	}
	held, err := cfg.hold(parsed)
	return held, err
}

// ParseMergePatch validates and parses a JSON Merge Patch (RFC 7396) body.
func (a *Resource) ParseMergePatch(body []byte, opts ...PatchOption) (*patch.ParsedPatch, error) {
	r := a.Core
	cfg := newPatchOptConfig(opts)
	parsed, err := patch.ParseMergePatch(body, r.PatchSchema, r.Cfg, cfg.parse...)
	if err != nil {
		return nil, err
	}
	held, err := cfg.hold(parsed)
	return held, err
}

// MergePatchMap validates a JSON Merge Patch given as a map.
func (a *Resource) MergePatchMap(m map[string]any, opts ...PatchOption) (*patch.ParsedPatch, error) {
	r := a.Core
	cfg := newPatchOptConfig(opts)
	parsed, err := patch.ParseMergePatchMap(m, r.PatchSchema, r.Cfg, cfg.parse...)
	if err != nil {
		return nil, err
	}
	held, err := cfg.hold(parsed)
	return held, err
}

// ServerMergePatchMap is MergePatchMap for a write the server makes.
func (a *Resource) ServerMergePatchMap(m map[string]any) (*patch.ParsedPatch, error) {
	r := a.Core
	parsed, err := patch.ParseMergePatchMap(m, r.ServerPatchSchema, r.Cfg)
	return parsed, err
}

// ServerPatchMap is a patch the server makes of values, each written whole.
func (a *Resource) ServerPatchMap(values map[string]any) (*patch.ParsedPatch, error) {
	r := a.Core
	parsed, err := patch.ParsePatchMembers(values, r.ServerPatchSchema, r.Cfg)
	return parsed, err
}

// ValidateOperations validates JSON Patch operations built in code.
func (a *Resource) ValidateOperations(ops []patch.RawPatchOp, opts ...PatchOption) (*patch.ParsedPatch, error) {
	r := a.Core
	cfg := newPatchOptConfig(opts)
	parsed, err := patch.NewParser(r.PatchSchema, r.Cfg, cfg.parse...).ParseOps(ops)
	if err != nil {
		return nil, err
	}
	held, err := cfg.hold(parsed)
	return held, err
}

// ValidateServerOperations is ValidateOperations for the server's writes.
func (a *Resource) ValidateServerOperations(ops []patch.RawPatchOp) (*patch.ParsedPatch, error) {
	r := a.Core
	validateServerOperations, err := patch.NewParser(r.ServerPatchSchema, r.Cfg).ParseOps(ops)
	return validateServerOperations, err
}

// applyPatchOptions holds parsed, a create's, replace's or merge's
// operations, to opts. Their bodies are parsed without WithPatchFindings'
// findings, which only an update's Judge decides.
func applyPatchOptions(parsed *patch.ParsedPatch, opts []PatchOption) (*patch.ParsedPatch, error) {
	cfg := newPatchOptConfig(opts)
	held, err := cfg.hold(parsed)
	return held, err
}

// ParseServerMergePatch parses a JSON Merge Patch the server itself writes.
func (a *Resource) ParseServerMergePatch(body []byte) (*patch.ParsedPatch, error) {
	r := a.Core
	serverMergePatch, err := patch.ParseMergePatch(body, r.ServerPatchSchema, r.Cfg)
	return serverMergePatch, err
}

// OwnsPatch refuses a patch neither of the resource's patch schemas
// validated. A WithPaths view shares its base's patch schemas, so each
// accepts the other's patches.
func (r *Core) OwnsPatch(p *patch.ParsedPatch, role string) error {
	if p.ParsedFor(r.PatchSchema) || p.ParsedFor(r.ServerPatchSchema) {
		return nil
	}
	err := fmt.Errorf("quarry: %s: %s: %w", r.Table, role, ErrForeign)
	return err
}

// PatchOption configures a patch or create body's parse.
type PatchOption func(*patchOptConfig)

type patchOptConfig struct {
	policy     *patch.PatchPolicyConstraints
	validators []patch.PatchValidator
	// parse are the options of the patch's parse (WithPatchFindings).
	parse []patch.ParseOption
}

// newPatchOptConfig is opts applied in order.
func newPatchOptConfig(opts []PatchOption) patchOptConfig {
	var cfg patchOptConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	return cfg
}

// hold is parsed, refused where it breaks the policy or a validator.
func (c patchOptConfig) hold(parsed *patch.ParsedPatch) (*patch.ParsedPatch, error) {
	err := patch.ApplyPolicy(parsed, c.policy, c.validators...)
	if err != nil {
		return nil, err
	}
	return parsed, nil
}

// WithPatchFindings keeps the declared constraints a patch breaks.
func WithPatchFindings() PatchOption {
	patchOption := func(c *patchOptConfig) { c.parse = append(c.parse, patch.WithFindings()) }
	return patchOption
}

// WithPatchConstraints holds the parsed operations to pc.
func WithPatchConstraints(pc *patch.PatchPolicyConstraints) PatchOption {
	patchOption := func(c *patchOptConfig) { c.policy = pc }
	return patchOption
}

// WithPatchValidators holds every parsed operation to validators.
func WithPatchValidators(validators ...patch.PatchValidator) PatchOption {
	patchOption := func(c *patchOptConfig) { c.validators = append(c.validators, validators...) }
	return patchOption
}

// Merge supplies an application merge-patch struct to Update or BuildUpdate,
// which refuse text in it that is not valid UTF-8.
func Merge(value any) patch.Input {
	input := patch.Merge(value)
	return input
}
