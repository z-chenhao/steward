package recall

import (
	"github.com/z-chenhao/assistant/internal/recall/lexical"
	"sort"
	"strings"
)

// Excerpt is a contiguous byte window of the original, never a generated summary.
// Offsets let a caller read the exact source instead of searching the same ID.
func Excerpt(hit Hit, query string, limit int) Hit {
	text := hit.Content
	if len(hit.Evidence) > 2 {
		hit.Evidence = hit.Evidence[:2]
	}
	hit.TotalBytes = len(text)
	if len(text) <= limit {
		return hit
	}
	start, length := lexical.ExcerptWindow(text, query, limit)
	hit.Offset, hit.Content = start, text[start:start+length]
	return hit
}

// QuotedMatch honors explicit phrases, including complete references whose
// suffix would otherwise disappear during tokenization.
func QuotedMatch(query, text string) bool {
	parts := strings.Split(query, `"`)
	for i := 1; i < len(parts)-1; i += 2 {
		phrase := strings.TrimSpace(parts[i])
		if phrase != "" && !strings.Contains(strings.ToLower(text), strings.ToLower(phrase)) {
			return false
		}
	}
	return true
}

// RelevantEvidence keeps exact Host-validated quotes; a wiki's first quotes may
// concern a different section. Stable ties preserve the original attribution.
func RelevantEvidence(in []Evidence, query string, limit int) []Evidence {
	out := append([]Evidence(nil), in...)
	terms := lexical.Terms(query)
	sort.SliceStable(out, func(i, j int) bool {
		return lexical.Relevance(terms, out[i].Quote) > lexical.Relevance(terms, out[j].Quote)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
