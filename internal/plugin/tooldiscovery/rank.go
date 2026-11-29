package tooldiscovery

import (
	"strings"
	"unicode"

	"github.com/z-chenhao/assistant/internal/plugin/tooldiscovery/contract"
	"github.com/z-chenhao/assistant/internal/tool/discoveryv1"
)

func Rank(f contract.Facts, limit int) contract.Plan {
	result := contract.Plan{Entries: []contract.Entry{}}
	for _, index := range discoveryv1.Rank(f.Candidates, f.Query, limit) {
		candidate := f.Candidates[index]
		description := strings.TrimSpace(candidate.Description)
		start := len(candidate.Description) - len(strings.TrimLeftFunc(candidate.Description, unicode.IsSpace))
		line := strings.SplitN(description, "\n", 2)[0]
		length := len(line)
		ellipsis := false
		if len([]rune(line)) > 256 {
			length = len(string([]rune(line)[:256]))
			ellipsis = true
		}
		result.Entries = append(result.Entries, contract.Entry{Index: index, Offset: start, Length: length, Ellipsis: ellipsis})
	}
	return result
}
