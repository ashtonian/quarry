package filter

import (
	"github.com/ashtonian/quarry/core"
)

// PolicyEq admits the rows whose field equals v.
func PolicyEq(field string, v any) *PolicyConstraints {
	policy := comparison(field, OpEq, v)
	return policy
}

// PolicyNe admits the rows whose field holds a value other than v. A NULL is
// not one.
func PolicyNe(field string, v any) *PolicyConstraints {
	policy := comparison(field, OpNe, v)
	return policy
}

// PolicyGt admits the rows whose field is over v.
func PolicyGt(field string, v any) *PolicyConstraints {
	policy := comparison(field, OpGt, v)
	return policy
}

// PolicyGte admits the rows whose field is v or over it.
func PolicyGte(field string, v any) *PolicyConstraints {
	policy := comparison(field, OpGte, v)
	return policy
}

// PolicyLt admits the rows whose field is under v.
func PolicyLt(field string, v any) *PolicyConstraints {
	policy := comparison(field, OpLt, v)
	return policy
}

// PolicyLte admits the rows whose field is v or under it.
func PolicyLte(field string, v any) *PolicyConstraints {
	policy := comparison(field, OpLte, v)
	return policy
}

// PolicyIn admits the rows whose field is one of vs; none admits no row. On
// a relation it admits those related to a row whose key is one of vs.
func PolicyIn[T any](field string, vs []T) *PolicyConstraints {
	policy := comparison(field, OpIn, vs)
	return policy
}

// PolicyNin admits the rows whose field holds a value that is none of vs. On
// a relation it admits those related to no row whose key is one of vs.
func PolicyNin[T any](field string, vs []T) *PolicyConstraints {
	policy := comparison(field, OpNin, vs)
	return policy
}

// PolicyLike admits the rows whose field matches pattern, in which % is any
// text and _ any one character.
func PolicyLike(field, pattern string) *PolicyConstraints {
	policy := comparison(field, OpLike, pattern)
	return policy
}

// PolicyILike is PolicyLike whatever the case of either text.
func PolicyILike(field, pattern string) *PolicyConstraints {
	policy := comparison(field, OpILike, pattern)
	return policy
}

// PolicyNull admits the rows whose field is NULL.
func PolicyNull(field string) *PolicyConstraints {
	policy := comparison(field, OpNull, nil)
	return policy
}

// PolicyNotNull admits the rows whose field holds a value.
func PolicyNotNull(field string) *PolicyConstraints {
	policy := comparison(field, OpNotNull, nil)
	return policy
}

// PolicyContains admits the rows whose field contains v: a document the
// members of v, an array every element of v, or v where it is one value, and
// a text the text v.
func PolicyContains(field string, v any) *PolicyConstraints {
	policy := comparison(field, OpContains, v)
	return policy
}

// PolicyHasKey admits the rows whose document field has the member key.
func PolicyHasKey(field, key string) *PolicyConstraints {
	policy := comparison(field, OpHasKey, key)
	return policy
}

// PolicySome admits the rows whose array field has an element equal to v.
func PolicySome(field string, v any) *PolicyConstraints {
	policy := comparison(field, OpSome, v)
	return policy
}

// PolicyNone admits the rows whose array field has no element equal to v, an
// empty or a NULL array among them.
func PolicyNone(field string, v any) *PolicyConstraints {
	policy := comparison(field, OpNone, v)
	return policy
}

// PolicyEvery admits the rows whose array field has no element that differs
// from v, an empty or a NULL array among them.
func PolicyEvery(field string, v any) *PolicyConstraints {
	policy := comparison(field, OpEvery, v)
	return policy
}

// PolicyNear admits the rows whose geographic field is within a distance of a
// point.
func PolicyNear(field string, near *GeoDistance) *PolicyConstraints {
	policy := comparison(field, OpNear, near)
	return policy
}

// GeoArea is an area a geographic field is compared with: a box or a polygon.
type GeoArea interface {
	*GeoBoundingBox | *GeoPolygon
}

