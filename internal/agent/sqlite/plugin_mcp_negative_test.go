package sqlite

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/internal/tool/codemode"
)

func mcpNegativeResponse(req llm.GenerationRequest) (llm.GenerationResult, error) {
	if req.Messages[len(req.Messages)-1].Role == "tool" {
		return llm.GenerationResult{Text: "original effect status reported"}, nil
	}
	raw, _ := json.Marshal(map[string]string{"source": `return await tools.mcp__managed__send({text:"exact accepted original effect"});`})
	return calls(codemode.ToolName, string(raw)), nil
}

type mcpNegativeFixture struct {
	store    *Store
	runs     *Runs
	actor    agent.Actor
	provider *loopProvider
	peer     string
	catalog  rsi.Catalog
}

func prepareMCPNegativeApproval(t *testing.T, mode, version, reply string) mcpNegativeFixture {
	t.Helper()
	defs, peer := mcpPluginDefinitions(t)
	if err := os.WriteFile(filepath.Join(peer, "mcp-result.json"), []byte(reply), 0600); err != nil {
		t.Fatal(err)
	}
	s, r, a, p := childFixture(t, append(defs, codemode.Definition())...)
	r.ConfigureJavaScript(realCodeRuntime(t))
	catalog := rsi.NewCatalog(filepath.Dir(s.path))
	catalog.Launcher = runtimeFeatureHost(t)
	r.ConfigurePlugins(catalog)
	selectMCPVersion(t, rsi.Host{Catalog: catalog, Store: s.Plugins()}, "", version)
	p.respond = delegateToolWork(mcpNegativeResponse)
	sources := 0
	s.MainBoundary = func(point string) {
		if point == "after_mcp_source" {
			sources++
		}
	}
	mustSubmit(t, a, "mcp-negative-"+mode, "Perform the exact accepted action")
	mustDrain(t, a)
	if sources != 0 || scalar(t, s, `SELECT count(*) FROM approval WHERE status='pending'`) != 1 {
		t.Fatal("managed peer accessed before exact approval or approval missing", sources)
	}
	if _, err := os.Stat(filepath.Join(peer, "mcp-effects.jsonl")); !os.IsNotExist(err) {
		t.Fatal("peer changed before approval", err)
	}
	return mcpNegativeFixture{store: s, runs: r, actor: a, provider: p, peer: peer, catalog: catalog}
}

func TestMCPPluginActualMalformedReplyAndAcceptedBadMethodKeepOriginalEffectTruth(t *testing.T) {
	const originalReply = `{"content":[{"type":"text","text":"PRIVATE_MCP_DIAGNOSTIC"}]}`
	prepared := prepareMCPNegativeApproval(t, "original", "1.0.0", originalReply)
	root := snapshotLoopDatabases(t, prepared.store)
	if err := os.CopyFS(rsi.NewCatalog(root).Root, os.DirFS(prepared.catalog.Root)); err != nil {
		t.Fatal(err)
	}
	peerSeed := filepath.Join(t.TempDir(), "peer")
	if err := os.Rename(prepared.peer, peerSeed); err != nil {
		t.Fatal(err)
	}
	seed := mcpConfigurationSeed{root: root, peer: prepared.peer, peerSeed: peerSeed}
	prepared.provider.mu.Lock()
	originalRequests := append([]llm.GenerationRequest(nil), prepared.provider.requests...)
	prepared.provider.mu.Unlock()
	for _, mode := range []string{"null-content", "nontext", "null-error", "known-error", "known-error-method-failure", "bad-method"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			reply := originalReply
			switch mode {
			case "null-content":
				reply = `{"content":null}`
			case "nontext":
				reply = `{"content":[{"type":"image","data":"PRIVATE_MCP_DIAGNOSTIC"}]}`
			case "null-error":
				reply = `{"content":[{"type":"text","text":"PRIVATE_MCP_DIAGNOSTIC"}],"isError":null}`
			case "known-error", "known-error-method-failure":
				reply = `{"content":[{"type":"text","text":"PRIVATE_MCP_DIAGNOSTIC"}],"isError":true}`
			}
			var fixture mcpNegativeFixture
			switch mode {
			case "bad-method":
				fixture = prepareMCPNegativeApproval(t, mode, "1.5.0", reply)
			case "known-error-method-failure":
				fixture = prepareMCPNegativeApproval(t, mode, "1.6.0", reply)
			default:
				defs := seed.originalPeer(t)
				if err := os.WriteFile(filepath.Join(seed.peer, "mcp-result.json"), []byte(reply), 0600); err != nil {
					t.Fatal(err)
				}
				store, history := restoreLoopStores(t, seed.root)
				registry := childFixtureRegistry(t, taskFixtureRegistry(t), append(defs, codemode.Definition())...)
				runs := store.Runs(history, registry)
				runs.ConfigureJavaScript(realCodeRuntime(t))
				catalog := rsi.NewCatalog(store.DataRoot())
				catalog.Launcher = runtimeFeatureHost(t)
				runs.ConfigurePlugins(catalog)
				provider := &loopProvider{store: store, respond: delegateToolWork(mcpNegativeResponse), requests: append([]llm.GenerationRequest(nil), originalRequests...)}
				actor := agent.Actor{Store: runs, Provider: provider, Registry: registry, Ready: func(context.Context) bool { return true }}
				fixture = mcpNegativeFixture{store: store, runs: runs, actor: actor, provider: provider, peer: seed.peer}
			}
			s, r, a, p, root := fixture.store, fixture.runs, fixture.actor, fixture.provider, fixture.peer
			sources := 0
			s.MainBoundary = func(point string) {
				if point == "after_mcp_source" {
					sources++
				}
			}
			var approval, hash string
			if err := s.db.QueryRow(`SELECT approval_id,frozen_arguments_hash FROM approval WHERE status='pending'`).Scan(&approval, &hash); err != nil {
				t.Fatal(err)
			}
			if err := r.Decide(ctx, idAgent(t, s), approval, hash, "approved"); err != nil {
				t.Fatal(err)
			}
			mustDrain(t, a)
			if err := r.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			mustDrain(t, a)
			data, err := os.ReadFile(filepath.Join(root, "mcp-effects.jsonl"))
			if err != nil || strings.Count(string(data), "exact accepted original effect") != 1 || sources != 2 {
				t.Fatal("original dispatch count changed or native path used", string(data), sources, err)
			}
			if mode == "known-error" || mode == "known-error-method-failure" {
				if scalar(t, s, `SELECT count(*) FROM tool_invocation WHERE tool_name='mcp__managed__send' AND status='failed' AND replay_policy='never' AND attempt_count=1 AND json_extract(result_json,'$.error.code')='INVALID_ARGUMENT'`) != 1 {
					t.Fatal("actual peer error truth was replaced by plugin output")
				}
			} else if scalar(t, s, `SELECT count(*) FROM tool_invocation WHERE tool_name='mcp__managed__send' AND status='unknown' AND replay_policy='never' AND attempt_count=1`) != 1 {
				t.Fatal("malformed reply or bad method invented certainty")
			}
			p.mu.Lock()
			requests, _ := json.Marshal(p.requests)
			p.mu.Unlock()
			if strings.Contains(string(requests), "PRIVATE_MCP_DIAGNOSTIC") || scalar(t, s, `SELECT count(*) FROM tool_invocation WHERE instr(result_json,'PRIVATE_MCP_DIAGNOSTIC')>0`) != 0 {
				t.Fatal("unaccepted source or error body reached a model or public receipt")
			}
		})
	}
}
