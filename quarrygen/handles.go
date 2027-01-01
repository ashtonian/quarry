package quarrygen

import (
	"fmt"
	"go/token"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/ashtonian/quarry/client"
)

const clientPath = "github.com/ashtonian/quarry/client"

type handle struct{ name, typ string }

func (c *catalog) fields(m model, row string, targets map[string]model) ([]handle, error) {
	fields := map[string]client.FilterFieldSchema{}
	if m.schema.Filter != nil {
		maps.Copy(fields, m.schema.Filter.Fields)
	}
	if m.schema.Sort != nil {
		for name := range m.schema.Sort.Fields {
			_, found := fields[name]
			if !found {
				fields[name] = client.FilterFieldSchema{}
			}
		}
	}
	writes := map[string]client.PatchPathSchema{}
	if m.schema.Patch != nil {
		for path, p := range m.schema.Patch.Paths {
			name, top := patchMember(path)
			if !top || (!p.Relation && !appendable(p)) {
				continue
			}
			writes[name] = p
			_, exists := fields[name]
			if !exists {
				fields[name] = client.FilterFieldSchema{}
			}
		}
	}
	var handles []handle
	fieldNames := maps.Keys(fields)
	ordered := slices.Sorted(fieldNames)
	for _, name := range ordered {
		goName := identifier(name)
		if !token.IsExported(goName) || c.names[goName] {
			err := fmt.Errorf("ambiguous or invalid Go field %q for %q", goName, name)
			return nil, err
		}
		c.names[goName] = true
	}
	for _, name := range ordered {
		f := fields[name]
		goName := identifier(name)
		h := handle{goName, "field" + goName}
		typ, err := c.memberType(m.typ, name)
		if err != nil {
			return nil, err
		}
		err = c.field(h.typ, row, name, f, typ, targets)
		if err != nil {
			return nil, err
		}
		err = c.capabilities(h.typ, row, name, f, typ)
		if err != nil {
			return nil, err
		}
		paths := m.schema.List != nil && m.schema.List.ExpandDepth > 1
		if paths && f.Expandable && f.Relation != nil && f.Relation.Target != "" {
			var target string
			target, err = c.rowName(targets[f.Relation.Target])
			if err != nil {
				return nil, err
			}
			c.writePath(h.typ, row, target, name)
		}
		p, writable := writes[name]
		if writable {
			c.imports[clientPath] = "client"
			if p.Relation {
				err = c.memberships(h.typ, name, p)
			} else {
				var element string
				element, err = c.appended(p)
				if err == nil {
					source := fmt.Sprintf("client.Append(client.Pointer(%q), element)", name)
					c.writeMethod(h.typ, source, method{"Append", "element " + element, "client.Operation"})
				}
			}
			if err != nil {
				return nil, err
			}
		}
		if m.schema.Sort != nil {
			_, sorted := m.schema.Sort.Fields[name]
			if sorted {
				c.imports[clientPath] = "client"
				order := "client.Order[" + row + "]"
				for _, dir := range []string{"Asc", "Desc"} {
					source := fmt.Sprintf("%s(client.%s(%q))", order, dir, name)
					c.writeMethod(h.typ, source, method{dir, "", order})
				}
			}
		}
		handles = append(handles, h)
	}
	return handles, nil
}

// appendable reports whether a client can append to the path p: to an array,
// or to a document, whose stored value may be a list. No other value takes
// an element, whatever its operations grant.
func appendable(p client.PatchPathSchema) bool {
	if !slices.Contains(p.AllowedOps, "array_append") {
		return false
	}
	list := p.DataType == "array" || documentType(p.DataType)
	return list
}

// appended is the Go type of the element a client appends to p: an array's
// own, and any JSON value for a document, whose schema declares none.
func (c *catalog) appended(p client.PatchPathSchema) (string, error) {
	if documentType(p.DataType) {
		return "any", nil
	}
	schema := client.FilterFieldSchema{DataType: p.Elem, Wire: p.Wire, NumberKind: p.NumberKind}
	element, err := c.operand(schema, nil)
	return element, err
}

// documentType reports whether data names a value held as a JSON document.
func documentType(data string) bool {
	switch data {
	case "object", "json", "any":
		return true
	}
	return false
}

func (c *catalog) memberType(row reflect.Type, path string) (reflect.Type, error) {
	for row != nil {
		row = dereference(row)
		kind := row.Kind()
		if kind == reflect.Slice || kind == reflect.Array {
			elem := row.Elem()
			row = dereference(elem)
			kind = row.Kind()
		}
		if kind != reflect.Struct {
			break
		}
		fields, err := c.fieldsOf(row)
		if err != nil {
			return nil, err
		}
		// A field tag may name a literal dotted member.
		field, found := fields.External(path)
		if found {
			t := field.Type()
			member := dereference(t)
			return member, nil
		}
		root, rest, nested := strings.Cut(path, ".")
		field, found = fields.External(root)
		if !nested || !found {
			break
		}
		row, path = field.Type(), rest
	}
	return nil, nil
}

