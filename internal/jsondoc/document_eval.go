package jsondoc

import (
	"github.com/ashtonian/quarry/core/corevalue"
)

// Equal is corevalue.JSONEqual of entry i and lit, a decoded document.
func Equal(d *Document, i uint32, lit any) bool {
	n, ok := Entry(d, i)
	kind := nodeNull
	if ok {
		kind = n.Kind
	}
	switch x := lit.(type) {
	case map[string]any:
		if kind != nodeObject || int(n.N) != len(x) {
			return false
		}
		for k, v := range x {
			m, found := d.member(i, k)
			if !found || !Equal(d, m, v) {
				return false
			}
		}
		return true
	case []any:
		if kind != NodeArray || int(n.N) != len(x) {
			return false
		}
		for j, v := range x {
			if !Equal(d, n.At+uint32(j), v) {
				return false
			}
		}
		return true
	case string:
		equal := kind == nodeString && d.str(n) == x
		return equal
	case bool:
		equal := kind == nodeTrue && x || kind == nodeFalse && !x
		return equal
	case nil:
		equal := kind == nodeNull
		return equal
	}
	if kind != nodeNumber {
		return false
	}
	c, comparable := corevalue.CompareNumbers(n.number(), lit)
	equal := comparable && c == 0
	return equal
}

// ContainsDocument is JSONContains of the document at entry i and needle.
func ContainsDocument(d *Document, i uint32, needle any) bool {
	a, _ := Entry(d, i)
	kindAt := d.kindAt(i)
	if kindAt == NodeArray && isJSONScalar(needle) {
		for e := a.At; e < a.At+a.N; e++ {
			if Equal(d, e, needle) {
				return true
			}
		}
		return false
	}
	containsDocument := d.contains(i, needle)
	return containsDocument
}

// contains is jsonContains of entry i and needle.
func (d *Document) contains(i uint32, needle any) bool {
	n, _ := Entry(d, i)
	kind := d.kindAt(i)
	switch x := needle.(type) {
	case map[string]any:
		if kind != nodeObject {
			return false
		}
		for k, v := range x {
			m, found := d.member(i, k)
			if !found || !d.contains(m, v) {
				return false
			}
		}
		return true
	case []any:
		if kind != NodeArray {
			return false
		}
		for _, v := range x {
			found := false
			for e := n.At; e < n.At+n.N && !found; e++ {
				found = d.contains(e, v)
			}
			if !found {
				return false
			}
		}
		return true
	}
	contains := kind != nodeObject && kind != NodeArray && Equal(d, i, needle)
	return contains
}

// HasKey is JSONHasKey of the document at entry i and key.
func HasKey(d *Document, i uint32, key string) bool {
	n, ok := Entry(d, i)
	if !ok {
		return false
	}
	switch n.Kind {
	case nodeObject:
		_, found := d.member(i, key)
		return found
	case NodeArray:
		for e := n.At; e < n.At+n.N; e++ {
			m := &d.nodes[e]
			matched := m.Kind == nodeString && d.str(m) == key
			if matched {
				return true
			}
		}
	case nodeString:
		hasKey := d.str(n) == key
		return hasKey
	}
	return false
}
