package task

import (
	"sort"

	"github.com/z-chenhao/assistant/internal/task/searchv1"
)

// Candidate text includes the anchor and retained instructions. Rank combines
// lexical matches and local distributional similarity: documents matching query
// terms supply co-occurring context terms, which retrieve related documents
// without exact query overlap. No provider, network, credentials or model wake
// is needed. This small-corpus ranker makes no cross-language embedding claim.
type Candidate struct {
	Summary Summary
	Text    string
}

func Rank(candidates []Candidate, query string, limit int) []Summary {
	text := make([]string, len(candidates))
	for i, candidate := range candidates {
		text[i] = candidate.Text
	}
	ranked := searchv1.Scores(text, query, searchv1.NativeOrder)
	statusRank := map[string]int{"active": 0, "paused": 1, "completed": 2, "cancelled": 3}
	sort.Slice(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		aSummary, bSummary := candidates[a.Index].Summary, candidates[b.Index].Summary
		if statusRank[aSummary.Status] != statusRank[bSummary.Status] {
			return statusRank[aSummary.Status] < statusRank[bSummary.Status]
		}
		if a.Value != b.Value {
			return a.Value > b.Value
		}
		if aSummary.UpdatedAt != bSummary.UpdatedAt {
			return aSummary.UpdatedAt > bSummary.UpdatedAt
		}
		return aSummary.TaskRef < bSummary.TaskRef
	})
	out := make([]Summary, 0, min(limit, len(ranked)))
	for _, v := range ranked {
		if len(out) == limit {
			break
		}
		out = append(out, candidates[v.Index].Summary)
	}
	return out
}