func dereference(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func kindOf(t reflect.Type) reflect.Kind {
	if t == nil {
		return reflect.Invalid
	}
	kind := t.Kind()
	return kind
}

func (c *catalog) value(data, wire string, t reflect.Type) (string, error) {
	var v string
	switch data {
	case "timestamp":
		v = "client.Moment"
	case "int", "float", "bool":
		v = map[string]string{"int": "int64", "float": "float64", "bool": "bool"}[data]
		kind := kindOf(t)
		if kind >= reflect.Bool && kind <= reflect.Float64 && kind != reflect.Uintptr {
			v = kind.String()
		}
	case "object", "json", "any":
		if t != nil {
			name, err := c.goType(t)
			return name, err
		}
		v = c.qualify("encoding/json", "RawMessage")
	case "bytes":
		if t != nil {
			name, err := c.goType(t)
			return name, err
		}
		v = "[]byte"
	case "decimal", "time", "uuid", "string", "interval", "date", "inet", "cidr", "macaddr":
		v = "string"
	default:
		err := fmt.Errorf("unknown schema value type %q", data)
		return "", err
	}
	if wire == "string" {
		v = "client.Quoted[" + v + "]"
	}
	return v, nil
}

type method struct{ name, args, result string }

// writeMethod writes receiver's method m, whose result is the expression
// source. A catalog's methods build through the client's functions of no
// row type (client.Compare, client.Asc, client.Append) and convert what
// those return, so a catalog instantiates none of the client's generic
// handle types: Go compiles a generic type's whole method set again for
// each row type, and the field types here are not generic.
func (c *catalog) writeMethod(receiver, source string, m method) {
	fmt.Fprintf(&c.Buffer, "func (%s) %s(%s) %s { result := %s; return result }\n", receiver, m.name, m.args, m.result, source)
}

// writeCondition writes receiver's method m, the condition of row that the
// filter expression source builds.
func (c *catalog) writeCondition(receiver, row, source string, m method) {
	m.result = "client.Cond[" + row + "]"
	fmt.Fprintf(&c.Buffer, "func (%s) %s(%s) %s { filter := %s; cond := %s(filter); return cond }\n", receiver, m.name, m.args, m.result, source, m.result)
}

func (c *catalog) field(receiver, row, name string, f client.FilterFieldSchema, t reflect.Type, targets map[string]model) error {
	fmt.Fprintf(&c.Buffer, "type %s struct{}\n", receiver)
	if f.DataType == "" && len(f.Operators) == 0 {
		return nil
	}
	c.imports[clientPath] = "client"
	// v is the Go type of the field's operand, nested the row type of the
	// conditions its quantifiers take, and array whether the field is a
	// scalar array, whose contains takes a list.
	v := ""
	nested := ""
	array := false
	switch {
	case f.Relation != nil:
		key := "struct{}"
		var err error
		if f.DataType != "array" {
			key, err = c.operand(f, nil)
		}
		if err != nil {
			return err
		}
		v = key
		if f.Relation.Target != "" {
			target := targets[f.Relation.Target]
			if target.name == "" {
				err = fmt.Errorf("%s: missing row for relation target %s", name, f.Relation.Target)
				return err
			}
			nested, err = c.rowName(target)
			if err != nil {
				return err
			}
		}
	case f.DataType == "geo":
	case f.DataType == "array":
		var elemType reflect.Type
		rowKind := kindOf(t)
		if rowKind == reflect.Slice || rowKind == reflect.Array {
			elemType = t.Elem()
		}
		elem := f.Element
		if elem == nil {
			elem = &client.FilterFieldSchema{DataType: f.Elem}
		}
		var err error
		v, err = c.operand(*elem, elemType)
		if err != nil {
			return err
		}
		array = true
		nested = "client.ArrayElement[" + v + "]"
		if len(elem.Operators) > 0 {
			child := receiver + "_value"
			err = c.field(child, nested, "", *elem, elemType, targets)
			if err != nil {
				return err
			}
			fmt.Fprintf(&c.Buffer, "func (%s) Element() %s {return %s{}}\n", receiver, child, child)
		}
	case len(f.Elements) > 0:
		var err error
		v, err = c.value("json", "", t)
		if err != nil {
			return err
		}
		nested = receiver + "_element"
		fmt.Fprintf(&c.Buffer, "type %s struct{}\n", nested)
		reserved := map[string]bool{"Append": true, "Asc": true, "Desc": true, "FacetField": true, "IncludeField": true, "ExpandField": true}
		for _, op := range f.Operators {
			methodName := operatorMethod(op)
			reserved[methodName] = true
			if takesOptional(op) {
				reserved[optionalPrefix+methodName] = true
			}
		}
		for _, function := range f.Aggregates {
			methodName := identifier(function)
			reserved[methodName] = true
		}
		if f.Groupable {
			reserved["Group"] = true
			reserved["Bucket"] = true
		}
		used := make(map[string]bool, len(f.Elements))
		members := maps.Keys(f.Elements)
		for _, member := range slices.Sorted(members) {
			accessor := identifier(member)
			if !token.IsExported(accessor) || used[accessor] {
				err = fmt.Errorf("%s: ambiguous or invalid Go element member %q for %q", name, accessor, member)
				return err
			}
			used[accessor] = true
			if reserved[accessor] {
				accessor = "Member_" + accessor
			}
			child := receiver + "_member" + accessor
			elemType, memberErr := c.memberType(t, member)
			if memberErr != nil {
				return memberErr
			}
			err = c.field(child, nested, member, f.Elements[member], elemType, targets)
			if err != nil {
				return err
			}
			fmt.Fprintf(&c.Buffer, "func (%s) %s() %s {return %s{}}\n", receiver, accessor, child, child)
		}
	default:
		var err error
		v, err = c.operand(f, t)
		if err != nil {
			return err
		}
	}
	cond := "client.Cond[" + row + "]"
	for _, op := range f.Operators {
		if op == "exists" {
			fmt.Fprintf(&c.Buffer, "func (%s) Exists(v bool) %s { op := client.OpNull; if v { op = client.OpNotNull }; filter := client.Compare(%q, op, true); cond := %s(filter); return cond }\n", receiver, cond, name, cond)
			continue
		}
		m := method{name: operatorMethod(op), args: "v " + v}
		// The client names each operator's constant as its method.
		operator := "client.Op" + m.name
		source := fmt.Sprintf("client.Compare(%q, %s, v)", name, operator)
		list := fmt.Sprintf("client.CompareList(%q, %s, v)", name, operator)
		switch op {
		case "gt", "gte", "lt", "lte", "eq", "ne", "like", "ilike":
		case "contains":
			if array {
				m.args = "v ..." + v
				source = list
			}
		case "in", "nin":
			m.args = "v ..." + v
			source = list
		case "null", "not_null":
			m.args = ""
			source = fmt.Sprintf("client.Compare(%q, %s, true)", name, operator)
		case "has_key":
			m.args = "v string"
		case "near":
			m.args = "p client.Point, meters float64"
			source = fmt.Sprintf("client.Near(%q, p, meters)", name)
		case "within", "intersects":
			m.args = "v client.Shape"
		case "some", "none", "every", "is", "is_not":
			m.args = "v client.Cond[" + nested + "]"
			source = fmt.Sprintf("client.Nested(%q, %s, client.Filter(v))", name, operator)
		default:
			err := fmt.Errorf("%s: unknown operator %q", name, op)
			return err
		}
		c.writeCondition(receiver, row, source, m)
		if takesOptional(op) {
			fmt.Fprintf(&c.Buffer, "func (f %s) %s(v *%s) %s {if v==nil {return %s{}}; result:=f.%s(*v);return result}\n", receiver, optionalPrefix+m.name, v, cond, cond, m.name)
		}
	}
	return nil
}

// operatorMethod is the method op's condition is on a handle.
func operatorMethod(op string) string {
	if op == "ilike" {
		return "ILike"
	}
	name := identifier(op)
	return name
}

// optionalPrefix begins the name of an operator's method that takes a
// pointer, which the operators takesOptional reports have beside their own.
const optionalPrefix = "Optional"

func takesOptional(op string) bool {
	optional := op == "eq" || op == "like" || op == "ilike"
	return optional
}

// writePath writes receiver's Then, which names a path through relation, a
// relation of row's, to next: a relation or path of the rows of its target.
func (c *catalog) writePath(receiver, row, target, relation string) {
	fmt.Fprintf(&c.Buffer, "func (%s) Then(next interface{ ExpandField() client.ExpandField[%s] }) client.ExpandField[%s] {rest := next.ExpandField(); path := client.ExpandField[%s](%q + string(rest)); return path}\n",
		receiver, target, row, row, relation+".")
}

func (c *catalog) capabilities(receiver, row, name string, f client.FilterFieldSchema, t reflect.Type) error {
	write := func(kind, args string) {
		fmt.Fprintf(&c.Buffer, "func (%s) %s() client.%s[%s] {return %q}\n", receiver, kind, kind, args, name)
	}
	if f.Includable {
		write("IncludeField", row)
	}
	if f.Expandable {
		write("ExpandField", row)
	}
	if f.Facetable {
		v := "string"
		data := f.DataType
		if data == "array" {
			data = f.Elem
			kind := kindOf(t)
			if kind == reflect.Slice {
				t = t.Elem()
			}
		}
		if !f.RangeFacet && (data == "int" || data == "float" || data == "bool") {
			var err error
			v, err = c.value(data, "", t)
			if err != nil {
				return err
			}
			if f.NumberKind != "" {
				v, err = numericKind(f.NumberKind)
				if err != nil {
					return err
				}
			}
		}
		write("FacetField", row+","+v)
	}
	if f.Groupable {
		c.grouping(receiver, name, f.DataType)
	}
	err := c.aggregates(receiver, name, f.Aggregates)
	return err
}

// grouping writes the group_by terms of a groupable field: its values and,
// for a number or an instant, their buckets.
func (c *catalog) grouping(receiver, name, dataType string) {
	fmt.Fprintf(&c.Buffer, "func (%s) Group() string {return %q}\n", receiver, name)
	bucket := func(parameter, width string) {
		fmt.Fprintf(&c.Buffer, "func (%s) Bucket(%s) string {term := %q + %s; return term}\n", receiver, parameter, name+":", width)
	}
	switch dataType {
	case "int", "float", "decimal":
		bucket("width string", "width")
	case "date", "timestamp":
		bucket("unit client.TimeUnit", "string(unit)")
	}
}

// aggregates writes a method per function a field takes, each its member of
// aggregate and its group_sort key.
func (c *catalog) aggregates(receiver, name string, functions []string) error {
	for _, function := range functions {
		switch function {
		case "count", "sum", "avg", "min", "max":
		default:
			err := fmt.Errorf("%s: unknown aggregate %q", name, function)
			return err
		}
		method := identifier(function)
		fmt.Fprintf(&c.Buffer, "func (%s) %s() string {return %q}\n", receiver, method, name+":"+function)
	}
	return nil
}

func numericKind(kind string) (string, error) {
	switch kind {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "float32", "float64":
		return kind, nil
	default:
		err := fmt.Errorf("invalid numeric kind %q", kind)
		return "", err
	}
}

func (c *catalog) operand(f client.FilterFieldSchema, t reflect.Type) (string, error) {
	if f.NumberKind != "" && (f.DataType == "int" || f.DataType == "float") {
		v, err := numericKind(f.NumberKind)
		if err != nil {
			return "", err
		}
		if f.Wire == "string" {
			v = "client.Quoted[" + v + "]"
		}
		return v, nil
	}
	v, err := c.value(f.DataType, f.Wire, t)
	return v, err
}

func (c *catalog) memberships(receiver, name string, p client.PatchPathSchema) error {
	key := ""
	if len(p.Key) > 0 {
		base := strings.TrimPrefix(receiver, "field")
		key = base + "Key"
		if c.names[key] {
			key = base + "_Key"
		}
		fmt.Fprintf(&c.Buffer, "type %s struct {", key)
		for i, k := range p.Key {
			f := client.FilterFieldSchema{DataType: k.DataType, Wire: k.Wire, NumberKind: k.NumberKind}
			v, err := c.operand(f, nil)
			if err != nil {
				return err
			}
			fmt.Fprintf(&c.Buffer, "Part%d %s\n", i+1, v)
		}
		fmt.Fprintln(&c.Buffer, "}")
		var values []string
		for i := range p.Key {
			part := fmt.Sprintf("k.Part%d", i+1)
			values = append(values, part)
		}
		marshal := c.qualify("encoding/json", "Marshal")
		fmt.Fprintf(&c.Buffer, "func(k %s) MarshalJSON()([]byte,error){data,err:=%s([...]any{%s});return data,err}\n", key, marshal, strings.Join(values, ","))
	} else {
		f := client.FilterFieldSchema{DataType: p.Elem, Wire: p.Wire, NumberKind: p.NumberKind}
		var err error
		key, err = c.operand(f, nil)
		if err != nil {
			return err
		}
	}
	for _, op := range p.AllowedOps {
		if op == "add" || op == "replace" || op == "remove" {
			methodName := identifier(op)
			source := fmt.Sprintf("client.%sMembers(%q, keys)", methodName, name)
			membership := method{methodName, "keys ..." + key, "client.Operation"}
			c.writeMethod(receiver, source, membership)
		}
	}
	return nil
}
