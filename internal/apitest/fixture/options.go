//go:build unit

package fixture

import (
	"time"

	"github.com/ashtonian/quarry/core"
)

// LimitedDoc is a row type with a patchable JSON object column, for the
// tests of the parser's size and depth limits.
type LimitedDoc struct {
	ID   string         `json:"id"   db:"id"   quarry:"filter"`
	Name string         `json:"name" db:"name" quarry:"filter,patch"`
	Doc  map[string]any `json:"doc"  db:"doc"  quarry:"patch"`
}

// LimitsDevice exercises every knob-relevant surface: filterable +
// patchable fields, a timestamp field for clock threading.
type LimitsDevice struct {
	ID        string    `json:"id"         quarry:"filter"       filter_ops:"eq,in"`
	Name      string    `json:"name"       quarry:"filter,patch" filter_ops:"eq,like" patch_ops:"replace"`
	Status    string    `json:"status"     quarry:"filter,patch" filter_ops:"eq,ne"   patch_ops:"replace"`
	Count     int       `json:"count"      quarry:"filter"       filter_ops:"eq,gt,lt,in"`
	CreatedAt time.Time `json:"created_at" quarry:"filter"       filter_ops:"eq,gt,lt"`
}

// CountingDecoder is StdlibJSON counting its calls, so a test can assert an
// entry point reads through the configured decoder.
type CountingDecoder struct {
	core.StdlibJSON
	Decodes *int
}

// Decode counts the call and decodes as StdlibJSON does.
func (c CountingDecoder) Decode(data []byte, v any) error {
	*c.Decodes++
	err := c.StdlibJSON.Decode(data, v)
	return err
}
