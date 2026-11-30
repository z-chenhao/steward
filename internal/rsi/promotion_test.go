package rsi_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func TestPluginPromotionRequiresExactRuleAndLocalDecision(t *testing.T) {
	requireSandbox(t)
	ctx := context.Background()
	f := newFixture(t)
	m := manifest()
	m.Hooks, m.Tools = nil, nil
	base := graph(t, f, install(t, f, m), "-base")
	initial := activate(t, f, base, "promotion-base")
	oldRun, err := f.actor.Submit(ctx, "before-promotion", "before")
	if err != nil {
		t.Fatal(err)
	}
	m.Version = "1.0.1"
	target := graph(t, f, install(t, f, m), "-next")
	m.Version = "1.0.2"
	m.Provides = append(m.Provides, rsiplugin.Service{
		Contract: "steward.additional/1", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
	})
	expanded := graph(t, f, install(t, f, m), "-expanded")
	authorized := func(id, expected string, revision rsi.ResolvedGraph, modify func(*rsi.Policy)) string {
		t.Helper()
		policy := rsi.Policy{
			ID: id, AllowedContracts: []string{"steward.echo/1"},
			Cases: []rsi.Case{{InstanceID: "test", Contract: "steward.echo/1", Input: json.RawMessage(`{"text":"owner"}`), Expected: json.RawMessage(`{"text":"owner` + expected + `"}`)}},
			Promotion: &rsi.PromotionRule{
				CandidateID: id, Baseline: base.Revision, Target: revision.Revision,
				ExpectedEpoch: initial.Epoch, ExpiresUnix: time.Now().Add(time.Hour).Unix(),
			},
		}
		modify(&policy)
		if err := f.host.Store.PutPolicy(ctx, policy); err != nil {
			t.Fatal(err)
		}
		if err := f.host.Propose(ctx, rsi.Candidate{ID: id, Baseline: base.Revision, Target: revision.Revision, PolicyID: id, Goal: "evaluate upgrade"}); err != nil {
			t.Fatal(err)
		}
		decision, err := f.host.Verify(ctx, id)
		if decision == "" || err != nil && (expected != "-failed" || !errors.Is(err, rsi.ErrVerification)) {
			t.Fatalf("decision %q: %v", decision, err)
		}
		return decision
	}
	passed := authorized("owner-approved", "-next", target, func(*rsi.Policy) {})
	tests := []struct {
		id, expected string
		graph        rsi.ResolvedGraph
		change       func(*rsi.Policy)
		want         error
	}{
		{"manual", "-next", target, func(p *rsi.Policy) { p.Promotion = nil }, rsi.ErrRevoked},
		{"other-candidate", "-next", target, func(p *rsi.Policy) { p.Promotion.CandidateID = "owner-approved" }, rsi.ErrRevoked},
		{"wrong-target", "-next", target, func(p *rsi.Policy) { p.Promotion.Target = expanded.Revision }, rsi.ErrRevoked},
		{"stale-epoch", "-next", target, func(p *rsi.Policy) { p.Promotion.ExpectedEpoch++ }, rsi.ErrConflict},
		{"expired", "-next", target, func(p *rsi.Policy) { p.Promotion.ExpiresUnix = 1 }, rsi.ErrRevoked},
		{"failed", "-failed", target, func(*rsi.Policy) {}, rsi.ErrVerification},
		{"expanded", "-expanded", expanded, func(p *rsi.Policy) {
			p.AllowedContracts = append(p.AllowedContracts, "steward.additional/1")
			p.Cases = append(p.Cases, rsi.Case{InstanceID: "test", Contract: "steward.additional/1", Input: json.RawMessage(`{"text":"owner"}`), Expected: json.RawMessage(`{"text":"owner-expanded"}`)})
		}, rsi.ErrRevoked},
	}
	for _, test := range tests {
		t.Run(test.id, func(t *testing.T) {
			decision := authorized(test.id, test.expected, test.graph, test.change)
			if _, err := f.host.Promote(ctx, test.id, decision); !errors.Is(err, test.want) {
				t.Fatalf("promotion error %v, expected %v", err, test.want)
			}
			if test.id == "stale-epoch" {
				if _, err := f.host.Promote(ctx, "owner-approved", decision); !errors.Is(err, rsi.ErrVerification) {
					t.Fatalf("another candidate's passing decision authorized promotion: %v", err)
				}
			}
			status, err := f.host.Store.Status(ctx)
			if err != nil || status != (rsi.Status{Revision: base.Revision, Epoch: initial.Epoch}) {
				t.Fatalf("rejected promotion changed selection: %+v, %v", status, err)
			}
		})
	}
	if _, err := f.db.Exec(`CREATE TRIGGER reject_promotion_audit BEFORE INSERT ON rsi_audit
		WHEN NEW.kind='candidate.promoted' BEGIN SELECT RAISE(ABORT,'injected audit error'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.host.Promote(ctx, "owner-approved", passed); err == nil {
		t.Fatal("promotion succeeded without its audit")
	}
	status, err := f.host.Store.Status(ctx)
	if err != nil || status.Revision != base.Revision || status.Epoch != initial.Epoch {
		t.Fatalf("audit failure changed selection: %+v, %v", status, err)
	}
	if _, err := f.db.Exec("DROP TRIGGER reject_promotion_audit"); err != nil {
		t.Fatal(err)
	}
	receipt, err := f.host.Promote(ctx, "owner-approved", passed)
	if err != nil || receipt.Previous != base.Revision || receipt.Current != target.Revision || receipt.Epoch != initial.Epoch+1 {
		t.Fatalf("authorized receipt: %+v, %v", receipt, err)
	}
	if err := f.actor.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	newRun, err := f.actor.Submit(ctx, "after-promotion", "after")
	if err != nil {
		t.Fatal(err)
	}
	if newRun.RunID == oldRun.RunID {
		t.Fatal("new message was batched into the old Run")
	}
	for _, probe := range []struct{ run, want string }{{oldRun.RunID, "check-base"}, {newRun.RunID, "check-next"}} {
		out, err := f.host.Call(ctx, rsiplugin.Execution{RunID: probe.run}, "test", "steward.echo/1", "check-promotion", json.RawMessage(`{"text":"check"}`))
		var result struct {
			Text string `json:"text"`
		}
		if err != nil || json.Unmarshal(out, &result) != nil || result.Text != probe.want {
			t.Fatalf("Run %s returned %s, expected %q: %v", probe.run, out, probe.want, err)
		}
	}
	if err := f.host.Store.Stop(ctx, true); err != nil {
		t.Fatal(err)
	}
	replayed, err := f.host.Promote(ctx, "owner-approved", passed)
	if err != nil || replayed != receipt {
		t.Fatalf("repeat did not return the original receipt: %+v, %v", replayed, err)
	}
	status, err = f.host.Store.Status(ctx)
	if err != nil || !status.Stopped || status.Revision != target.Revision || status.Epoch != receipt.Epoch+1 {
		t.Fatalf("repeat overrode independent stop: %+v, %v", status, err)
	}
}
