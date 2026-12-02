package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/agent"
	contextbuilder "github.com/z-chenhao/assistant/internal/context"
	"github.com/z-chenhao/assistant/internal/conversation"
	conversationsqlite "github.com/z-chenhao/assistant/internal/conversation/sqlite"
	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/tool"
)

type loopProvider struct {
	store      *Store
	mu         sync.Mutex
	requests   []llm.GenerationRequest
	respond    func(llm.GenerationRequest) (llm.GenerationResult, error)
	onGenerate func(context.Context)
}

func (p *loopProvider) Generate(ctx context.Context, r llm.GenerationRequest, sink func(llm.GenerationEvent)) (llm.GenerationResult, error) {
	if p.onGenerate != nil {
		p.onGenerate(ctx)
	}
	p.mu.Lock()
	p.requests = append(p.requests, r)
	p.mu.Unlock()
	result, err := p.respond(r)
	if accepted := p.store.Models().RecordUsageAnd(ctx, r, result, time.Millisecond, err, p.store.AcceptGeneration); accepted != nil {
		return llm.GenerationResult{}, accepted
	}
	if err == nil && sink != nil {
		sink(llm.GenerationEvent{Kind: "completed", GenerationID: r.GenerationID})
	}
	return result, err
}
func (p *loopProvider) Continue(ctx context.Context, r llm.GenerationRequest, sink func(llm.GenerationEvent)) (llm.GenerationResult, error) {
	return p.Generate(ctx, r, sink)
}
func (p *loopProvider) Cancel(context.Context, string) error  { return nil }
func (p *loopProvider) Dispose(context.Context, string) error { return nil }

