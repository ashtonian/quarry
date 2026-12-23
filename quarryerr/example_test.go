//go:build unit

package quarryerr_test

import (
	"errors"
	"fmt"

	"github.com/ashtonian/quarry/quarryerr"
)

// An application refuses a request as quarry does: an Error under one of
// the catalog's codes that names what the refusal is about. A caller
// matches the code through any wrapping and reads the rest from the Error.
func Example() {
	refusal := quarryerr.NewError(quarryerr.CodePatchValueInvalid, "quantity must be at least 1",
		quarryerr.WithPath("/quantity"),
		quarryerr.WithDetail(quarryerr.DetailLimit, 1))
	err := fmt.Errorf("updating order 42: %w", refusal)

	fmt.Println(errors.Is(err, quarryerr.CodePatchValueInvalid), errors.Is(err, quarryerr.CodeNotFound))

	var refused *quarryerr.Error
	if errors.As(err, &refused) {
		fmt.Println(refused.Code, refused.Path, refused.Details[quarryerr.DetailField], refused.Details[quarryerr.DetailLimit])
	}
	fmt.Println(refused)
	// Output:
	// true false
	// E2077 /quantity quantity 1
	// [E2077] quantity must be at least 1
}
