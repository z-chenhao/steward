package trial

import (
	"context"
	"encoding/json"

	"github.com/z-chenhao/assistant/internal/agent"
	agentsqlite "github.com/z-chenhao/assistant/internal/agent/sqlite"
	"github.com/z-chenhao/assistant/internal/conversation"
	conversationsqlite "github.com/z-chenhao/assistant/internal/conversation/sqlite"
	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/internal/tool"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

type invoke func(context.Context, rsi.Host, string, Invocation) (string, json.RawMessage, error)

// The normal Run admission path requires a selected model snapshot. This
// offline stub supplies only that snapshot and never invokes a provider.
type offlineProbe struct{}

func (offlineProbe) Run(context.Context, llm.Profile) (llm.ProbeResult, error) {
	return llm.ProbeResult{Streaming: true, ToolCalls: true, Continuation: true, Cancellation: true, Clipping: true}, nil
}

type offlineProvider struct{ store *agentsqlite.Store }

func (p offlineProvider) Generate(ctx context.Context, req llm.GenerationRequest, _ func(llm.GenerationEvent)) (llm.GenerationResult, error) {
	out := llm.GenerationResult{Text: "Offline trial completed"}
	return out, p.store.Models().RecordUsageAnd(ctx, req, out, 0, nil, p.store.AcceptGeneration)
}
func (p offlineProvider) Continue(ctx context.Context, req llm.GenerationRequest, sink func(llm.GenerationEvent)) (llm.GenerationResult, error) {
	return p.Generate(ctx, req, sink)
}
func (offlineProvider) Cancel(context.Context, string) error  { return nil }
func (offlineProvider) Dispose(context.Context, string) error { return nil }

func openRuns(ctx context.Context, root string, store *agentsqlite.Store, catalog rsi.Catalog, instance string) (invoke, func(context.Context) error, func() error, error) {
	models := store.Models()
	profile, err := models.AddProfile(ctx, llm.ProfileInput{
		Name: "Offline trial", ProviderKind: "openai_compatible", Endpoint: "http://localhost:1/v1",
		WireAPI: "openai_completions", ModelID: "offline-trial", ContextWindow: 8192, MaxOutputTokens: 1024,
		Compatibility: llm.Compatibility{ToolResultFormat: "openai"}, Capabilities: llm.Capabilities{TextInput: true},
	})
	if err != nil {
		return nil, nil, nil, err
	}
	control := llm.Control{Store: models, Probe: offlineProbe{}, BridgeIdentity: "offline-trial"}
	if _, err := control.Test(ctx, profile.ProfileID); err != nil {
		return nil, nil, nil, err
	}
	diagnostics, err := store.Diagnostics(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := control.Select(ctx, profile.ProfileID, profile.Version, diagnostics.ConfigVersion); err != nil {
		return nil, nil, nil, err
	}
	history, err := conversationsqlite.Open(ctx, root)
	if err != nil {
		return nil, nil, nil, err
	}
	registry, err := tool.NewRegistry(nil)
	if err != nil {
		history.Close()
		return nil, nil, nil, err
	}
	runs := store.Runs(history, registry)
	runs.ConfigurePlugins(catalog)
	actor := agent.Actor{Store: runs, Registry: registry, Provider: offlineProvider{store: store}}
	return func(ctx context.Context, h rsi.Host, key string, call Invocation) (string, json.RawMessage, error) {
		run, err := runs.Submit(ctx, key, conversation.Text(key))
		if err != nil {
			return "", nil, err
		}
		out, err := h.Call(ctx, rsiplugin.Execution{RunID: run.RunID}, instance, call.Contract, key, call.Input)
		return run.RunID, out, err
	}, actor.Drain, history.Close, nil
}
