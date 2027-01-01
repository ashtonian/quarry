package filter

import (
	"fmt"

	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/filterbase"
	"github.com/ashtonian/quarry/quarryerr"
)

// Relation predicate limits: relations nest at most
// MaxRelationDepth deep (devices → commands → receipts), and one filter
// holds at most MaxRelationPredicates of them, nested ones included.
const (
	MaxRelationDepth      = 2
	MaxRelationPredicates = 8
)

// parseRelated parses `$some` / `$none` / `$every` / `$is` / `$is_not`:
// on a relation the value is the target's own filter, parsed against the
// target's schema; on an array, a filter or condition on one element.
func (p *FilterParser) parseRelated(field *FieldSchema, op FilterOperator, value any, depth int) (*FilterNode, error) {
	var node *FilterNode
	var err error
	switch {
	case field.IsScalarArray():
		node, err = p.parseScalarElements(field, op, value, depth)
	case field.Elements != nil && field.Relation == nil:
		node, err = p.parseElements(field, op, value, depth)
	default:
		node, err = p.parseRelationFilter(field, op, value, depth)
	}
	if err != nil {
		return nil, err
	}
	if op != OpEvery {
		return node, nil
	}
	quantified, err := every(node)
	return quantified, err
}

// parseRelationFilter parses a relation predicate whose value is the
// target's own filter. `$every` takes no key: "every related row has this
// key" and "this key is the only related row" both read it.
func (p *FilterParser) parseRelationFilter(field *FieldSchema, op FilterOperator, value any, depth int) (*FilterNode, error) {
	if field.Relation == nil || field.Related == nil {
		err := filterbase.UnresolvableRelation(field.ExternalName, "has no target resource to filter")
		return nil, err
	}
	err := p.nestRelation(field)
	if err != nil {
		return nil, err
	}
	obj, ok := value.(map[string]any)
	if !ok && op == OpEvery {
		err = filterbase.InvalidRelation(field.ExternalName, "takes a filter of its related rows with $every, not a key: name the key in that filter")
		return nil, err
	}
	if !ok {
		err = quarryerr.NewError(quarryerr.CodeInvalidJSON, fmt.Sprintf("$%s on '%s' requires the target's filter object", op, field.ExternalName),
			quarryerr.WithField(field.ExternalName))
		return nil, err
	}
	nested := &FilterParser{schema: field.Related, config: p.config, decoder: p.decoder, now: p.now, relDepth: p.relDepth + 1}
	child, err := nested.parseNode(obj, depth+1)
	if err != nil {
		return nil, err
	}
	resolved := op
	switch op {
	case OpIs:
		resolved = OpSome
	case OpIsNot:
		resolved = OpNone
	}
	node := &FilterNode{Field: field, Op: resolved}
	if child != nil {
		node.Children = []*FilterNode{child}
	}
	return node, nil
}

// every is the `$every` node parsed as node (OpEvery, its filter its one
// child) as the predicate it is: OpNone of OpIsNotTrue of the filter, no
// related row or element the filter is not true for. A row the filter is
// unknown on is a counterexample as one it is false on, which
// `$none: {$not: ...}` would not count. An empty filter holds for every
// row, so `$every: {}` would select every row and is refused, as an empty
// `$not` is.
func every(node *FilterNode) (*FilterNode, error) {
	if len(node.Children) == 0 {
		err := quarryerr.NewError(quarryerr.CodeInvalidJSON, fmt.Sprintf("$every on '%s' requires a non-empty filter", node.Field.ExternalName),
			quarryerr.WithField(node.Field.ExternalName))
		return nil, err
	}
	notTrue := &FilterNode{Op: OpIsNotTrue, Children: node.Children}
	quantified := &FilterNode{Field: node.Field, Op: OpNone, Children: []*FilterNode{notTrue}}
	return quantified, nil
}

// nestRelation refuses a relation predicate on field past MaxRelationDepth:
// one nests a level below the predicates enclosing this parser.
func (p *FilterParser) nestRelation(field *FieldSchema) error {
	if p.relDepth < MaxRelationDepth {
		return nil
	}
	err := quarryerr.NewError(quarryerr.CodeDepthExceeded, fmt.Sprintf("relation predicates nest at most %d deep", MaxRelationDepth),
		quarryerr.WithField(field.ExternalName))
	return err
}

