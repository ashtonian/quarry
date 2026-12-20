package engine

import (
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"

	"github.com/ashtonian/quarry/core"
)

// ProjectedFields are the field mask's names of typ's JSON members (Into).
func (r *Core) ProjectedFields(typ reflect.Type) ([]string, error) {
	fields, err := core.JSONFieldsOf(typ)
	if err != nil {
		return nil, err
	}
	byMember := make(map[string]string, len(r.maskable))
	for name, field := range r.maskable {
		byMember[field.member] = name
	}
	var names []string
	for f := range fields.Fields() {
		name, ok := byMember[f.External()]
		if !ok {
			err = fmt.Errorf("quarry: %s has no selectable JSON member %q", r.Table, f.External())
			return nil, err
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		err = fmt.Errorf("quarry: %s projects no response members", gowalker.TypeText(typ))
		return nil, err
	}
	return names, nil
}
