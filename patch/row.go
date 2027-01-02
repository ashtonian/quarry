package patch

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/internal/corebase"
	"github.com/ashtonian/quarry/internal/patchplan"
	"github.com/ashtonian/quarry/quarryerr"
)

// errNoRow refuses a patch ParseCreateMembers did not parse where a new
// row's members are composed.
var errNoRow = errors.New("patch: not the members of a new row (ParseCreateMembers)")

// rowMember is a member of a new row's document: the field it writes, whole,
// and its value, checked and normalized as a replace of the field is.
type rowMember struct {
	name   string
	schema *PathSchema
	value  any
}

// path is the pointer of m's field. A create is parsed and composed by its
// members' names, so the text is made for a refusal, and for a caller that
// reads the row as operations.
func (m *rowMember) path() string {
	path := core.FormatPointer(m.name)
	return path
}

// replace is m as an operation.
func (m *rowMember) replace() *PatchOperation {
	op := &PatchOperation{Op: PatchOpReplace, Path: m.path(), tokens: []string{m.name}, Value: m.value, Schema: m.schema}
	return op
}

// ParseCreateMembers validates raw as the members of a new row's document,
// a create body's, each written whole into its field: as Parser.ParseMembers
// validates a replace's members, each a replace of its field with the
// member's value, so a document is stored as its type writes it, and a
// relation's memberships are exactly the keys given. A null clears
// nothing stored, so it needs no remove. A refusal names its member's path
// alone, and MaxOperations does not bound the members, since the document
// holds no operations a client could count: its members are the schema's.
//
// ComposeRow composes the row's stored values from the result.
func ParseCreateMembers(raw map[string]any, schema *PatchSchema, config *core.ParserConfig) (*ParsedPatch, error) {
	if schema == nil {
		return nil, errNoSchema
	}
	if raw == nil {
		err := quarryerr.NewError(quarryerr.CodeInvalidJSON, "a document's members are an object")
		return nil, err
	}
	p := NewParser(schema, config)
	checker := newValueChecker(p.schema, p.config)
	fields := p.schema.pathSet().fields
	row := make([]rowMember, 0, len(raw))
	var failures operationErrors
	for _, name := range corebase.SortedKeys(raw) {
		member := rowMember{name: name, schema: fields[name]}
		err := p.checkRowMember(&member, raw[name], checker)
		if err != nil {
			failures.refuse(err)
			continue
		}
		row = append(row, member)
	}
	err := failures.refusal()
	if err != nil {
		return nil, err
	}
	parsed := &ParsedPatch{schema: schema, row: row}
	return parsed, nil
}

// checkRowMember sets m's value to value, checked as a replace of m's field
// in a new row. A member no field of the schema has the name of is one a
// pattern covers, or is refused.
func (p *Parser) checkRowMember(m *rowMember, value any, checker valueChecker) error {
	if m.schema == nil {
		schema, _, err := p.resolvePath(m.path(), position{})
		if err != nil {
			return err
		}
		m.schema = schema
	}
	value = normalizeNilPointer(value)
	checked, _, failures := checker.check(m.schema, PatchOpReplace, value, 1, false, operationCreate)
	if len(failures) > 0 {
		err := operationFailures(failures, PatchOpReplace, m.path(), position{})
		return err
	}
	m.value = checked
	return nil
}

// ComposeRow composes p, a new row's members (ParseCreateMembers), into
// row: the stored value of each column they name (corevalue.StorageValue),
// by column, as the type its field declares and catalog, the table's columns
// as the database's catalog declares them, hold it; nil for NULL. It returns
// the relations the members name, in member order, each with exactly the
// targets given. What it refuses, ComposePatch and ComposedPatch.Apply refuse
// of the same members as operations, with the same error.
func ComposeRow(row map[string]any, p *ParsedPatch, catalog map[string]core.CatalogColumn) ([]RelationPatchOp, error) {
	err := checkParsed(p)
	if err != nil {
		return nil, err
	}
	if p.row == nil {
		return nil, errNoRow
	}
	var relations []RelationPatchOp
	for i := range p.row {
		m := &p.row[i]
		if m.schema.Relation == nil {
			if m.schema.SQLColumn == "" {
				err = noColumn(m.path())
				return nil, err
			}
			continue
		}
		relation, err := relationChange(core.EscapePointerToken(m.name), m.schema.Relation, RelationVerbReplace, m.value)
		if err != nil {
			return nil, err
		}
		relations = append(relations, relation)
	}
	for i := range p.row {
		m := &p.row[i]
		if m.schema.Relation != nil {
			continue
		}
		stored, err := m.stored(catalog[m.schema.SQLColumn])
		if err != nil {
			return nil, err
		}
		row[m.schema.SQLColumn] = stored
	}
	return relations, nil
}

// stored is m's value as its column, which the catalog declares as column,
// stores it.
func (m *rowMember) stored(column core.CatalogColumn) (any, error) {
	value := m.value
	if value == nil {
		value = m.schema.clearedValue()
	}
	if value == nil {
		return nil, nil
	}
	t := m.schema.column.StoredIn(column)
	value, err := typeWritten(t, m.schema, value)
	if err != nil {
		refused := operationFailures(invalidValue(err), PatchOpReplace, m.path(), position{})
		return nil, refused
	}
	stored, err := corevalue.StorageValue(t, value)
	if err != nil {
		err = patchplan.StorageError(m.path(), err)
		return nil, err
	}
	return stored, nil
}

// rowWritesTo is WritesTo for a new row's members.
func (p *ParsedPatch) rowWritesTo(path string) []MemberWrite {
	var written []MemberWrite
	field := fieldToken(path)
	whole := path != "" && strings.LastIndexByte(path, '/') == 0
	for i := range p.row {
		m := &p.row[i]
		token := core.EscapePointerToken(m.name)
		if path != "" && token != field {
			continue
		}
		if !whole {
			written = append(written, m.replace().WritesTo(path)...)
			continue
		}
		write := MemberWrite{Path: path, Kind: WriteRemove}
		if m.value != nil {
			write.Kind, write.Value = WriteValue, copiedValue(m.value)
		}
		written = append(written, write)
	}
	return written
}

// fieldsByName are the fields of a schema's paths, by the name of the member
// that writes each: a path one literal token long. A pattern's paths, and a
// name no path text can hold, are left to pathSet.resolve.
func fieldsByName(paths map[string]*PathSchema) map[string]*PathSchema {
	fields := make(map[string]*PathSchema, len(paths))
	for path, schema := range paths {
		tokens, err := core.ParsePointer(path)
		if err != nil || len(tokens) != 1 || isWildcardToken(tokens[0]) {
			continue
		}
		err = corevalue.CheckText(path)
		if err != nil {
			continue
		}
		fields[tokens[0]] = schema
	}
	return fields
}

// noColumn refuses a write of the field at path, which has no column. The
// request's path text is never a SQL identifier.
func noColumn(path string) error {
	err := fmt.Errorf("path %s: %w", path, ErrSQLColumnMissing)
	return err
}
