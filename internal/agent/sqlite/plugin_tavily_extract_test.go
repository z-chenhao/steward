package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/llm/memory"
	"github.com/z-chenhao/assistant/internal/plugin/webaccess"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/internal/tool"
	"github.com/z-chenhao/assistant/internal/webcontent/textlimit"
)

const tavilyFixtureSecret = "unit-test-tavily-credential"
const tavilyPublicURL = "https://go.dev/doc/"
const tavilyMissingURL = "https://go.dev/doc/steward-acceptance-missing"

func configureTavilyFixture(t *testing.T, cfg webaccess.Config, transport http.RoundTripper) func(*Store, *Runs) {
	t.Helper()
	return func(s *Store, r *Runs) {
		secrets := memory.New()
		if err := secrets.Put(context.Background(), cfg.TavilySecretRef, []byte(tavilyFixtureSecret)); err != nil {
			t.Fatal(err)
		}
		r.ConfigureWebAccess(cfg, nil, secrets)
		r.tavilyTransport = transport
		installRuntimeFeature(t, s, r, "web-access", webOwnerPolicy(5, 0))
	}
}

func tavilyFixtureCalls(urls ...string) []llm.ToolCall {
	args, _ := json.Marshal(webaccess.TavilyExtractRequest{URLs: urls})
	return []llm.ToolCall{{ID: "tavily-public-extract", Name: webaccess.TavilyExtractName, Arguments: string(args)}}
}

