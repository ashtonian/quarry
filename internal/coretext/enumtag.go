package coretext

import "strings"

// FormatEnumTag is the enum tag that lists values, which core.ParseEnumTag
// reads back as values: a value is quoted when it is empty, holds a comma,
// begins with a quote or has a space at either edge, and written plain
// otherwise.
func FormatEnumTag(values []string) string {
	written := make([]string, len(values))
	for i, v := range values {
		trimmed := strings.TrimSpace(v)
		plain := v != "" && trimmed == v && !strings.Contains(v, ",") && !strings.HasPrefix(v, "'")
		if plain {
			written[i] = v
			continue
		}
		written[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
	}
	list := strings.Join(written, ",")
	return list
}
