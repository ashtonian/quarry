//go:build unit

package filter_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/ashtonian/quarry/filter"
	"github.com/ashtonian/quarry/quarryerr"
)

// mintCursor builds an encoded token whose field list mirrors the given
// keys, the way a prior page under the same sort would have minted it.
func mintCursor(t *testing.T, reverse bool, fields ...filter.CursorField) string {
	t.Helper()
	cur, err := filter.EncodeCursor(&filter.PageToken{Fields: fields, Reverse: reverse})
	if err != nil {
		t.Fatal(err)
	}
	return cur
}

func assertParseCode(t *testing.T, err error, code quarryerr.Code) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var pe *quarryerr.Error
	if !errors.As(err, &pe) {
		t.Fatalf("expected *quarryerr.Error, got %T: %v", err, err)
	}
	codeString := code.String()
	if pe.Code != codeString {
		t.Fatalf("expected code %s, got %s (%v)", code.String(), pe.Code, err)
	}
}

// TestInt64Above2p53RoundTrip: the msgpack payload preserves int64
// precision beyond JSON's 2^53 — a PK snowflake survives the round trip.
func TestInt64Above2p53RoundTrip(t *testing.T) {
	big := int64(1)<<62 + 3
	cur := mintCursor(t, false, filter.CursorField{Name: "id", Value: big, Direction: filter.SortAsc})
	decoded, err := filter.DecodeCursor(cur)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := decoded.Fields[0].Value.(int64)
	if !ok {
		t.Fatalf("expected int64, got %T (%v)", decoded.Fields[0].Value, decoded.Fields[0].Value)
	}
	if got != big {
		t.Fatalf("expected %d, got %d", big, got)
	}
}

// TestCursorPlanToken_MirrorsBuildKeys: the plan's token carries the
// sort fields then the tie-breaker, in Build's derivation order, reads each
// value by row column (never the qualified expression — ),
// and surfaces getter errors instead of minting an unresumable token.
func TestCursorPlanToken_MirrorsBuildKeys(t *testing.T) {
	sort := &filter.SortResult{Fields: []filter.SortField{
		{Name: "created_at", Schema: &filter.SortFieldSchema{Table: "items", Column: "created_at"}, Direction: filter.SortDesc},
	}}
	plan := filter.CursorPlan{Keys: filter.Keyset(sort, filter.CursorKey{Name: "id", Column: "id"})}
	token, err := plan.Token(false, func(col string) (any, error) {
		switch col {
		case "created_at":
			return "2026-01-01", nil
		case "id":
			return "01HF3K", nil
		}
		t.Fatalf("unexpected column %q", col)
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(token.Fields) != 2 || token.Fields[0].Name != "created_at" || token.Fields[1].Name != "id" {
		t.Fatalf("unexpected token fields: %+v", token.Fields)
	}
	// Tie-breaker inherits the primary direction so uniform-direction keys
	// keep the native row-comparison fast path.
	if token.Fields[1].Direction != filter.SortDesc {
		t.Errorf("expected tie-breaker to inherit primary direction, got %s", token.Fields[1].Direction)
	}
	_, err = plan.Token(false, func(string) (any, error) {
		boomErr := fmt.Errorf("boom")
		return nil, boomErr
	})
	if err == nil {
		t.Fatal("getter error must surface")
	}
}
