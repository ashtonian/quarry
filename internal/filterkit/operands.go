package filterkit

import (
	"fmt"
	"reflect"

	"github.com/ashtonian/pkg/gowalker"
	"github.com/ashtonian/quarry/core/corevalue"
	"github.com/ashtonian/quarry/filter"
)

// MemberList is a `$in` / `$nin`'s members: its value, a list.
func MemberList(op filter.FilterOperator, value any) ([]any, error) {
	members, ok := corevalue.AnySlice(value)
	if !ok {
		err := fmt.Errorf("$%s requires an array value, got %s", op, gowalker.TypeText(reflect.TypeOf(value)))
		return nil, err
	}
	return members, nil
}

// TextValue returns a `$contains` / `$like` / `$ilike` operand.
func TextValue(op filter.FilterOperator, value any) (string, error) {
	s, ok := value.(string)
	if !ok {
		err := fmt.Errorf("$%s requires a string value, got %s", op, gowalker.TypeText(reflect.TypeOf(value)))
		return "", err
	}
	return s, nil
}