// relatedShorthand is the request's key comparison on a relation as the
// predicate it abbreviates (RelatedShorthand), held to
// MaxRelationDepth as `$some` is: the predicate nests a level, however
// short its spelling.
func (p *FilterParser) relatedShorthand(n *FilterNode) (*FilterNode, error) {
	if n.Field != nil && n.Field.Relation != nil {
		err := p.nestRelation(n.Field)
		if err != nil {
			return nil, err
		}
	}
	shorthand, err := RelatedShorthand(n)
	return shorthand, err
}

// RelatedShorthand turns a key comparison on a relation with a target
// resource into the relation predicate it abbreviates: `x` / `$in` are
// `$some` with the target key equal to / among the values, `$ne` / `$nin`
// the matching `$none`, `$null: true` no visible related row and
// `$null: false` some. A relation compared by key alone is returned as is.
// The key is the one the relation names its target rows by
// (core.RelationSchema.NamedKey): within the scope's tenant, the target's
// key without its tenant column. One of several columns takes only the NULL
// tests: a comparison names one value.
func RelatedShorthand(n *FilterNode) (*FilterNode, error) {
	f := n.Field
	if f == nil || f.Relation == nil || f.Related == nil {
		return n, nil
	}
	switch n.Op {
	case OpNull:
		shorthand := &FilterNode{Field: f, Op: OpNone}
		return shorthand, nil
	case OpNotNull:
		shorthand := &FilterNode{Field: f, Op: OpSome}
		return shorthand, nil
	}
	named := f.Relation.NamedKey()
	if len(named) != 1 {
		err := filterbase.InvalidRelation(f.ExternalName, fmt.Sprintf("compares a key of several columns, which $%s cannot name; filter its target with $some", n.Op))
		return nil, err
	}
	key, err := relatedKeyField(f, named[0])
	if err != nil {
		return nil, err
	}
	switch n.Op {
	case OpEq, OpIn:
		shorthand := &FilterNode{Field: f, Op: OpSome, Children: []*FilterNode{{Field: key, Op: n.Op, Value: n.Value}}}
		return shorthand, nil
	case OpNe:
		shorthand := &FilterNode{Field: f, Op: OpNone, Children: []*FilterNode{{Field: key, Op: OpEq, Value: n.Value}}}
		return shorthand, nil
	case OpNin:
		shorthand := &FilterNode{Field: f, Op: OpNone, Children: []*FilterNode{{Field: key, Op: OpIn, Value: n.Value}}}
		return shorthand, nil
	}
	err = filterbase.InvalidRelation(f.ExternalName, fmt.Sprintf("does not compare its key with $%s", n.Op))
	return nil, err
}

// relatedKeyField is the field, in the target's schema, of the target key
// column TargetColumns[i] holds.
func relatedKeyField(f *FieldSchema, i int) (*FieldSchema, error) {
	rel := f.Relation
	if f.Related == nil {
		err := filterbase.UnresolvableRelation(f.ExternalName, "has no target resource to type its key")
		return nil, err
	}
	column := rel.TargetColumns[i]
	if rel.TargetTable != "" {
		column = rel.TargetKeys[i]
	}
	k, ok := f.Related.SystemFields[column]
	if ok {
		return k, nil
	}
	k, ok = f.Related.FieldByColumn(column)
	if ok {
		return k, nil
	}
	err := filterbase.UnresolvableRelation(f.ExternalName, fmt.Sprintf("has a target, %s, that declares no key field %q", rel.RelatedTable(), column))
	return nil, err
}

// parseElements parses `$some` / `$none` / `$every` on a JSON array
// document: the value is a filter on its element paths, held by one
// element.
func (p *FilterParser) parseElements(field *FieldSchema, op FilterOperator, value any, depth int) (*FilterNode, error) {
	obj, ok := value.(map[string]any)
	if !ok {
		err := quarryerr.NewError(quarryerr.CodeInvalidJSON, fmt.Sprintf("$%s on '%s' requires a filter of its element paths", op, field.ExternalName),
			quarryerr.WithField(field.ExternalName))
		return nil, err
	}
	nested := &FilterParser{schema: field.Elements, config: p.config, decoder: p.decoder, now: p.now, relDepth: p.relDepth}
	child, err := nested.parseNode(obj, depth+1)
	if err != nil {
		return nil, err
	}
	node := &FilterNode{Field: field, Op: op}
	if child != nil {
		node.Children = []*FilterNode{child}
	}
	return node, nil
}

