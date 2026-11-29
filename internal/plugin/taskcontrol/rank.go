package taskcontrol

import (
	"sort"

	"github.com/z-chenhao/assistant/internal/plugin/taskcontrol/contract"
	"github.com/z-chenhao/assistant/internal/task/searchv1"
)

// Candidate text includes the anchor and retained instructions. Rank combines
// lexical matches and local distributional similarity: documents matching query
// terms supply co-occurring context terms, which retrieve related documents
// without exact query overlap. No provider, network, credentials or model wake
// is needed. This small-corpus ranker makes no cross-language embedding claim.

func Rank(f contract.SearchFacts) contract.SearchPlan {
	candidates, query, limit := f.Candidates, f.Query, f.Limit
	text := make([]string, len(candidates))
	for i, candidate := range candidates {
		text[i] = candidate.Text
	}
	ranked := searchv1.Scores(text, query, searchv1.SortedOrder)
	statusRank := map[string]int{"active": 0, "paused": 1, "completed": 2, "cancelled": 3}
	sort.Slice(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		if statusRank[candidates[a.Index].Status] != statusRank[candidates[b.Index].Status] {
			return statusRank[candidates[a.Index].Status] < statusRank[candidates[b.Index].Status]
		}
		if a.Value != b.Value {
			return a.Value > b.Value
		}
		if candidates[a.Index].UpdatedAt != candidates[b.Index].UpdatedAt {
			return candidates[a.Index].UpdatedAt > candidates[b.Index].UpdatedAt
		}
		return a.Index < b.Index
	})
	out := make([]int, 0, min(limit, len(ranked)))
	for _, v := range ranked {
		if len(out) == limit {
			break
		}
		out = append(out, v.Index)
	}
	return contract.SearchPlan{Indices: out}
}