func activateLoop(t *testing.T, s *Store, input llm.ProfileInput) llm.Profile {
	t.Helper()
	ctx := context.Background()
	p, err := s.Models().AddProfile(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	c := control(s)
	if _, err = c.Test(ctx, p.ProfileID); err != nil {
		t.Fatal(err)
	}
	d, err := s.Diagnostics(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Select(ctx, p.ProfileID, p.Version, d.ConfigVersion); err != nil {
		t.Fatal(err)
	}
	p, err = s.Models().Profile(ctx, p.ProfileID)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func loopFixture(t *testing.T) (*Store, *Runs, *conversationsqlite.Store, agent.Actor, *loopProvider) {
	t.Helper()
	s := openStateFixture(t)
	activateLoop(t, s, modelInput())
	h, err := conversationsqlite.Open(context.Background(), filepath.Dir(s.path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	// Main exercises a read-only evidence fixture, never a business/MCP capability.
	definition, _ := tool.FixtureRegistry().Resolve("mcp__fixture__echo")
	definition.Spec.Name = "builtin__artifact_search"
	registry, err := tool.NewRegistry([]tool.Definition{definition})
	if err != nil {
		t.Fatal(err)
	}
	r := s.Runs(h, registry)
	p := &loopProvider{store: s, respond: func(request llm.GenerationRequest) (llm.GenerationResult, error) {
		last := request.Messages[len(request.Messages)-1]
		if len(request.Tools) == 0 && strings.Contains(last.Text, contextbuilder.SummaryEvidenceMarker) {
			return llm.GenerationResult{Text: "Earlier exchanges were answered."}, nil
		}
		if last.Role == "tool" || last.Origin == "runtime" && last.Source != nil && last.Source.Kind == "tool_results" {
			return llm.GenerationResult{Text: "result: " + last.Text}, nil
		}
		if !contextbuilder.IsInput(last) {
			return llm.GenerationResult{}, llm.InvalidProviderResponse
		}
		return echoLoopInput(last.Text), nil
	}}
	a := agent.Actor{Store: r, Provider: p, Registry: registry, Ready: func(context.Context) bool { return true }}
	return s, r, h, a, p
}

func snapshotLoopDatabases(t *testing.T, store *Store) string {
	t.Helper()
	ctx := t.Context()
	seed := t.TempDir()
	if _, err := store.db.ExecContext(ctx, "VACUUM INTO ?", filepath.Join(seed, "state.db")); err != nil {
		t.Fatal(err)
	}
	history, err := sql.Open("sqlite", filepath.Join(filepath.Dir(store.path), "conversation.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = history.ExecContext(ctx, "VACUUM INTO ?", filepath.Join(seed, "conversation.db"))
	if err = errors.Join(err, history.Close()); err != nil {
		t.Fatal(err)
	}
	return seed
}

func restoreLoopStores(t *testing.T, seed string) (*Store, *conversationsqlite.Store) {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(seed)); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	history, err := conversationsqlite.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = history.Close() })
	return s, history
}

func echoLoopInput(text string) llm.GenerationResult {
	args, _ := json.Marshal(struct {
		Text string `json:"text"`
	}{text})
	return llm.GenerationResult{ToolCalls: []llm.ToolCall{{ID: "same-id", Name: "builtin__artifact_search", Arguments: string(args)}}}
}

// Match the production actor's lease renewal for tests driving a Run directly.
func keepRunClaim(r *Runs, claim agent.RunClaim) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(leaseDuration / 4)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if r.Renew(ctx, claim) != nil {
					return
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

func mustSubmit(t *testing.T, a agent.Actor, key, text string) agent.Receipt {
	t.Helper()
	receipt, err := a.Submit(context.Background(), key, text)
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}
func mustDrain(t *testing.T, a agent.Actor) {
	t.Helper()
	if err := a.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func scalar(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLoopHostLeavesRoomForBridgeGenerationAndCleanup(t *testing.T) {
	_, _, _, actor, provider := loopFixture(t)
	provider.respond = func(llm.GenerationRequest) (llm.GenerationResult, error) {
		return llm.GenerationResult{Text: "done"}, nil
	}
	var budget time.Duration
	provider.onGenerate = func(ctx context.Context) {
		if deadline, ok := ctx.Deadline(); ok {
			budget = time.Until(deadline)
		}
	}
	mustSubmit(t, actor, "provider-budget", "check the generation deadline")
	mustDrain(t, actor)
	if budget < 185*time.Second {
		t.Fatalf("generation budget %v cannot cover the Bridge's 180-second deadline and cleanup", budget)
	}
}

func TestLoopConcurrentIngressOneMainAndIdempotentConversation(t *testing.T) {
	const inputCount = 32
	s, r, h, a, p := loopFixture(t)
	// Hold the first tool until the model sees its real pending receipt. The
	// remaining calls can finish either before or after their synchronous window.
	deferred := make(chan struct{})
	release := sync.OnceFunc(func() { close(deferred) })
	t.Cleanup(release)
	definition, _ := a.Registry.Resolve("builtin__artifact_search")
	execute := definition.Execute
	var first sync.Once
	definition.Execute = func(ctx context.Context, args string) tool.Result {
		first.Do(func() {
			select {
			case <-deferred:
			case <-ctx.Done():
			}
		})
		return execute(ctx, args)
	}
	registry, err := tool.NewRegistry([]tool.Definition{definition})
	if err != nil {
		t.Fatal(err)
	}
	a.Registry, r.registry = registry, registry
	respond := p.respond
	inputRequests := make(map[string]int, inputCount)
	lastInputRef := ""
	p.respond = func(request llm.GenerationRequest) (llm.GenerationResult, error) {
		last := request.Messages[len(request.Messages)-1]
		if last.Role == "tool" && strings.Contains(last.Text, `"status":"pending"`) {
			release()
		}
		if len(request.Tools) > 0 {
			// Deferred tool evidence can follow the current user input.
			for i := len(request.Messages) - 1; i >= 0; i-- {
				msg := request.Messages[i]
				if !contextbuilder.IsInput(msg) {
					continue
				}
				if msg.Source == nil || msg.Source.Ref == "" {
					return llm.GenerationResult{}, llm.InvalidProviderResponse
				}
				if msg.Source.Ref != lastInputRef {
					lastInputRef = msg.Source.Ref
					inputRequests[msg.Text]++
					return echoLoopInput(msg.Text), nil
				}
				break
			}
		}
		return respond(request)
	}
	ctx := context.Background()
	other, err := Open(ctx, filepath.Dir(s.path))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	a2 := a
	a2.Store = other.Runs(h, a.Registry)
	var wg sync.WaitGroup
	receipts := make(chan agent.Receipt, inputCount)
	errs := make(chan error, inputCount)
	for i := range inputCount {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			actor := a
			if i%2 == 1 {
				actor = a2
			}
			receipt, err := actor.Submit(ctx, fmt.Sprint(i), fmt.Sprintf("message %d", i))
			receipts <- receipt
			errs <- err
		}(i)
	}
	wg.Wait()
	close(receipts)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	id := ""
	for receipt := range receipts {
		if id == "" {
			id = receipt.RunID
		}
		if receipt.RunID != id {
			t.Fatal("multiple Main Runs")
		}
	}
	if scalar(t, s, `SELECT count(*) FROM run`) != 1 {
		t.Fatal("multiple persisted runs")
	}
	replayed := mustSubmit(t, a, "0", "message 0")
	if replayed.RunID != id {
		t.Fatal("retry created a new run")
	}
	if _, err := a.Submit(ctx, "0", "changed"); !errors.Is(err, conversation.ErrConflict) {
		t.Fatal("accepted parameter drift", err)
	}
	mustDrain(t, a)
	if err = r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	messages, err := h.List(ctx, idAgent(t, s))
	if err != nil {
		t.Fatal(err)
	}
	seenGenerations := make(map[string]bool, len(p.requests))
	pendingRequests, receivedDeferred := 0, false
	for _, request := range p.requests {
		if seenGenerations[request.GenerationID] {
			t.Fatal("provider replayed a frozen generation", request.GenerationID)
		}
		seenGenerations[request.GenerationID] = true
		last := request.Messages[len(request.Messages)-1]
		if last.Role == "tool" && strings.Contains(last.Text, `"status":"pending"`) {
			pendingRequests++
		}
		for _, message := range request.Messages {
			receivedDeferred = receivedDeferred || message.Source != nil && message.Source.Kind == "tool_results"
		}
	}
	if pendingRequests == 0 || !receivedDeferred {
		t.Fatal("model did not receive the held tool's pending receipt and deferred result")
	}
	if len(inputRequests) != inputCount {
		t.Fatalf("provider saw %d distinct inputs, want %d", len(inputRequests), inputCount)
	}
	for i := range inputCount {
		if input := fmt.Sprintf("message %d", i); inputRequests[input] != 1 {
			t.Fatalf("provider saw %q %d times", input, inputRequests[input])
		}
	}
	invocations := scalar(t, s, `SELECT count(*) FROM tool_invocation`)
	uniqueResults := scalar(t, s, `SELECT count(DISTINCT arguments_json) FROM tool_invocation WHERE status='succeeded' AND attempt_count=1`)
	if invocations != inputCount || uniqueResults != inputCount {
		t.Fatalf("got %d invocations and %d distinct single-attempt results, want %d each", invocations, uniqueResults, inputCount)
	}
	// A pending receipt can receive its own acknowledgement before the final
	// result arrives. Every committed reply still needs exactly one delivery.
	deliveries := scalar(t, s, `SELECT count(*) FROM delivery_request`)
	matched := scalar(t, s, `SELECT count(*) FROM main_reply JOIN delivery_request USING(message_id, delivery_id)`)
	if deliveries < inputCount || deliveries > inputCount+pendingRequests || matched != deliveries || len(messages) != inputCount+deliveries {
		t.Fatalf("conversation=%d deliveries=%d matched=%d pending acknowledgements=%d", len(messages), deliveries, matched, pendingRequests)
	}
	for i, m := range messages {
		role := "user"
		if i >= inputCount {
			role = "assistant"
		}
		if m.Sequence != int64(i+1) || m.Role != role {
			t.Fatalf("conversation message %d: sequence=%d role=%s, want %s", i, m.Sequence, m.Role, role)
		}
	}
	if scalar(t, s, `SELECT count(*) FROM run WHERE status='completed'`) != 1 {
		t.Fatal("run not complete")
	}
	before := len(p.requests)
	mustDrain(t, a)
	if len(p.requests) != before {
		t.Fatal("terminal run replayed")
	}
	for _, query := range []string{`UPDATE run SET status='running',ended_at=NULL,version=version+1`, `DELETE FROM run`, `UPDATE capability_snapshot SET can_spawn_agents=1`, `DELETE FROM capability_snapshot`, `UPDATE model_generation SET status='pending'`, `UPDATE tool_invocation SET status='running',version=version+1`} {
		if _, err = s.db.Exec(query); err == nil {
			t.Fatal("mutated frozen or terminal record", query)
		}
	}
}
func idAgent(t *testing.T, s *Store) string {
	t.Helper()
	d, err := s.Diagnostics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return d.AgentID
}

func TestLoopSteeringAtBoundaryAndProfileSwitchOnlyNewRuns(t *testing.T) {
	s, r, h, a, p := loopFixture(t)
	first := mustSubmit(t, a, "first", "original")
	legacyMainInputs(t, r, first.RunID)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	entered, release := make(chan struct{}), make(chan struct{})
	firstToolFinished := make(chan struct{})
	var finishFirst sync.Once
	a.Sink = func(event agent.Event) {
		if event.Kind == "tool_execution_end" {
			finishFirst.Do(func() { close(firstToolFinished) })
		}
	}
	original := p.respond
	once := sync.Once{}
	var lastInputRef string
	p.respond = func(request llm.GenerationRequest) (llm.GenerationResult, error) {
		once.Do(func() {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		})
		for i := len(request.Messages) - 1; i >= 0; i-- {
			message := request.Messages[i]
			if !contextbuilder.IsInput(message) {
				continue
			}
			if message.Source == nil || message.Source.Ref == "" {
				return llm.GenerationResult{}, llm.InvalidProviderResponse
			}
			if message.Source.Ref != lastInputRef {
				lastInputRef = message.Source.Ref
				if message.Text == "steer two" {
					select {
					case <-firstToolFinished:
					case <-ctx.Done():
						return llm.GenerationResult{}, ctx.Err()
					}
				}
				return echoLoopInput(message.Text), nil
			}
			break
		}
		return original(request)
	}
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- a.Drain(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	second := mustSubmit(t, a, "second", "steer one")
	third := mustSubmit(t, a, "third", "steer two")
	if second.RunID != first.RunID || third.RunID != first.RunID {
		t.Fatal("busy Main spawned another run")
	}
	input := modelInput()
	input.ModelID = "new-model"
	input.Endpoint = "http://127.0.0.1:9876/v1"
	newProfile := activateLoop(t, s, input)
	if _, err := r.Claim(context.Background(), first.RunID); !errors.Is(err, agent.ErrBusy) {
		t.Fatal("stole live claim", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(p.requests) != 3 {
		t.Fatal("steering was not batched at tool boundary", len(p.requests))
	}
	for _, request := range p.requests {
		if request.Snapshot.ProfileID == newProfile.ProfileID {
			t.Fatal("active Run switched model")
		}
	}
	var inputs []string
	for _, message := range p.requests[1].Messages {
		if contextbuilder.IsInput(message) {
			inputs = append(inputs, message.Text)
		}
	}
	if len(inputs) != 3 || inputs[0] != "original" || inputs[1] != "steer one" || inputs[2] != "steer two" {
		t.Fatal("steering joined, reordered or lost", inputs)
	}
	if scalar(t, s, `SELECT count(*) FROM delivery_request`) != 1 {
		t.Fatal("stale generation delivered")
	}
	if scalar(t, s, `SELECT count(*) FROM tool_invocation WHERE provider_call_id='same-id' AND status='succeeded'`) != 2 {
		t.Fatal("exchange-local call IDs collided")
	}
	next := mustSubmit(t, a, "fourth", "new run")
	if next.RunID == first.RunID {
		t.Fatal("revived completed run")
	}
	mustDrain(t, a)
	if p.requests[len(p.requests)-1].Snapshot.ProfileID != newProfile.ProfileID {
		t.Fatal("new run did not use new model")
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	messages, err := h.List(context.Background(), idAgent(t, s))
	if err != nil || len(messages) != 6 {
		t.Fatal("history", len(messages), err)
	}
}

func TestLoopOldClaimsFenceEveryMutationAndModelAcceptance(t *testing.T) {
	s, r, _, a, _ := loopFixture(t)
	ctx := context.Background()
	receipt := mustSubmit(t, a, "first", "input")
	old, err := r.Claim(ctx, receipt.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Initialize(ctx, old); err != nil {
		t.Fatal(err)
	}
	run, err := r.Load(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Complete(ctx, old, run.Version); !errors.Is(err, agent.ErrConflict) {
		t.Fatal("completed before semantic delivery", err)
	}
	inputs, err := r.Steering(ctx, old, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range inputs {
		run.Checkpoint.Messages = append(run.Checkpoint.Messages, agent.AgentMessage{Type: "user", Content: i.Message.Content})
		run.Checkpoint.InputSequence = i.Sequence
	}
	if err = r.Checkpoint(ctx, old, run.Version, run.Checkpoint); err != nil {
		t.Fatal(err)
	}
	run, _ = r.Load(ctx, old)
	generation, err := r.Generation(ctx, old, run)
	if err != nil {
		t.Fatal(err)
	}
	// A fixture clock advance affects only the exact test Run's lease.
	if _, err = s.db.Exec(`UPDATE run_claim SET expires_at=0 WHERE run_id=?`, receipt.RunID); err != nil {
		t.Fatal(err)
	}
	current, err := r.Claim(ctx, receipt.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.Load(ctx, old); !errors.Is(err, agent.ErrClaimLost) || got.ID != "" {
		t.Fatal("expired claim loaded the current Run", got.ID, err)
	}
	if _, err := r.Trace(ctx, old, agent.Event{Kind: "agent_start", OccurredAt: time.Now()}); !errors.Is(err, agent.ErrClaimLost) {
		t.Fatal("expired claim wrote a Run trace", err)
	}
	checks := []func() error{
		func() error { _, err := r.StopRequested(ctx, old); return err },
		func() error { _, err := r.SettleStop(ctx, old); return err },
		func() error { return r.Renew(ctx, old) }, func() error { return r.Release(ctx, old) }, func() error { return r.Checkpoint(ctx, old, run.Version, run.Checkpoint) }, func() error { return r.Wait(ctx, old, run.Version, "resource") }, func() error { return r.Fail(ctx, old, run.Version, "PROVIDER_UNAVAILABLE") }, func() error { _, err := r.Complete(ctx, old, run.Version); return err }, func() error {
			_, err := r.ToolStore(old).Accept(ctx, generation.Request.GenerationID, nil, a.Registry.Describe())
			return err
		},
		func() error {
			return s.Models().RecordUsageAnd(ctx, generation.Request, llm.GenerationResult{Text: "late"}, 0, nil, s.AcceptGeneration)
		},
		func() error { return r.ToolStore(old).Start(ctx, "not-found") },
		func() error { return r.ToolStore(old).Finish(ctx, "not-found", tool.Result{Text: "late"}) },
		func() error { _, err := r.PrepareReply(ctx, old, run); return err },
		func() error { return r.DeliverReply(ctx, old, run) },
	}
	for i, check := range checks {
		if err := check(); !errors.Is(err, agent.ErrClaimLost) {
			t.Fatalf("old claim write %d: %v", i, err)
		}
	}
	if scalar(t, s, `SELECT count(*) FROM provider_usage`) != 0 {
		t.Fatal("late completion committed usage")
	}
	currentRun, err := r.Load(ctx, current)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Checkpoint(ctx, current, currentRun.Version-1, currentRun.Checkpoint); !errors.Is(err, agent.ErrConflict) {
		t.Fatal("CAS accepted stale version", err)
	}
	if err = r.Wait(ctx, current, currentRun.Version, "invalid"); !errors.Is(err, agent.ErrConflict) {
		t.Fatal("illegal wait reason")
	}
	if err = r.Wait(ctx, current, currentRun.Version, "resource"); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := r.Claim(ctx, receipt.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Release(ctx, reclaimed); err != nil {
		t.Fatal(err)
	}
}

func TestLoopToolRejectionPersistsAndDoesNotExposeHostData(t *testing.T) {
	s, _, _, a, p := loopFixture(t)
	p.respond = func(request llm.GenerationRequest) (llm.GenerationResult, error) {
		last := request.Messages[len(request.Messages)-1]
		if last.Role == "tool" {
			return llm.GenerationResult{Text: last.Text}, nil
		}
		return llm.GenerationResult{ToolCalls: []llm.ToolCall{{ID: "bad", Name: "builtin__artifact_search", Arguments: `{"text":false}`}, {ID: "unknown", Name: "builtin__agent_run", Arguments: `{"task":"forbidden"}`}}}, nil
	}
	mustSubmit(t, a, "one", "try invalid calls")
	mustDrain(t, a)
	if scalar(t, s, `SELECT count(*) FROM tool_invocation WHERE status='failed'`) != 2 {
		t.Fatal("invalid/absent Tool not durably rejected")
	}
	var raw string
	if err := s.db.QueryRow(`SELECT result_json FROM tool_invocation WHERE provider_call_id='unknown'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var result tool.Result
	if json.Unmarshal([]byte(raw), &result) != nil || result.Error == nil || result.Error.Code != "NOT_FOUND" || result.Error.Retryable {
		t.Fatal("unstable Tool error", raw)
	}
	if scalar(t, s, `SELECT count(*) FROM run`) != 1 {
		t.Fatal("Main created Child")
	}
}

func TestLoopModelAndReplyPersistenceFailureRecoverWithoutDuplicate(t *testing.T) {
	for _, boundary := range []string{"model_generation.completed", "run.checkpointed"} {
		t.Run(boundary, func(t *testing.T) {
			s, r, _, a, p := loopFixture(t)
			mustSubmit(t, a, "one", "hello")
			// Outbox failure proves domain/result writes roll back with the event.
			query := fmt.Sprintf(`CREATE TRIGGER fail_main BEFORE INSERT ON event_outbox WHEN NEW.type='ai.steward.%s.v1' BEGIN SELECT RAISE(ABORT,'injected'); END`, boundary)
			if boundary == "run.checkpointed" {
				query = `CREATE TRIGGER fail_main BEFORE INSERT ON event_outbox WHEN NEW.type='ai.steward.run.checkpointed.v1' AND EXISTS(SELECT 1 FROM model_generation WHERE status='completed') BEGIN SELECT RAISE(ABORT,'injected'); END`
			}
			if _, err := s.db.Exec(query); err != nil {
				t.Fatal(err)
			}
			if err := a.Drain(context.Background()); !errors.Is(err, agent.ErrStorage) {
				t.Fatal("storage failure swallowed", err)
			}
			if scalar(t, s, `SELECT count(*) FROM delivery_request`) != 0 {
				t.Fatal("delivered before durable writes")
			}
			if boundary == "model_generation.completed" && scalar(t, s, `SELECT count(*) FROM provider_usage`) != 0 {
				t.Fatal("partial model acceptance")
			}
			if _, err := s.db.Exec(`DROP TRIGGER fail_main`); err != nil {
				t.Fatal(err)
			}
			mustDrain(t, a)
			if boundary == "run.checkpointed" && len(p.requests) != 2 {
				t.Fatal("replayed accepted generation", len(p.requests))
			}
			if err := r.Flush(context.Background()); err != nil {
				t.Fatal(err)
			}
			if scalar(t, s, `SELECT count(*) FROM delivery_request`) != 1 {
				t.Fatal("delivery count")
			}
			before := len(p.requests)
			mustDrain(t, a)
			if len(p.requests) != before {
				t.Fatal("replayed terminal result")
			}
		})
	}
}

func TestLoopShutdownPreservesAcceptedGeneration(t *testing.T) {
	s, r, _, a, p := loopFixture(t)
	receipt := mustSubmit(t, a, "one", "hello")
	ctx, stop := context.WithCancel(context.Background())
	original := p.respond
	p.respond = func(request llm.GenerationRequest) (llm.GenerationResult, error) { stop(); return original(request) }
	if err := a.Drain(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("shutdown", err)
	}
	if scalar(t, s, `SELECT count(*) FROM run WHERE run_id=? AND status='running'`, receipt.RunID) != 1 || scalar(t, s, `SELECT count(*) FROM model_generation WHERE status='completed'`) != 1 {
		t.Fatal("shutdown cancelled business or lost accepted result")
	}
	p.respond = original
	mustDrain(t, a)
	if len(p.requests) != 2 {
		t.Fatal("completed generation repeated", len(p.requests))
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestLoopModelFailureIsTerminalObservableAndNotRetried(t *testing.T) {
	s, _, _, a, p := loopFixture(t)
	p.respond = func(llm.GenerationRequest) (llm.GenerationResult, error) {
		return llm.GenerationResult{}, llm.ProviderUnavailable
	}
	mustSubmit(t, a, "one", "hello")
	if err := a.Drain(context.Background()); !errors.Is(err, llm.ProviderUnavailable) {
		t.Fatal("model failure not observable", err)
	}
	if scalar(t, s, `SELECT count(*) FROM run WHERE status='failed' AND error_code='PROVIDER_UNAVAILABLE'`) != 1 {
		t.Fatal("failure not durable")
	}
	if scalar(t, s, `SELECT count(*) FROM delivery_request`) != 0 {
		t.Fatal("failed model delivered a reply")
	}
	mustDrain(t, a)
	if len(p.requests) != 1 {
		t.Fatal("Host retried a failed model")
	}
}

func TestSteeringAfterCompactionBeforeGenerationAdmission(t *testing.T) {
	s, r, h, a, p := loopFixture(t)
	p.respond = func(request llm.GenerationRequest) (llm.GenerationResult, error) {
		text := ""
		for _, message := range request.Messages {
			if message.Role == "user" && message.Origin == "" {
				text = message.Text
			}
		}
		return llm.GenerationResult{Text: "Reply to " + text}, nil
	}
	receipt := mustSubmit(t, a, "first", "original instruction")
	legacyMainInputs(t, r, receipt.RunID)
	// Compaction commits before generation admission. A crash/storage failure
	// in this window must not let later steering rewrite that frozen step.
	if _, err := s.db.Exec(`CREATE TRIGGER fail_admission BEFORE INSERT ON model_generation BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if err := a.Drain(context.Background()); !errors.Is(err, agent.ErrStorage) {
		t.Fatal("admission failure was not preserved", err)
	}
	if scalar(t, s, `SELECT count(*) FROM context_compaction`) != 1 || scalar(t, s, `SELECT count(*) FROM model_generation`) != 0 || len(p.requests) != 0 {
		t.Fatal("did not stop after frozen context and before provider admission")
	}
	var originalHash string
	if err := s.db.QueryRow(`SELECT input_hash FROM context_compaction WHERE run_id=? AND step_index=0`, receipt.RunID).Scan(&originalHash); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER fail_admission`); err != nil {
		t.Fatal(err)
	}
	mustSubmit(t, a, "second", "new instruction")
	mustDrain(t, a)
	if len(p.requests) != 2 || strings.Contains(fmt.Sprint(p.requests[0].Messages), "new instruction") || !strings.Contains(fmt.Sprint(p.requests[1].Messages), "new instruction") {
		t.Fatal("frozen generation was changed or steering was lost", p.requests)
	}
	var recoveredHash string
	if err := s.db.QueryRow(`SELECT input_hash FROM context_compaction WHERE run_id=? AND step_index=0`, receipt.RunID).Scan(&recoveredHash); err != nil || recoveredHash != originalHash {
		t.Fatal("recovery rewrote frozen context", err)
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	conversationID := ""
	if err := s.db.QueryRow(`SELECT conversation_id FROM run WHERE run_id=?`, receipt.RunID).Scan(&conversationID); err != nil {
		t.Fatal(err)
	}
	messages, err := h.List(context.Background(), conversationID)
	if err != nil || len(messages) != 3 || messages[2].Content[0].Text != "Reply to new instruction" {
		t.Fatal("steering did not determine the single final reply", messages, err)
	}
	if scalar(t, s, `SELECT count(*) FROM delivery_request`) != 1 || scalar(t, s, `SELECT count(*) FROM model_generation WHERE status='completed'`) != 2 {
		t.Fatal("recovery duplicated delivery or lost accepted results")
	}
}

func TestLoopSteeringOvertakesFinalGenerationBeforeReplyCommit(t *testing.T) {
	s, r, h, a, p := loopFixture(t)
	first := mustSubmit(t, a, "one", "original")
	legacyMainInputs(t, r, first.RunID)
	entered, release := make(chan struct{}), make(chan struct{})
	once := sync.Once{}
	p.respond = func(request llm.GenerationRequest) (llm.GenerationResult, error) {
		first := false
		once.Do(func() { first = true; close(entered); <-release })
		if first {
			return llm.GenerationResult{Text: "stale final"}, nil
		}
		return llm.GenerationResult{Text: "steered final"}, nil
	}
	done := make(chan error, 1)
	go func() { done <- a.Drain(context.Background()) }()
	<-entered
	mustSubmit(t, a, "two", "new direction")
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	messages, err := h.List(context.Background(), idAgent(t, s))
	if err != nil || len(messages) != 3 || messages[2].Content[0].Text != "steered final" {
		t.Fatal("stale final escaped steering", messages, err)
	}
	if len(p.requests) != 2 || scalar(t, s, `SELECT count(*) FROM delivery_request`) != 1 {
		t.Fatal("final steering counts")
	}
	last := p.requests[1].Messages
	if last[len(last)-1].Role != "user" || last[len(last)-1].Text != "new direction" {
		t.Fatal("new direction not injected")
	}
}

func TestLoopDeliveryCommitBeforeCheckpointFailureIsRecoverable(t *testing.T) {
	s, r, h, a, p := loopFixture(t)
	mustSubmit(t, a, "one", "hello")
	if _, err := s.db.Exec(`CREATE TRIGGER fail_reply BEFORE INSERT ON event_outbox WHEN NEW.type='ai.steward.run.checkpointed.v1' AND EXISTS(SELECT 1 FROM main_reply) BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if err := a.Drain(context.Background()); !errors.Is(err, agent.ErrStorage) {
		t.Fatal("delivery checkpoint failure swallowed", err)
	}
	messages, err := h.List(context.Background(), idAgent(t, s))
	if err != nil || len(messages) != 2 {
		t.Fatal("Conversation did not commit first", messages, err)
	}
	if scalar(t, s, `SELECT count(*) FROM delivery_request`) != 1 || scalar(t, s, `SELECT count(*) FROM delivery_outbox`) != 1 {
		t.Fatal("delivery must commit before the reply checkpoint")
	}
	if scalar(t, s, `SELECT count(*) FROM run WHERE json_extract(checkpoint_json,'$.phase')='reply'`) != 1 || scalar(t, s, `SELECT count(*) FROM event_outbox WHERE type='ai.steward.delivery.pending.v1'`) != 1 {
		t.Fatal("delivery/event not committed before checkpoint")
	}
	if _, err = s.db.Exec(`DROP TRIGGER fail_reply`); err != nil {
		t.Fatal(err)
	}
	mustDrain(t, a)
	if err = r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, err := h.List(context.Background(), idAgent(t, s))
	if err != nil || !reflect.DeepEqual(messages, after) || len(p.requests) != 2 || scalar(t, s, `SELECT count(*) FROM delivery_request`) != 1 {
		t.Fatal("recovery duplicated semantic/model result", after, err)
	}
}

func TestLoopToolResultsPersistImmediatelyAndInjectInDeclarationOrder(t *testing.T) {
	s, _, h, a, p := loopFixture(t)
	ctx := context.Background()
	slow, fast, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	registry, err := tool.NewRegistry([]tool.Definition{{Spec: tool.Spec{Name: "builtin__artifact_search", Version: 1, InputSchema: `{"type":"object"}`, ReplayPolicy: "safe", Permission: "read_only"}, Execute: func(ctx context.Context, args string) tool.Result {
		if args == `{"order":1}` {
			close(slow)
			<-release
			return tool.Result{Text: "first"}
		}
		close(fast)
		return tool.Result{Text: "second"}
	}}})
	if err != nil {
		t.Fatal(err)
	}
	r := s.Runs(h, registry)
	a.Store = r
	a.Registry = registry
	p.respond = func(request llm.GenerationRequest) (llm.GenerationResult, error) {
		last := request.Messages[len(request.Messages)-1]
		if last.Role == "tool" {
			return llm.GenerationResult{Text: "done"}, nil
		}
		return llm.GenerationResult{ToolCalls: []llm.ToolCall{{ID: "a", Name: "builtin__artifact_search", Arguments: `{"order":1}`}, {ID: "b", Name: "builtin__artifact_search", Arguments: `{"order":2}`}}}, nil
	}
	mustSubmit(t, a, "one", "run tools")
	done := make(chan error, 1)
	go func() { done <- a.Drain(ctx) }()
	<-slow
	<-fast
	// Wait on the durable fact, not the provider's self-report.
	deadline := time.Now().Add(3 * time.Second)
	for scalar(t, s, `SELECT count(*) FROM tool_invocation WHERE provider_call_id='b' AND status='succeeded'`) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("fast completion blocked on slow call")
		}
		time.Sleep(time.Millisecond)
	}
	if scalar(t, s, `SELECT count(*) FROM tool_invocation WHERE provider_call_id='a' AND status='running'`) != 1 {
		t.Fatal("slow invocation wrong state")
	}
	release <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	last := p.requests[len(p.requests)-1].Messages
	got := []string{last[len(last)-2].ToolCallID, last[len(last)-1].ToolCallID, last[len(last)-2].Text, last[len(last)-1].Text}
	if !reflect.DeepEqual(got, []string{"a", "b", "first", "second"}) {
		t.Fatal("completion order leaked into model", got)
	}
}

func TestV6MainMigrationPreservesDataAndRollsBack(t *testing.T) {
	for _, broken := range []bool{false, true} {
		t.Run(fmt.Sprint(broken), func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "state.db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if err = migrate(context.Background(), db, migrations[:6]); err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec(`INSERT INTO agent_config VALUES(1,'prior-agent',NULL,'setup_required',1,11,11)`); err != nil {
				t.Fatal(err)
			}
			if broken {
				if _, err = db.Exec(`CREATE TABLE model_generation(obstruction TEXT)`); err != nil {
					t.Fatal(err)
				}
			}
			_ = db.Close()
			s, err := Open(context.Background(), root)
			if broken {
				if err == nil {
					s.Close()
					t.Fatal("migration ignored obstruction")
				}
				db, err = sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				var version, count int
				_ = db.QueryRow(`PRAGMA user_version`).Scan(&version)
				_ = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name IN ('run','capability_snapshot','main_input')`).Scan(&count)
				if version != 6 || count != 0 {
					t.Fatal("partial migration", version, count)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			d, err := s.Diagnostics(context.Background())
			if err != nil || d.AgentID != "prior-agent" || d.SchemaVersion != len(migrations) {
				t.Fatal("prior identity changed", d, err)
			}
		})
	}
}

// Force shutdown between the scheduler's context check and its next database
// scan, while the already-owned generation reaches its durable boundary.
type shutdownScanStore struct {
	agent.ActorStore
	calls     int
	cancelled <-chan struct{}
	entering  chan struct{}
}

func (s *shutdownScanStore) Next(ctx context.Context) (string, error) {
	s.calls++
	if s.calls == 2 {
		close(s.entering)
		<-s.cancelled
	}
	return s.ActorStore.Next(ctx)
}
func TestLoopShutdownDuringSchedulerScanPreservesAcceptedGeneration(t *testing.T) {
	s, r, _, a, p := loopFixture(t)
	receipt := mustSubmit(t, a, "shutdown-scan", "hello")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	cancelled := make(chan struct{})
	entering := make(chan struct{})
	original := p.respond
	p.respond = func(request llm.GenerationRequest) (llm.GenerationResult, error) {
		<-entering
		stop()
		close(cancelled)
		return original(request)
	}
	a.Store = &shutdownScanStore{ActorStore: r, cancelled: cancelled, entering: entering}
	if err := a.Drain(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("scheduler shutdown surfaced as infrastructure failure", err)
	}
	if scalar(t, s, `SELECT count(*) FROM run WHERE run_id=? AND status='running'`, receipt.RunID) != 1 || scalar(t, s, `SELECT count(*) FROM model_generation WHERE status='completed'`) != 1 {
		t.Fatal("shutdown lost accepted generation")
	}
	a.Store = r
	p.respond = original
	mustDrain(t, a)
	if len(p.requests) != 2 {
		t.Fatal("accepted generation repeated", len(p.requests))
	}
}

type shutdownClaimStore struct {
	agent.ActorStore
	stop context.CancelFunc
}

func (s shutdownClaimStore) Claim(ctx context.Context, id string) (agent.RunClaim, error) {
	s.stop()
	return s.ActorStore.Claim(ctx, id)
}
func TestLoopShutdownDuringSchedulerClaimDoesNotStartWork(t *testing.T) {
	s, r, _, a, _ := loopFixture(t)
	receipt := mustSubmit(t, a, "shutdown-claim", "hello")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	a.Store = shutdownClaimStore{ActorStore: r, stop: stop}
	if err := a.Drain(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled claim surfaced as storage failure", err)
	}
	if scalar(t, s, `SELECT count(*) FROM run WHERE run_id=? AND status='queued'`, receipt.RunID) != 1 || scalar(t, s, `SELECT count(*) FROM model_generation`) != 0 {
		t.Fatal("cancelled scheduler started work")
	}
	a.Store = r
	mustDrain(t, a)
}

type acceptedShutdownClaimStore struct {
	agent.ActorStore
	stop context.CancelFunc
}

func (s acceptedShutdownClaimStore) Claim(ctx context.Context, id string) (agent.RunClaim, error) {
	c, err := s.ActorStore.Claim(ctx, id)
	s.stop()
	return c, err
}
func TestLoopShutdownImmediatelyAfterClaimReleasesOwnedWork(t *testing.T) {
	s, r, _, a, _ := loopFixture(t)
	receipt := mustSubmit(t, a, "shutdown-after-claim", "hello")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	a.Store = acceptedShutdownClaimStore{ActorStore: r, stop: stop}
	if err := a.Drain(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("shutdown lost stable ownership boundary", err)
	}
	if scalar(t, s, `SELECT count(*) FROM run WHERE run_id=? AND status='running'`, receipt.RunID) != 1 || scalar(t, s, `SELECT count(*) FROM model_generation`) != 0 || scalar(t, s, `SELECT count(*) FROM run_claim WHERE token IS NOT NULL`) != 0 {
		t.Fatal("shutdown leaked owned work or started model")
	}
	a.Store = r
	mustDrain(t, a)
}
