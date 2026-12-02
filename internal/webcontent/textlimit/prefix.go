// Package textlimit owns the Web text preview's UTF-8 byte boundary.
package textlimit

import "unicode/utf8"

// Prefix returns text unchanged when it fits. When it exceeds limit, Prefix
// returns the longest valid UTF-8 prefix within that nonnegative byte limit.
func Prefix(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.ValidString(text[:limit]) {
		limit--
	}
	return text[:limit]
}
