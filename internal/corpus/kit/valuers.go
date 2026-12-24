//go:build integration

package kit

import (
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// ByteToken is bytes that write their column themselves, as text.
type ByteToken []byte

func (k ByteToken) Value() (driver.Value, error) {
	text := "token:" + hex.EncodeToString(k)
	return text, nil
}

func (k *ByteToken) Scan(src any) error {
	if src == nil {
		*k = nil
		return nil
	}
	text, err := ScannedText(src)
	if err != nil {
		return err
	}
	digits, ok := strings.CutPrefix(text, "token:")
	if !ok {
		err = fmt.Errorf("a token's text, not %q", text)
		return err
	}
	*k, err = hex.DecodeString(digits)
	return err
}

// Leveled is a row keyed by N holding a level, or none, which it filters,
// sorts and facets by. Its tag lists LevelLabels.
type Leveled struct {
	N     int64   `json:"n"     db:"n"`
	Level *string `json:"level" db:"level" quarry:"filter,sort,facet,patch" filter_ops:"eq,ne,in,nin,null" storage:"enum" enum:"low,medium,high,'it''s urgent'"`
}

// LevelLabels are the enum's labels in the order its type declares them,
// which orders its values: by code point they order high, it's urgent,
// low, medium. One holds a quote, which SQLite's order names as a literal.
func LevelLabels() []string {
	labels := []string{"low", "medium", "high", "it's urgent"}
	return labels
}

// LevelType creates the enum type of LevelLabels named typeName in db on
// PostgreSQL and CockroachDB, which hold levels in it (values.levelColumn).
func LevelType(t *testing.T, db *sql.DB, b SQLBackend, typeName string) {
	t.Helper()
	if !b.PostgresFamily() {
		return
	}
	labels := LevelLabels()
	literals := make([]string, len(labels))
	for i, label := range labels {
		literals[i] = "'" + strings.ReplaceAll(label, "'", "''") + "'"
	}
	_, err := db.ExecContext(t.Context(), "CREATE TYPE "+typeName+" AS ENUM ("+strings.Join(literals, ", ")+")")
	require.NoError(t, err)
}

// ScannedText is what a driver handed src as, text or bytes.
func ScannedText(src any) (string, error) {
	switch v := src.(type) {
	case string:
		return v, nil
	case []byte:
		text := string(v)
		return text, nil
	}
	err := fmt.Errorf("the column is text, not %T", src)
	return "", err
}

// Split is text's parts, none for an empty one.
func Split(text, separator string) []string {
	if text == "" {
		return []string{}
	}
	parts := strings.Split(text, separator)
	return parts
}

// RowWords is a list that writes its column as comma-separated text.
type RowWords []string

func (w RowWords) Value() (driver.Value, error) {
	text := strings.Join(w, ",")
	return text, nil
}

func (w *RowWords) Scan(src any) error {
	if src == nil {
		*w = nil
		return nil
	}
	text, err := ScannedText(src)
	*w = Split(text, ",")
	return err
}

// RowLines is a list that writes its column as JSON text.
type RowLines []string

func (l RowLines) Value() (driver.Value, error) {
	raw, err := json.Marshal([]string(l))
	text := string(raw)
	return text, err
}

func (l *RowLines) Scan(src any) error {
	text, err := ScannedText(src)
	if err != nil {
		return err
	}
	err = json.Unmarshal([]byte(text), l)
	return err
}
