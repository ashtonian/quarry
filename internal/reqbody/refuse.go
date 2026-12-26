package reqbody

import (
	"fmt"

	"github.com/ashtonian/quarry/quarryerr"
)

// TooLarge refuses a body over limit bytes, E2136, request naming what the
// body is: "patch", "list".
func TooLarge(request string, limit int) error {
	err := quarryerr.NewError(quarryerr.CodeBodyTooLarge, fmt.Sprintf("%s body exceeds maximum %d bytes", request, limit))
	return err
}

// Malformed refuses a body that does not parse in its media type, E2137,
// message saying what it is not and cause what its parser refused.
func Malformed(message string, cause error) error {
	err := quarryerr.NewError(quarryerr.CodeBodyMalformed, message, quarryerr.WithCause(cause))
	return err
}

// Decoder decodes one JSON document, as core.JSONDecoder does.
type Decoder interface {
	Decode(data []byte, v any) error
}

// Undecoded refuses data, a body dec did not decode into the shape its
// request takes, for cause: as Malformed where data is no JSON document,
// and with E2086 where it is one of another shape. message names the shape.
// Only a refused body is decoded again to tell the two apart.
func Undecoded(dec Decoder, data []byte, message string, cause error) error {
	var document any
	syntax := dec.Decode(data, &document)
	if syntax != nil {
		err := Malformed(message, syntax)
		return err
	}
	err := quarryerr.NewError(quarryerr.CodeInvalidJSON, message, quarryerr.WithCause(cause))
	return err
}
