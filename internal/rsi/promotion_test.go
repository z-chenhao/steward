package rsi_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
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

func TestPluginWorkerPromotionKeepsProcessingAfterRejectedCandidate(t *testing.T) {
	requireSandbox(t)
	ctx := context.Background()
	f := newFixture(t)
	m := manifest()
	m.Hooks, m.Tools = nil, nil
	basePackage := install(t, f, m)
	base := graph(t, f, basePackage, "-base")
	initial := activate(t, f, base, "worker-base")
	m.Version = "1.0.1"
	targetPackage := install(t, f, m)
	target := graph(t, f, targetPackage, "-new")
	m.Version = "1.0.2"
	m.Provides = append(m.Provides, rsiplugin.Service{
		Contract: "steward.expanded/1", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
	})
	expanded := graph(t, f, install(t, f, m), "-expanded")
	m.Version = "1.0.3"
	m.Provides = m.Provides[:1]
	retired := install(t, f, m)
	if err := f.host.Store.Retire(ctx, retired.Digest); err != nil {
		t.Fatal(err)
	}
	makeReady := func(id string, revision rsi.ResolvedGraph, tag string, contracts []string) {
		t.Helper()
		p := rsi.Policy{ID: id, AllowedContracts: contracts, Promotion: &rsi.PromotionRule{
			CandidateID: id, Baseline: base.Revision, Target: revision.Revision,
			ExpectedEpoch: initial.Epoch, ExpiresUnix: time.Now().Add(time.Hour).Unix(),
		}}
		for _, contract := range contracts {
			p.Cases = append(p.Cases, rsi.Case{InstanceID: "test", Contract: contract, Input: json.RawMessage(`{"text":"test"}`), Expected: json.RawMessage(`{"text":"test` + tag + `"}`)})
		}
		if err := f.host.Store.PutPolicy(ctx, p); err != nil {
			t.Fatal(err)
		}
		if err := f.host.Propose(ctx, rsi.Candidate{ID: id, PolicyID: p.ID, Baseline: base.Revision, Target: revision.Revision, Goal: "verify worker policy"}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.host.Verify(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	makeReady("a-expanded", expanded, "-expanded", []string{"steward.echo/1", "steward.expanded/1"})
	makeReady("b-recheck", target, "-new", []string{"steward.echo/1"})
	path := f.host.Catalog.Path(targetPackage.Digest)
	if err := os.Rename(path, path+".unavailable"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.host.Verify(ctx, "b-recheck"); err == nil {
		t.Fatal("verification completed without package bytes")
	}
	if err := os.Rename(path+".unavailable", path); err != nil {
		t.Fatal(err)
	}
	work := func() {
		t.Helper()
		if _, err := f.store.Plugins().Work(ctx, f.host); err != nil {
			t.Fatal(err)
		}
	}
	work()
	work()
	status, err := f.host.Store.Status(ctx)
	if err != nil || status != (rsi.Status{Revision: base.Revision, Epoch: initial.Epoch}) {
		t.Fatalf("rejected or unavailable verification was promoted: %+v, %v", status, err)
	}
	if _, err := os.Stat(f.host.Catalog.Path(retired.Digest)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("promotion blocked package reclaim: %v", err)
	}
	makeReady("c-ready", target, "-new", []string{"steward.echo/1"})
	makeReady("d-competing", target, "-new", []string{"steward.echo/1"})
	work()
	work()
	status, err = f.host.Store.Status(ctx)
	if err != nil || status != (rsi.Status{Revision: target.Revision, Epoch: initial.Epoch + 1}) {
		t.Fatalf("worker did not advance one authorized candidate: %+v, %v", status, err)
	}
}

func TestPluginWorkerPromotionRejectsSecondBindingAndDirectDependencies(t *testing.T) {
	requireSandbox(t)
	for _, change := range []string{"second-binding", "incoming-dependency", "outgoing-dependency"} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t)
			service := manifest()
			service.Hooks, service.Tools = nil, nil
			companion := manifest()
			companion.PluginID, companion.Hooks, companion.Tools = "steward.companion", nil, nil
			companion.Provides[0].Contract = "steward.companion/1"
			bindings := []rsiplugin.Binding{
				{InstanceID: "test", StateNamespace: "test", StateVersion: 1, Config: json.RawMessage(`{"tag":"-base"}`)},
				{InstanceID: "companion", StateNamespace: "companion", StateVersion: 1, Config: json.RawMessage(`{"tag":"-unchanged"}`)},
			}
			switch change {
			case "incoming-dependency":
				companion.Requires = []rsiplugin.Requirement{{Binding: "upstream", Contract: "steward.echo/1"}}
				bindings[1].Dependencies = []rsiplugin.Dependency{{Binding: "upstream", InstanceID: "test", Contract: "steward.echo/1"}}
			case "outgoing-dependency":
				service.Requires = []rsiplugin.Requirement{{Binding: "upstream", Contract: "steward.companion/1"}}
				bindings[0].Dependencies = []rsiplugin.Dependency{{Binding: "upstream", InstanceID: "companion", Contract: "steward.companion/1"}}
			}
			bindings[0].PackageDigest = install(t, f, service).Digest
			bindings[1].PackageDigest = install(t, f, companion).Digest
			prepare := func() rsi.ResolvedGraph {
				t.Helper()
				graph, err := f.host.Prepare(ctx, rsiplugin.Graph{Protocol: rsiplugin.Protocol, Bindings: bindings})
				if err != nil {
					t.Fatal(err)
				}
				return graph
			}
			verify := func(id, previous string, epoch int64, revision rsi.ResolvedGraph, tag, companionTag string) string {
				t.Helper()
				p := rsi.Policy{ID: id, AllowedContracts: []string{"steward.echo/1", "steward.companion/1"}, Cases: []rsi.Case{
					{InstanceID: "test", Contract: "steward.echo/1", Input: json.RawMessage(`{"text":"owner"}`), Expected: json.RawMessage(`{"text":"owner` + tag + `"}`)},
					{InstanceID: "companion", Contract: "steward.companion/1", Input: json.RawMessage(`{"text":"owner"}`), Expected: json.RawMessage(`{"text":"owner` + companionTag + `"}`)},
				}}
				if epoch > 0 {
					p.Promotion = &rsi.PromotionRule{CandidateID: id, Baseline: previous, Target: revision.Revision, ExpectedEpoch: epoch, ExpiresUnix: time.Now().Add(time.Hour).Unix()}
				}
				if err := f.host.Store.PutPolicy(ctx, p); err != nil {
					t.Fatal(err)
				}
				if err := f.host.Propose(ctx, rsi.Candidate{ID: id, PolicyID: p.ID, Baseline: previous, Target: revision.Revision, Goal: "verify composed graph"}); err != nil {
					t.Fatal(err)
				}
				decision, err := f.host.Verify(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				return decision
			}
			base := prepare()
			baselineProof := verify("baseline", "", 0, base, "-base", "-unchanged")
			receipt, err := f.host.Activate(ctx, rsi.Activation{OperationID: "baseline", Target: base.Revision, DecisionID: baselineProof})
			if err != nil {
				t.Fatal(err)
			}
			service.Version = "1.0.1"
			bindings[0].PackageDigest, bindings[0].Config = install(t, f, service).Digest, json.RawMessage(`{"tag":"-upgrade"}`)
			companionTag := "-unchanged"
			if change == "second-binding" {
				companionTag = "-changed"
				bindings[1].Config = json.RawMessage(`{"tag":"-changed"}`)
			}
			decision := verify("candidate", base.Revision, receipt.Epoch, prepare(), "-upgrade", companionTag)
			if _, err := f.store.Plugins().Work(ctx, f.host); err != nil {
				t.Fatal(err)
			}
			if _, err := f.host.Promote(ctx, "candidate", decision); !errors.Is(err, rsi.ErrRevoked) {
				t.Fatalf("promotion error %v, want %v", err, rsi.ErrRevoked)
			}
			got, err := f.host.Store.Status(ctx)
			if err != nil || got != (rsi.Status{Revision: base.Revision, Epoch: receipt.Epoch}) {
				t.Fatalf("worker changed a protected composition: %+v, %v", got, err)
			}
		})
	}
}
