//go:build unit

package filter_test

import (
	"errors"
	"testing"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// TestEmptyLogicalOperatorsRejected: an empty $not / $and / $or body is
// refused at parse time, since an empty object would leave the node no child
// and an empty array would compile to `WHERE ()`.
func TestEmptyLogicalOperatorsRejected(t *testing.T) {
	p := filter.NewFilterParser(testSchema(), nil)
	cases := []struct {
		name  string
		input string
	}{
		{"empty not object", `{"$not": {}}`},
		{"empty or array", `{"$or": []}`},
		{"or of empty objects", `{"$or": [{}]}`},
		{"and of empty objects", `{"$and": [{}]}`},
		{"empty and array", `{"$and": []}`},
		{"nested empty or under not", `{"$not": {"$or": []}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := p.Parse(tc.input)
			if err == nil {
				t.Fatalf("Parse(%s) succeeded; want invalid-filter error", tc.input)
			}
			var pe *quarryerr.Error
			if !errors.As(err, &pe) {
				t.Fatalf("Parse(%s) error = %T (%v); want *quarryerr.Error", tc.input, err, err)
			}
			eCodeInvalidJSON := quarryerr.CodeInvalidJSON.String()
			if pe.Code != eCodeInvalidJSON {
				t.Errorf("Parse(%s) code = %s; want %s", tc.input, pe.Code, quarryerr.CodeInvalidJSON.String())
			}
		})
	}
}