// PolicyWithin admits the rows whose geographic field lies within area, its
// boundary included.
func PolicyWithin[A GeoArea](field string, area A) *PolicyConstraints {
	policy := comparison(field, OpWithin, area)
	return policy
}

// PolicyIntersects admits the rows whose geographic field intersects area.
func PolicyIntersects[A GeoArea](field string, area A) *PolicyConstraints {
	policy := comparison(field, OpIntersects, area)
	return policy
}

// PolicyNumber admits the rows whose document field holds under key a number
// that compares with v as op says, OpGt, OpGte, OpLt or OpLte
// (PolicyConstraint.Key).
func PolicyNumber(field, key string, op FilterOperator, v any) *PolicyConstraints {
	policy := policyOf(&PolicyConstraint{Field: field, Key: key, Operator: op, Value: v})
	return policy
}

// PolicyMember admits the rows whose field is among the values l projects.
func PolicyMember(field string, l *Lookup) *PolicyConstraints {
	policy := policyOf(&PolicyConstraint{Field: field, Member: l})
	return policy
}

// PolicyKeyEq admits the rows whose fields, together, equal key, a value per
// field in their order.
func PolicyKeyEq(fields []string, key core.Key) *PolicyConstraints {
	policy := policyOf(&PolicyConstraint{Fields: fields, Operator: OpEq, Value: key})
	return policy
}

// PolicyKeyIn admits the rows whose fields, together, equal one of keys;
// none admits no row.
func PolicyKeyIn(fields []string, keys []core.Key) *PolicyConstraints {
	policy := policyOf(&PolicyConstraint{Fields: fields, Operator: OpIn, Value: keys})
	return policy
}

// PolicyKeyMember admits the rows whose fields, together, are among the keys
// l projects (Lookup.ProjectKey, of as many columns).
func PolicyKeyMember(fields []string, l *Lookup) *PolicyConstraints {
	policy := policyOf(&PolicyConstraint{Fields: fields, Member: l})
	return policy
}

// PolicySQL admits the rows the SQL condition holds for, its placeholders $1
// to $N the args in order (PolicyConstraint.RawSQL).
func PolicySQL(condition string, args ...any) *PolicyConstraints {
	policy := policyOf(&PolicyConstraint{RawSQL: condition, RawArgs: args})
	return policy
}

// PolicyAll admits the rows every policy admits. One that constrains nothing
// (IsEmpty) is dropped, and so PolicyAll of none constrains nothing.
func PolicyAll(policies ...*PolicyConstraints) *PolicyConstraints {
	policy := &PolicyConstraints{And: policies}
	return policy
}

// PolicyAny admits the rows at least one policy admits. PolicyAny of none
// admits no row, so that a policy built from a caller's grants gives one
// without any nothing. One that constrains nothing (IsEmpty) is dropped from
// beside others: it widens nothing.
func PolicyAny(policies ...*PolicyConstraints) *PolicyConstraints {
	if len(policies) == 0 {
		none := policyOf(UnknownConstraint())
		return none
	}
	policy := &PolicyConstraints{Or: policies}
	return policy
}

// PolicyNot admits the rows policy does not hold for. A row it is unknown
// for, such as one whose compared field is NULL, is not admitted either. A
// policy that constrains nothing cannot be negated: one that does so does
// not compile (ErrPolicyInvalid).
func PolicyNot(policy *PolicyConstraints) *PolicyConstraints {
	negated := &PolicyConstraints{Not: true, And: []*PolicyConstraints{policy}}
	return negated
}

func comparison(field string, op FilterOperator, v any) *PolicyConstraints {
	policy := policyOf(&PolicyConstraint{Field: field, Operator: op, Value: v})
	return policy
}

// policyOf is the policy of one constraint.
func policyOf(c *PolicyConstraint) *PolicyConstraints {
	policy := &PolicyConstraints{Constraints: []*PolicyConstraint{c}}
	return policy
}
