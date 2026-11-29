package lexical

import (
	"strings"
	"unicode/utf8"
)

// ExcerptWindow locates a bounded contiguous byte window in the original text.
func ExcerptWindow(text, query string, limit int) (int, int) {
	if len(text) <= limit {
		return 0, len(text)
	}
	terms := Terms(query)
	best, start := -1., 0
	lower := strings.ToLower(text)
	for _, term := range terms {
		for offset, n := 0, 0; offset < len(lower) && n < 64; n++ {
			found := strings.Index(lower[offset:], term)
			if found < 0 {
				break
			}
			at := offset + found
			offset = at + len(term)
			left := max(0, min(len(text)-limit, at-limit/3))
			right := min(len(text), left+limit)
			score := Relevance(terms, text[left:right])
			if score > best {
				best, start = score, left
			}
		}
	}
	for start > 0 && !utf8.RuneStart(text[start]) {
		start--
	}
	end := min(len(text), start+limit)
	for end > start && end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	return start, end - start
}

// ClipQueryPart preserves the original bounded UTF-8 prefix of a query fragment.
func ClipQueryPart(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// FollowUpQuery reserves room for the latest request, then appends prior context.
func FollowUpQuery(latest, previous, answer string) string {
	if previous == "" && answer == "" {
		return latest
	}
	latest = ClipQueryPart(latest, 2048)
	return latest + ClipQueryPart("\nRecent conversation:\n"+ClipQueryPart(previous, 1000)+"\n"+ClipQueryPart(answer, 1800), 4096-len(latest))
}
