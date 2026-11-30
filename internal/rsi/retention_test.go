package rsi_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func TestPluginRetentionExpiresUnusedCandidateAndReclaimsOnlyUnreferencedRetiredPackage(t *testing.T) {
	requireSandbox(t)
	ctx := context.Background()
	f := newFixture(t)
	p := install(t, f, manifest())
	held := graph(t, f, p, "-before-retention")
	if err := f.host.Store.PutRetention(ctx, rsi.RetentionPolicy{GraphSeconds: 1, CandidateSeconds: 1}); err != nil {
		t.Fatal(err)
	}
	active := graph(t, f, p, "-retained")
	activate(t, f, active, "expiry-active")
	run, err := f.actor.Submit(ctx, "retained", "use original")
	if err != nil {
		t.Fatal(err)
	}
	m := manifest()
	m.Version = "1.0.1"
	next := install(t, f, m)
	candidate := graph(t, f, next, "-unused")
	untouched := graph(t, f, p, "-unused-preparation")
	request := decisionFor(t, f, candidate, "expire-unused")
	evidence, err := f.host.Store.Decision(ctx, request.DecisionID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.host.Store.Candidate(ctx, evidence.CandidateID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.host.Store.Retire(ctx, next.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err := f.host.Store.Deactivate(ctx, "expiry-deactivate", active.Revision); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := f.store.Plugins().Work(ctx, f.host.Catalog); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(f.host.Catalog.Path(next.Digest)); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not reclaim the expired candidate's retired bytes")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := f.store.Plugins().Work(ctx, f.host.Catalog); err != nil {
		t.Fatal(err)
	}
	for _, g := range []rsi.ResolvedGraph{candidate, untouched} {
		if _, err := f.host.Store.Graph(ctx, g.Revision); !errors.Is(err, rsi.ErrNotFound) {
			t.Fatalf("unused graph was retained: %v", err)
		}
	}
	for _, g := range []rsi.ResolvedGraph{active, held} {
		if _, err := f.host.Store.Graph(ctx, g.Revision); err != nil {
			t.Fatalf("protected graph expired: %v", err)
		}
	}
	if _, err := f.host.Store.Decision(ctx, request.DecisionID); !errors.Is(err, rsi.ErrNotFound) {
		t.Fatalf("expired decision still selectable: %v", err)
	}
	if _, err := f.host.Activate(ctx, request); !errors.Is(err, rsi.ErrNotFound) {
		t.Fatalf("expired decision activated: %v", err)
	}
	c.Target, c.Baseline = held.Revision, ""
	if err := f.host.Propose(ctx, c); !errors.Is(err, rsi.ErrConflict) {
		t.Fatalf("expired ID accepted a replacement candidate: %v", err)
	}
	result, err := f.host.Hook(ctx, rsiplugin.HookInput{Stage: rsiplugin.BeforeModelRequest, Execution: rsiplugin.Execution{RunID: run.RunID}})
	if err != nil || len(result.AdditionalContext) != 1 || result.AdditionalContext[0].Text != "note:-retained" {
		t.Fatalf("historical Run changed after expiry: %+v, %v", result, err)
	}
	audit, err := f.host.Store.Audit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expired, decided := 0, 0
	for _, event := range audit {
		if event.Kind == "candidate.expired" && event.Reference == c.ID {
			expired++
			if strings.Contains(string(event.Detail), "goal") {
				t.Fatal("candidate goal copied into expiry audit")
			}
		}
		if event.Kind == "candidate.decided" && event.Reference == request.DecisionID {
			decided++
		}
	}
	if expired != 1 || decided != 1 {
		t.Fatalf("expected one retained decision and one expiration audit, got %d and %d", decided, expired)
	}
}
