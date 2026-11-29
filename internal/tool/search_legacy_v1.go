package tool

import (
	"strings"

	"github.com/z-chenhao/assistant/internal/tool/discoveryv1"
)

// SearchToolsLegacyV1 serves native embeddings (including native Skill catalogs),
// selected prior23 installations, and retained pre-opt-in Runs/descendants.
// Remove only after these consumers retire; managed Runs cannot fall back here.
// It ranks frozen, unactivated capabilities. BM25, identifier terms,
// namespace hints and exact-name preference follow Pi 1.5.0's discovery model.
func SearchToolsLegacyV1(specs []Spec, loaded []string, query string, limit int) SearchResult {
	active := map[string]bool{}
	for _, name := range loaded {
		active[name] = true
	}
	var candidates []discoveryv1.Candidate
	var indices []int
	for i, spec := range specs {
		if !spec.Searchable() || active[spec.Name] {
			continue
		}
		indices = append(indices, i)
		candidates = append(candidates, discoveryv1.Candidate{
			Name: spec.Name, Description: spec.Description, Schema: spec.InputSchema,
			Namespace: spec.Provider, NamespaceDescription: spec.NamespaceDescription,
		})
	}
	result := SearchResult{Loaded: []string{}, Tools: []ToolMatch{}}
	for _, index := range discoveryv1.Rank(candidates, query, limit) {
		spec := specs[indices[index]]
		line := strings.SplitN(strings.TrimSpace(spec.Description), "\n", 2)[0]
		if len([]rune(line)) > 256 {
			line = string([]rune(line)[:256]) + "…"
		}
		if !spec.CodeModeOnly {
			result.Loaded = append(result.Loaded, spec.Name)
		}
		result.Tools = append(result.Tools, ToolMatch{Name: spec.Name, Description: line})
	}
	return result
}
