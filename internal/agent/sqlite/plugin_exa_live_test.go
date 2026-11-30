package sqlite

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/plugin/webaccess"
)

func TestLiveWebAccessExaEnglishAndChineseSources(t *testing.T) {
	if os.Getenv("STEWARD_WEB_ACCESS_LIVE") != "1" {
		t.Skip("explicit live-network opt-in")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
	defer cancel()
	cfg := webaccess.Config{SourceOrder: []string{"exa"}}
	cases := []struct {
		query, host, marker string
		match               func(*url.URL, string) bool
	}{
		{"RFC 9110 HTTP Semantics site:rfc-editor.org", "rfc-editor.org", "stateless application-", func(u *url.URL, _ string) bool { return strings.Contains(u.Path, "rfc9110") }},
		{"中华人民共和国民法典 全文 中国人大网 site:npc.gov.cn", "npc.gov.cn", "民法典", func(_ *url.URL, title string) bool { return strings.Contains(title, "民法典") }},
		{"Go go:embed how to include files starting with dot or underscore", "go.dev", "all:", func(u *url.URL, _ string) bool { return u.Path == "/embed" || u.Path == "/pkg/embed/" }},
		{"site:gov.cn 中国慈善法 2023年修正 施行日期 全文", "gov.cn", "2024年9月5日", func(_ *url.URL, title string) bool { return strings.Contains(title, "慈善法") }},
	}
	queries := make([]string, len(cases))
	for i, item := range cases {
		queries[i] = item.query
	}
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
	if dir := os.Getenv("STEWARD_WEB_ACCESS_LIVE_EVIDENCE"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, "exa-search-artifact.json"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var doc webaccess.Document
	if json.Unmarshal([]byte(raw), &doc) != nil || len(doc.Queries) != len(queries) || len(doc.Pages) != 0 {
		t.Fatal("invalid managed search evidence")
	}
	for i, result := range doc.Queries {
		if result.Query != queries[i] || result.Provider != "exa" || result.RetrievedAt == "" || !result.Untrusted || len(result.Sources) == 0 || len(result.Sources) > 3 || len(result.Attempts) != 1 || result.Attempts[0].Outcome != "completed" {
			t.Errorf("query %d lost route, source limit or provenance: attempts=%v sources=%d", i, result.Attempts, len(result.Sources))
			continue
		}
		rank := 0
		for j, source := range result.Sources {
			parsed, err := url.Parse(source.URL)
			if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" {
				t.Fatalf("query %d returned a non-HTTP(S) source", i)
			}
			if rank == 0 && strings.HasSuffix("."+parsed.Hostname(), "."+cases[i].host) && cases[i].match(parsed, source.Title) && excerptContains(result.Text, source.URL, cases[i].marker) {
				rank = j + 1
				t.Logf("query %d official source at rank %d: %s", i, rank, source.URL)
			}
		}
		if rank == 0 {
			t.Errorf("query %d lacked expected official source or excerpt marker %q: %+v", i, cases[i].marker, result.Sources)
		}
		if result.Freshness != "provider_managed_unknown" || result.Cost == "" || result.Usage != nil {
			t.Errorf("query %d misrepresented freshness or usage", i)
		}
	}
}

func excerptContains(text, sourceURL, marker string) bool {
	_, after, ok := strings.Cut(text, "\nURL: "+sourceURL+"\n")
	if !ok {
		return false
	}
	excerpt, _, _ := strings.Cut(after, "\nTitle:")
	return strings.Contains(strings.ToLower(excerpt), strings.ToLower(marker))
}

func TestWebAccessExaThrottlingAndStrictFilters(t *testing.T) {
	const endpoint = "https://mcp.exa.ai/mcp"
	const sourceURL = "https://example.com/source"
	var calls, messages atomic.Int32
	client := &http.Client{Transport: webRoundTrip(func(req *http.Request) (*http.Response, error) {
		messages.Add(1)
		if req.URL.String() != endpoint || req.Header.Get("Authorization") != "" {
			t.Error("unexpected Exa destination or credential")
		}
		var rpc struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Arguments struct {
					Query string `json:"query"`
				} `json:"arguments"`
			} `json:"params"`
		}
		if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil {
			return nil, err
		}
		reply := func(status int, value any) *http.Response {
			body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": rpc.ID, "result": value})
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(body))), Request: req}
		}
		switch rpc.Method {
		case "initialize":
			return reply(200, map[string]string{"protocolVersion": "2025-03-26"}), nil
		case "notifications/initialized":
			return reply(202, nil), nil
		case "tools/list":
			return reply(200, json.RawMessage(`{"tools":[{"name":"web_search_exa","inputSchema":{"properties":{"query":{"type":"string"}}}}]}`)), nil
		case "tools/call":
			calls.Add(1)
			if strings.HasPrefix(rpc.Params.Arguments.Query, "throttled") {
				res := reply(429, nil)
				res.Header.Set("Retry-After", "120")
				return res, nil
			}
			if rpc.Params.Arguments.Query != "fresh query after throttle" {
				t.Error("unexpected query reached Exa")
			}
			return reply(200, map[string]any{"content": []map[string]string{{"type": "text", "text": "Title: Source link only\nURL: " + sourceURL}}}), nil
		default:
			t.Error("unexpected Exa protocol operation", rpc.Method)
			return reply(500, nil), nil
		}
	})}
	cfg := webaccess.Config{SourceOrder: []string{"exa"}}
	toolCalls := []llm.ToolCall{
		{ID: "exa-throttled", Name: webaccess.SearchName, Arguments: `{"provider":"exa","queries":["throttled one","throttled two","fresh query after throttle"]}`},
		{ID: "exa-strict-domain", Name: webaccess.SearchName, Arguments: `{"provider":"exa","query":"domain filter","domainFilter":["example.com"]}`},
		{ID: "exa-strict-date", Name: webaccess.SearchName, Arguments: `{"provider":"exa","query":"date filter","recencyFilter":"day"}`},
	}
	ctx := context.Background()
	s, r, claim, executor, exchange := admitPolicyRun(t, webaccess.Definitions(cfg), toolCalls, false, func(s *Store, r *Runs) {
		r.ConfigureWebAccess(cfg, nil)
		r.webSourceRead = func(c context.Context, source string, q webaccess.SearchQuery, hosted webaccess.QuerySearch) (webaccess.SourceObservation, error) {
			return webaccess.ReadSourceFacts(c, cfg, source, q, hosted, nil, client)
		}
		installRuntimeFeature(t, s, r, "web-access", webOwnerPolicy(5, 0))
	})
	defer r.Release(ctx, claim)
	stop := keepRunClaim(r, claim)
	defer stop()
	wantCodes := [][]string{{"RATE_LIMITED", "RATE_LIMITED", "completed"}, {"WEB_FILTERS_UNSUPPORTED"}, {"WEB_FILTERS_UNSUPPORTED"}}
	results, err := executor.Execute(ctx, exchange, toolCalls)
	if err != nil || len(results) != len(wantCodes) {
		t.Fatal(results, err)
	}
	scope := toolRunScope(t, s, claim.RunID())
	for i, result := range results {
		var envelope webaccess.ResearchEnvelope
		if result.Error != nil || len(result.ArtifactRefs) != 1 || json.Unmarshal([]byte(result.Text), &envelope) != nil {
			t.Fatal(result)
		}
		raw := readArtifact(t, s, scope, result.ArtifactRefs[0])
		var doc webaccess.Document
		if json.Unmarshal([]byte(raw), &doc) != nil || len(doc.Pages) != 0 || len(doc.Queries) != len(wantCodes[i]) {
			t.Fatal(raw)
		}
		errorCount := 0
		for j, item := range doc.Queries {
			wantCode := wantCodes[i][j]
			if len(item.Attempts) != 1 || item.Attempts[0] != (webaccess.Attempt{Provider: "exa", Outcome: wantCode}) {
				t.Fatal(item)
			}
			if wantCode == "completed" {
				if len(item.Sources) != 1 || item.Sources[0].URL != sourceURL || item.RetrievedAt == "" {
					t.Fatal(item)
				}
				continue
			}
			if len(item.Sources) != 0 || item.Text != "" || item.Provider != "" || errorCount >= len(envelope.Errors) || envelope.Errors[errorCount].Code != wantCode {
				t.Fatal(item, envelope.Errors)
			}
			errorCount++
		}
		if len(envelope.Errors) != errorCount {
			t.Fatal(envelope.Errors)
		}
	}
	if calls.Load() != 3 || messages.Load() != 12 {
		t.Fatal("unexpected Exa retries or weakened strict filtering", calls.Load(), messages.Load())
	}
	t.Log("managed receipts recorded two RATE_LIMITED outcomes, a successful source-only query, and both strict filter rejections without network dispatch")
}
