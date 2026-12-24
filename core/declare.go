package core

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/ashtonian/pkg/gowalker"
)

// A field's settings come from its struct tag and from what code declares of
// it (FieldDeclaration, which package quarryfield builds). Both are settings
// keyed by the tag keys quarry reads, so one walk reads and checks them the
// same way, whichever declared them.

// ColumnSetting is the FieldSetting.Tag of a field's column, which a struct
// tag keys by GeneratorOptions.ColumnTag.
const ColumnSetting = "column"

// capabilitySetting is the key of a field's capabilities, the one setting
// whose declarations add up rather than exclude each other.
const capabilitySetting = "quarry"

// FieldSetting is one setting of a field declared in code.
type FieldSetting struct {
	// Tag is the struct tag key that says the same, or ColumnSetting.
	Tag string
	// Value is what that tag would hold.
	Value string
	// Source names what declared the setting, as a refusal names it.
	Source string
	// Err is why Source's arguments can be written in no setting, such as a
	// name holding a character that separates settings; nil for one that
	// can. Schema generation refuses the field with it.
	Err error
}

// FieldDeclaration declares one field of a row in code.
type FieldDeclaration struct {
	field    reflect.Value
	settings []FieldSetting
}

// DeclareField declares the field that field points to, such as &d.Name of
// the row d that WithFields is given with it.
func DeclareField[F any](field *F, settings ...FieldSetting) FieldDeclaration {
	declaration := FieldDeclaration{field: reflect.ValueOf(field), settings: slices.Clone(settings)}
	return declaration
}

// declaredRow is a row and what code declares of its fields, each pointing
// into it.
type declaredRow struct {
	row    reflect.Value
	fields []FieldDeclaration
}

// WithFields declares fields of T in code, beside their struct tags. row is
// any value of T, and each declaration points to one of its fields, which is
// all row is read for. A field's setting is declared once: by its tag or
// here.
func WithFields[T any](row *T, fields ...FieldDeclaration) GeneratorOption {
	declared := declaredRow{row: reflect.ValueOf(row), fields: slices.Clone(fields)}
	generatorOption := func(o *GeneratorOptions) { o.rows = append(o.rows, declared) }
	return generatorOption
}

// CheckDeclaredRows refuses fields declared of another type than row, which
// no schema of row would read.
func (g *SchemaGenerator) CheckDeclaredRows(row reflect.Type) error {
	for _, declared := range g.opts.rows {
		declaredType := declared.row.Type().Elem()
		if declaredType != row {
			err := fmt.Errorf("fields of %s are declared, but the row type is %s", gowalker.TypeText(declaredType), gowalker.TypeText(row))
			return err
		}
	}
	return nil
}

// settings are what a field's readers look its settings up in: its struct
// tag, or the tag and what code declares (declaredSettings).
type settings interface {
	Get(key string) string
	Lookup(key string) (string, bool)
}

type declaredSettings struct {
	tag  reflect.StructTag
	code map[string]string
}

func (s declaredSettings) Get(key string) string {
	value, _ := s.Lookup(key)
	return value
}

func (s declaredSettings) Lookup(key string) (string, bool) {
	value, ok := s.code[key]
	if ok {
		return value, true
	}
	value, ok = s.tag.Lookup(key)
	return value, ok
}

// fieldCode is what code declares of one walked field: each key's value and,
// in the order declared, the sources a refusal names.
type fieldCode struct {
	values  map[string]string
	sources []string
}

// resolveDeclarations matches each declaration to the walked field it points
// to, keyed by the field's place among schema's declarations.
func resolveDeclarations(schema *gowalker.Schema, k fieldsKey, rows []declaredRow) (map[int]fieldCode, error) {
	typ := schema.Type()
	name := gowalker.TypeText(typ)
	walked := schema.Root().Declarations()
	out := make(map[int]fieldCode)
	for _, declared := range rows {
		if declared.row.IsNil() {
			err := fmt.Errorf("fields of %s are declared of a nil row", name)
			return nil, err
		}
		addresses := fieldAddresses(declared.row.Elem(), walked)
		for n, declaration := range declared.fields {
			if !declaration.field.IsValid() || declaration.field.IsNil() {
				err := fmt.Errorf("field declaration %d of %s: the field pointer is nil", n+1, name)
				return nil, err
			}
			address := declaration.field.Pointer()
			pointed := declaration.field.Type().Elem()
			candidates := addresses[address]
			isPointed := func(i int) bool {
				fieldType := walked[i].GoField.Type
				matches := fieldType == pointed
				return matches
			}
			match := slices.IndexFunc(candidates, isPointed)
			if match < 0 {
				err := fmt.Errorf("field declaration %d of %s: it points to no field of the row that quarry reads; pass a field of the row given to Fields, or one an embedded struct promotes", n+1, name)
				return nil, err
			}
			i := candidates[match]
			sf := walked[i].GoField
			_, twice := out[i]
			if twice {
				err := fmt.Errorf("field %s is declared twice in code; declare each field once", sf.Name)
				return nil, err
			}
			code, err := declaration.code(sf, k)
			if err != nil {
				return nil, err
			}
			out[i] = code
		}
	}
	return out, nil
}

// fieldAddresses is where row holds each walked field, several sharing an
// address when one embeds another at its start. A field behind a nil embedded
// pointer is nowhere in row.
func fieldAddresses(row reflect.Value, walked []gowalker.Declaration) map[uintptr][]int {
	addresses := make(map[uintptr][]int, len(walked))
	for i, d := range walked {
		if d.State != gowalker.Named && d.State != gowalker.Unnamed {
			continue
		}
		field, err := row.FieldByIndexErr(d.Index)
		if err != nil {
			continue
		}
		address := field.UnsafeAddr()
		addresses[address] = append(addresses[address], i)
	}
	return addresses
}

// code is d's settings of the field sf, refusing one its tag declares too
// and one declared twice.
func (d FieldDeclaration) code(sf reflect.StructField, k fieldsKey) (fieldCode, error) {
	code := fieldCode{values: make(map[string]string, len(d.settings))}
	sources := make(map[string]string, len(d.settings))
	keys := TagKeys()
	for _, setting := range d.settings {
		key := setting.Tag
		if key == ColumnSetting {
			key = k.column
		}
		if setting.Err != nil {
			err := fmt.Errorf("field %s: %s: %w", sf.Name, setting.Source, setting.Err)
			return fieldCode{}, err
		}
		if key != k.column && !slices.Contains(keys, key) {
			err := fmt.Errorf("field %s: %s declares %q, which is no setting of a field", sf.Name, setting.Source, key)
			return fieldCode{}, err
		}
		_, tagged := sf.Tag.Lookup(key)
		if tagged {
			err := fmt.Errorf("field %s: its %s tag and %s both declare it; declare each setting once", sf.Name, key, setting.Source)
			return fieldCode{}, err
		}
		previous, declared := code.values[key]
		if declared {
			capabilities := strings.Split(previous, ",")
			if key != capabilitySetting || slices.Contains(capabilities, setting.Value) {
				err := fmt.Errorf("field %s: %s and %s both declare its %s; declare each setting once", sf.Name, sources[key], setting.Source, key)
				return fieldCode{}, err
			}
			code.values[key] = previous + "," + setting.Value
		} else {
			code.values[key] = setting.Value
		}
		sources[key] = setting.Source
		code.sources = append(code.sources, setting.Source)
	}
	return code, nil
}
