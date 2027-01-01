// Package patch provides JSON Patch (RFC 6902) and Merge Patch (RFC 7396)
// parsing with struct-tag-driven schema validation, composition into the update
// a store makes, and policy enforcement.
//
// # Struct Tags
//
// Patch schema generation is driven by struct tags. The following tags are
// recognized by [GeneratePatchSchema]:
//
//	quarry:"patch"           — include in patch schema
//	patch_ops:"replace,add" — allowed operations (add, remove, replace, move, copy, test, array_append)
//	enum:"active,inactive"  — restrict values to this set
//	db:"column_name"        — SQL column name for SET clause (default: snake_case of field name)
//
// The tag key for field names (default "json") and column names (default "db")
// can be changed via [core.WithFieldNameTag] and [core.WithColumnTag].
//
// A field promoted through an unexported embedded pointer is never patched:
// reflection can neither allocate that pointer nor point it at a copy, so
// generation refuses quarry:"patch" on it, and [Applier.CheckSchema] a path
// added by hand that reaches it.
//
// # Parsing
//
// [Parser] validates JSON Patch documents against a [PatchSchema]:
//
//	p := patch.NewParser(schema, nil)
//	parsed, err := p.Parse(body) // validates operations, pointers, nullability, values, enums
//
// [ParseMergePatch] handles RFC 7396 Merge Patch (plain JSON with null = remove):
//
//	parsed, err := patch.ParseMergePatch(body, schema, nil)
//
// Both refuse a patch at the first declared constraint it breaks. Under
// [WithFindings] they keep the broken constraints as [ParsedPatch.Findings]
// instead, and with them the members of a typed document the patch could
// leave as the document's type never writes them ([Finding].Member), for an
// application that judges the row the patch would leave; everything that
// writes or applies such a patch is [ErrUnjudged] until it is told the
// findings were judged ([WithFindingsJudged]).
//
// # Composition
//
// [ComposePatch] composes a [ParsedPatch] into the update it makes of a row,
// with the columns the server stamps and counts beside it: one change per
// column, what the stored row must hold for it to apply, and the relation
// memberships it changes. What no store writes (move, copy, test, an array's
// element) is refused, so a patch is refused alike whatever applies it:
//
//	update, err := patch.ComposePatch(parsed, patch.WithAutoTimestamp("updated_at"))
//
// patch renders no SQL and names no database. Package patchsql renders a
// [ComposedPatch] for a SQL dialect, and [ComposedPatch.Apply] applies one to
// the stored values of a row a store holds itself.
//
// # Policy Enforcement
//
// [ApplyPolicy] validates parsed patches against policy rules (forbidden
// paths, allowed/denied values, regex patterns, the policy's validators)
// and a request's own validators, which close over the application's
// identity of the caller. [NewPatchPolicyConstraints] checks every pattern when the policy
// is built: a token is a literal, * (one token) or ** (zero or more), so
// "/internal/**" forbids /internal and everything below it.
//
//	pc, err := patch.NewPatchPolicyConstraints(
//	    patch.ForbidPaths("/tenant_id", "/internal/**"),
//	    patch.ConstrainValues("/status", patch.ValueConstraint{AllowedValues: []any{"active", "inactive"}}),
//	)
//	err = patch.ApplyPolicy(parsed, pc, requestValidators...)
package patch
