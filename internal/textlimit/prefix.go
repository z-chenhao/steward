// Package textlimit applies byte limits to UTF-8 text.
package textlimit

import "unicode/utf8"

// Prefix returns text unchanged when it fits. When it exceeds limit, Prefix
// returns the longest valid UTF-8 prefix within that nonnegative byte limit.
func Prefix(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return ValidPrefix(text, limit)
}

// ValidPrefix returns a valid UTF-8 prefix, even when text already fits.
func ValidPrefix(text string, limit int) string {
	limit = min(limit, len(text))
	for limit > 0 && !utf8.ValidString(text[:limit]) {
		limit--
	}
	return text[:limit]
}