func TestWebAccessTavilyExtractApprovesExactSourcesAndPublishesSeparateReceipts(t *testing.T) {
	ctx := context.Background()
	cfg := webaccess.Config{SourceOrder: []string{"tavily"}, TavilySecretRef: "fixture-tavily"}
	// Public go.dev page title plus a synthetic suffix to exercise preview paging.
	content := "# Documentation - The Go Programming Language\n" + strings.Repeat("额外证据 ", 500) + "\nEnd of fixture."
	var sends atomic.Int32
	transport := webRoundTrip(func(r *http.Request) (*http.Response, error) {
		sends.Add(1)
		var wire struct {
			URLs                 []string `json:"urls"`
			Format               string   `json:"format"`
			ExtractDepth         string   `json:"extract_depth"`
			Query                string   `json:"query"`
			IncludePublishedDate bool     `json:"include_published_date"`
			IncludeUsage         bool     `json:"include_usage"`
		}
		if r.Method != http.MethodPost || r.URL.String() != "https://api.tavily.com/extract" || r.Header.Get("Authorization") != "Bearer "+tavilyFixtureSecret || json.NewDecoder(r.Body).Decode(&wire) != nil || !slices.Equal(wire.URLs, []string{tavilyMissingURL, tavilyPublicURL}) || wire.Format != "markdown" || wire.ExtractDepth != "basic" || wire.Query != "" || !wire.IncludePublishedDate || !wire.IncludeUsage {
			t.Error("unexpected Extract transport")
			return nil, errors.New("bad fixture request")
		}
		quote, _ := json.Marshal(content)
		return tavilyFixtureHTTP(200, `{"results":[{"url":"`+tavilyPublicURL+`","raw_content":`+string(quote)+`,"published_date":"2025-01-02","content":"A search summary"}],"failed_results":[{"url":"`+tavilyMissingURL+`","error":"`+tavilyFixtureSecret+`"}],"usage":{"credits":1}}`), nil
	})
	calls := tavilyFixtureCalls(tavilyMissingURL, tavilyPublicURL)
	s, r, claim, executor, exchange := admitPolicyRun(t, webaccess.Definitions(cfg), calls, false, configureTavilyFixture(t, cfg, transport))
	defer r.Release(ctx, claim)
	if _, err := executor.Execute(ctx, exchange, calls); !errors.Is(err, tool.ErrSuspended) || sends.Load() != 0 {
		t.Fatalf("dispatch before approval: %v, sends=%d", err, sends.Load())
	}
	approvePolicy(t, s, r)
	result, err := executor.Execute(ctx, exchange, calls)
	if err != nil || len(result) != 1 || result[0].Error != nil || sends.Load() != 1 {
		t.Fatal(result, err, sends.Load())
	}
	var envelope struct {
		webaccess.TavilyExtractEvidence
		ResponseID string `json:"responseId"`
		HasMore    bool   `json:"has_more"`
	}
	if err = json.Unmarshal([]byte(result[0].Text), &envelope); err != nil || envelope.ResponseID == "" || !envelope.HasMore || envelope.Provider != "tavily" || envelope.Operation != "extract" || !envelope.Untrusted || envelope.RetrievedAt == "" || envelope.Credits == nil || *envelope.Credits != 1 || len(envelope.Receipts) != 2 || len(envelope.Pages) != 1 {
		t.Fatal(result[0].Text, err)
	}
	missing, page := envelope.Receipts[0], envelope.Receipts[1]
	if missing.URL != tavilyMissingURL || missing.Status != "extraction_failed" || missing.PageIndex != nil || page.URL != tavilyPublicURL || page.Status != "extracted" || page.PageIndex == nil || *page.PageIndex != 0 || page.ContentHash != webaccess.Hash(content) || page.PublishedDate != "2025-01-02" || envelope.Pages[0].Text != textlimit.Prefix(content, 1024) || strings.Contains(result[0].Text, tavilyFixtureSecret) {
		t.Fatal(result[0].Text)
	}
	var stored []byte
	if err = s.Transaction(ctx, func(tx *sql.Tx) error {
		scope, err := runScope(ctx, tx, claim.RunID())
		if err != nil {
			return err
		}
		f, err := s.Artifacts().OpenFileTx(ctx, tx, scope, envelope.ResponseID)
		if err != nil {
			return err
		}
		body, err := f.Verify(ctx)
		if err != nil {
			return err
		}
		defer body.Close()
		stored, err = io.ReadAll(body)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var evidence webaccess.TavilyExtractEvidence
	if json.Unmarshal(stored, &evidence) != nil || len(evidence.Pages) != 1 || evidence.Pages[0].Text != content || strings.Contains(string(stored), "A search summary") || strings.Contains(string(stored), tavilyFixtureSecret) {
		t.Fatal("artifact failed source-byte or privacy checks")
	}
	if again, err := executor.Execute(ctx, exchange, calls); err != nil || len(again) != 1 || again[0].Text != result[0].Text || sends.Load() != 1 {
		t.Fatal("terminal receipt was not reused", err, sends.Load())
	}
}

func tavilyFixtureHTTP(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestWebAccessTavilyExtractStopsOnLimitsUnknownAndInvalidSources(t *testing.T) {
	ctx := context.Background()
	cfg := webaccess.Config{TavilySecretRef: "fixture-tavily"}
	for _, test := range []struct {
		name, target, body, want string
		status                   int
		sends                    int32
	}{
		{name: "limited", status: 429, target: tavilyPublicURL, want: "RESOURCE_LIMIT", sends: 1},
		{name: "oversized", status: 200, target: tavilyPublicURL, body: strings.Repeat("x", (2<<20)+1), want: "RESOURCE_LIMIT", sends: 1},
		{name: "summary only", status: 200, target: tavilyPublicURL, body: `{"results":[{"url":"` + tavilyPublicURL + `","content":"search summary"}],"failed_results":[]}`, sends: 1},
		{name: "source substituted", status: 200, target: tavilyPublicURL, body: `{"results":[{"url":"https://go.dev/blog/","raw_content":"wrong"}],"failed_results":[]}`, want: "PROVIDER_UNAVAILABLE", sends: 1},
		{name: "private address", target: "http://127.0.0.1/", want: "INVALID_ARGUMENT"},
		{name: "unknown", target: tavilyPublicURL, want: "UNKNOWN_SIDE_EFFECT", sends: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var sends atomic.Int32
			transport := webRoundTrip(func(*http.Request) (*http.Response, error) {
				sends.Add(1)
				if test.status == 0 {
					return nil, io.ErrUnexpectedEOF
				}
				return tavilyFixtureHTTP(test.status, test.body), nil
			})
			calls := tavilyFixtureCalls(test.target)
			s, r, claim, executor, exchange := admitPolicyRun(t, webaccess.Definitions(cfg), calls, false, configureTavilyFixture(t, cfg, transport))
			defer r.Release(ctx, claim)
			if _, err := executor.Execute(ctx, exchange, calls); !errors.Is(err, tool.ErrSuspended) {
				t.Fatal(err)
			}
			approvePolicy(t, s, r)
			for range 2 {
				result, err := executor.Execute(ctx, exchange, calls)
				if err != nil || len(result) != 1 || sends.Load() != test.sends || scalar(t, s, `SELECT count(*) FROM artifact`) != 0 {
					t.Fatal(result, err, sends.Load())
				}
				if test.want == "" {
					if result[0].Error != nil || !strings.Contains(result[0].Text, `"status":"missing_content"`) || strings.Contains(result[0].Text, "search summary") {
						t.Fatal(result)
					}
				} else if result[0].Error == nil || result[0].Error.Code != test.want {
					t.Fatal(result)
				}
			}
		})
	}
}

func TestWebAccessTavilyExtractApprovalKeepsFrozenGraphAcrossRollback(t *testing.T) {
	ctx := context.Background()
	cfg := webaccess.Config{TavilySecretRef: "fixture-tavily"}
	var sends atomic.Int32
	transport := webRoundTrip(func(*http.Request) (*http.Response, error) {
		sends.Add(1)
		return tavilyFixtureHTTP(200, `{"results":[],"failed_results":[{"url":"`+tavilyPublicURL+`"}]}`), nil
	})
	calls := tavilyFixtureCalls(tavilyPublicURL)
	s, r, claim, executor, exchange := admitPolicyRun(t, webaccess.Definitions(cfg), calls, false, configureTavilyFixture(t, cfg, transport))
	defer r.Release(ctx, claim)
	stop := keepRunClaim(r, claim)
	defer stop()
	if _, err := executor.Execute(ctx, exchange, calls); !errors.Is(err, tool.ErrSuspended) {
		t.Fatal(err)
	}
	h := rsi.Host{Catalog: r.plugins.Catalog, Store: s.Plugins()}
	first, err := h.Store.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selectWebVersion(t, h, first.Revision, "1.0.1", 5, 0)
	if err = s.Transaction(ctx, func(tx *sql.Tx) error {
		specs, err := r.pluginSpecs(ctx, tx, r.registry.Describe())
		if slices.ContainsFunc(specs, func(s tool.Spec) bool { return s.Name == webaccess.TavilyExtractName }) {
			t.Fatal("new scope can still discover retired Extract contract")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	approvePolicy(t, s, r)
	result, err := executor.Execute(ctx, exchange, calls)
	if err != nil || len(result) != 1 || result[0].Error != nil || sends.Load() != 1 || !strings.Contains(result[0].Text, `"status":"extraction_failed"`) {
		t.Fatal(result, err, sends.Load())
	}
	if scalar(t, s, `SELECT count(*) FROM rsi_run WHERE run_id=? AND graph_revision=?`, claim.RunID(), first.Revision) != 1 {
		t.Fatal("approval dispatched on the selected graph instead of the frozen graph")
	}
}

func TestWebAccessRemovedTavilyKeepsFrozenApprovalRecoverable(t *testing.T) {
	ctx := t.Context()
	old := webaccess.Config{SourceOrder: []string{"tavily"}, TavilySecretRef: "fixture-tavily"}
	calls := tavilyFixtureCalls(tavilyPublicURL)
	var sends atomic.Int32
	transport := webRoundTrip(func(*http.Request) (*http.Response, error) {
		sends.Add(1)
		return nil, errors.New("unexpected Tavily request")
	})
	s, r, provider, runID := preparePolicyRun(t, webaccess.Definitions(old), calls, false, configureTavilyFixture(t, old, transport))
	claim, executor, exchange := claimPolicyExchange(t, r, provider, runID)
	if _, err := executor.Execute(ctx, exchange, calls); !errors.Is(err, tool.ErrSuspended) {
		t.Fatalf("expected Tavily approval before restart: %v", err)
	}
	if err := r.Release(ctx, claim); err != nil {
		t.Fatal(err)
	}

	current := webaccess.Config{SourceOrder: []string{"exa"}}
	registry, err := tool.NewRegistry(webaccess.Definitions(current))
	if err != nil {
		t.Fatal(err)
	}
	r.ConfigureWebAccess(current, nil)
	r.tavilyTransport = transport
	r.registry = registry
	approvePolicy(t, s, r)
	provider.respond = func(llm.GenerationRequest) (llm.GenerationResult, error) {
		return llm.GenerationResult{Text: "The previous request has settled."}, nil
	}
	a := agent.Actor{Store: r, Provider: provider, Registry: registry}
	if err := a.Drain(ctx); err != nil {
		t.Fatal("removed Tavily prevented recovery", err)
	}
	if scalar(t, s, `SELECT count(*) FROM tool_invocation WHERE run_id=? AND tool_name=? AND status='failed' AND json_extract(error_json,'$.code')='PERMISSION_DENIED'`, runID, webaccess.TavilyExtractName) != 1 || sends.Load() != 0 {
		t.Fatal("old approval did not settle without dispatch", sends.Load())
	}
	if scalar(t, s, `SELECT count(*) FROM run WHERE run_id=? AND status='completed'`, runID) != 1 {
		t.Fatal("old Run did not finish")
	}
	if _, ok := registry.Resolve(webaccess.TavilyExtractName); ok {
		t.Fatal("new Runs can still discover Tavily")
	}
}

func TestWebAccessTavilyExtractLostClaimNeverDispatchesAgain(t *testing.T) {
	ctx := context.Background()
	cfg := webaccess.Config{TavilySecretRef: "fixture-tavily"}
	var sends atomic.Int32
	transport := webRoundTrip(func(*http.Request) (*http.Response, error) {
		sends.Add(1)
		return tavilyFixtureHTTP(200, `{"results":[{"url":"`+tavilyPublicURL+`","raw_content":"original content"}],"failed_results":[]}`), nil
	})
	calls := tavilyFixtureCalls(tavilyPublicURL)
	s, r, claim, executor, exchange := admitPolicyRun(t, webaccess.Definitions(cfg), calls, false, configureTavilyFixture(t, cfg, transport))
	if _, err := executor.Execute(ctx, exchange, calls); !errors.Is(err, tool.ErrSuspended) {
		t.Fatal(err)
	}
	approvePolicy(t, s, r)
	s.MainBoundary = func(point string) {
		if point == "after_tavily_extract_method" {
			s.MainBoundary = nil
			if err := r.Release(ctx, claim); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := executor.Execute(ctx, exchange, calls); !errors.Is(err, agent.ErrClaimLost) || sends.Load() != 1 {
		t.Fatalf("call was not lost after exactly one request: %v, sends=%d", err, sends.Load())
	}
	next, err := r.Claim(ctx, claim.RunID())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release(ctx, next)
	executor.Store = r.ToolStore(next)
	results, err := executor.Execute(ctx, exchange, calls)
	if err != nil || len(results) != 1 || results[0].Error == nil || results[0].Error.Code != "UNKNOWN_SIDE_EFFECT" || sends.Load() != 1 || scalar(t, s, `SELECT count(*) FROM artifact`) != 0 {
		t.Fatal(results, err, sends.Load())
	}
}