// parseScalarElements parses `$some` / `$none` / `$every` on a scalar
// array: the value is a condition on one element (parseElementCondition);
// {} has none, and asks whether the array has an element.
func (p *FilterParser) parseScalarElements(field *FieldSchema, op FilterOperator, value any, depth int) (*FilterNode, error) {
	obj, ok := value.(map[string]any)
	if !ok {
		err := quarryerr.NewError(quarryerr.CodeInvalidJSON, fmt.Sprintf("$%s on '%s' requires a condition on its elements, such as {\"$in\": [...]}", op, field.ExternalName),
			quarryerr.WithField(field.ExternalName))
		return nil, err
	}
	child, err := p.parseElementCondition(ElementOf(field), obj, depth+1)
	if err != nil {
		return nil, err
	}
	node := &FilterNode{Field: field, Op: op}
	if child != nil {
		node.Children = []*FilterNode{child}
	}
	return node, nil
}

// parseElementCondition parses a condition on a scalar array's element:
// operators of the element type, applied to one element together, and
// $and / $or / $not of such conditions. Nil for {}.
func (p *FilterParser) parseElementCondition(elem *FieldSchema, obj map[string]any, depth int) (*FilterNode, error) {
	if depth > p.config.MaxDepth {
		err := quarryerr.NewError(quarryerr.CodeDepthExceeded, fmt.Sprintf("filter depth exceeds maximum %d", p.config.MaxDepth))
		return nil, err
	}
	var children []*FilterNode
	for _, key := range corebase.SortedKeys(obj) { // deterministic SQL text
		value := obj[key]
		var node *FilterNode
		var err error
		op, _ := parseOperator(key)
		switch op {
		case OpAnd, OpOr:
			node, err = p.parseElementLogical(elem, op, value, depth)
		case OpNot:
			inner, ok := value.(map[string]any)
			if !ok {
				err = quarryerr.NewError(quarryerr.CodeInvalidJSON, "$not requires an object value", quarryerr.WithField(elem.ExternalName))
				return nil, err
			}
			var child *FilterNode
			child, err = p.parseElementCondition(elem, inner, depth+1)
			if err == nil && child == nil {
				err = quarryerr.NewError(quarryerr.CodeInvalidJSON, "$not requires a non-empty object", quarryerr.WithField(elem.ExternalName))
			}
			node = &FilterNode{Op: OpNot, Children: []*FilterNode{child}}
		default:
			node, err = p.parseOperatorObject(elem, map[string]any{key: value}, depth)
		}
		if err != nil {
			return nil, err
		}
		children = append(children, node)
	}
	switch len(children) {
	case 0:
		return nil, nil
	case 1:
		elementCondition := children[0]
		return elementCondition, nil
	}
	elementCondition := &FilterNode{Op: OpAnd, Children: children}
	return elementCondition, nil
}

// parseElementLogical parses $and / $or over element conditions.
func (p *FilterParser) parseElementLogical(elem *FieldSchema, op FilterOperator, value any, depth int) (*FilterNode, error) {
	arr, ok := value.([]any)
	if !ok {
		err := quarryerr.NewError(quarryerr.CodeInvalidJSON, fmt.Sprintf("$%s requires an array value", op), quarryerr.WithField(elem.ExternalName))
		return nil, err
	}
	var children []*FilterNode
	for _, item := range arr {
		obj, ok := item.(map[string]any)
		if !ok {
			err := quarryerr.NewError(quarryerr.CodeInvalidJSON, fmt.Sprintf("$%s array items must be objects", op), quarryerr.WithField(elem.ExternalName))
			return nil, err
		}
		child, err := p.parseElementCondition(elem, obj, depth+1)
		if err != nil {
			return nil, err
		}
		if child != nil {
			children = append(children, child)
		}
	}
	if len(children) == 0 {
		err := quarryerr.NewError(quarryerr.CodeInvalidJSON, fmt.Sprintf("$%s requires at least one non-empty condition", op), quarryerr.WithField(elem.ExternalName))
		return nil, err
	}
	elementLogical := &FilterNode{Op: op, Children: children}
	return elementLogical, nil
}
