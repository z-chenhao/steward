package sqlite

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/plugin/webaccess"
)

func TestLiveWebAccessExaEnglishAndChineseSources(t *testing.T) {
	if os.Getenv("STEWARD_WEB_ACCESS_LIVE") != "1" {
		t.Skip("explicit live-network opt-in")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	cfg := webaccess.Config{SourceOrder: []string{"exa"}}
	queries := []string{"RFC 9110 HTTP Semantics site:rfc-editor.org", "中华人民共和国民法典 全文 中国人大网 site:npc.gov.cn"}
	arguments, _ := json.Marshal(map[string]any{"queries": queries, "provider": "exa", "numResults": 3})
	calls := []llm.ToolCall{{ID: "exa-public-bilingual", Name: webaccess.SearchName, Arguments: string(arguments)}}
	s, r, claim, executor, exchange := admitPolicyRun(t, webaccess.Definitions(cfg), calls, false, func(s *Store, r *Runs) {
		r.ConfigureWebAccess(cfg, nil)
		installRuntimeFeature(t, s, r, "web-access", webOwnerPolicy(5, 0))
	})
	defer r.Release(context.Background(), claim)
	stop := keepRunClaim(r, claim)
	defer stop()
	results, err := executor.Execute(ctx, exchange, calls)
	if err != nil || len(results) != 1 || results[0].Error != nil || len(results[0].ArtifactRefs) != 1 {
		t.Fatal(results, err)
	}
	raw := readArtifact(t, s, toolRunScope(t, s, claim.RunID()), results[0].ArtifactRefs[0])
	var doc webaccess.Document
	if json.Unmarshal([]byte(raw), &doc) != nil || len(doc.Queries) != len(queries) || len(doc.Pages) != 0 {
		t.Fatal("invalid managed search evidence")
	}
	for i, result := range doc.Queries {
		if result.Query != queries[i] || result.Provider != "exa" || result.RetrievedAt == "" || !result.Untrusted || len(result.Sources) == 0 || len(result.Sources) > 3 || len(result.Attempts) != 1 || result.Attempts[0].Outcome != "completed" {
			t.Fatalf("query %d lost route, source limit or provenance", i)
		}
		match := false
		for _, source := range result.Sources {
			parsed, err := url.Parse(source.URL)
			if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" {
				t.Fatalf("query %d returned a non-HTTP(S) source", i)
			}
			if i == 0 && (parsed.Hostname() == "www.rfc-editor.org" || parsed.Hostname() == "rfc-editor.org") && strings.Contains(parsed.Path, "rfc9110") || i == 1 && strings.HasSuffix("."+parsed.Hostname(), ".npc.gov.cn") && strings.Contains(source.Title, "民法典") {
				match = true
				t.Logf("query %d official source %s", i, source.URL)
			}
		}
		if !match {
			t.Fatalf("query %d found no target source among %d results: %+v", i, len(result.Sources), result.Sources)
		}
	}
}
