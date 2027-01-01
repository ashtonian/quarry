package corebase

import (
	"cmp"
	"slices"
)

// SortedKeys are m's keys in order, nil for none: slices.Sorted of maps.Keys,
// which grows its slice key by key, allocated once at m's length.
func SortedKeys[M ~map[K]V, K cmp.Ordered, V any](m M) []K {
	if len(m) == 0 {
		return nil
	}
	keys := make([]K, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
