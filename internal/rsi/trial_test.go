package rsi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/internal/rsi/trial"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func trialPlan(t *testing.T) trial.Plan {
	t.Helper()
	base := manifest()
	base.PluginID = "steward.trial-fixture"
	base.Hooks, base.Tools = nil, nil
	base.Requests = []string{"evolution.propose"}
	for _, name := range []string{"steward.trial-draft/1", "steward.trial-proposal/1"} {
		base.Provides = append(base.Provides, rsiplugin.Service{Contract: name, InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`)})
	}
	next := manifest()
	next.PluginID = base.PluginID
	next.Version = "1.0.1"
	next.Hooks, next.Tools, next.Runtime.TimeoutMS = nil, nil, 1000
	baseline, template := trialSource(t, base), trialSource(t, next)
	recipeDigest := rsiplugin.FileDigest([]byte(`{"suffix":"-generated"}`))
	templateBytes, err := os.ReadFile(filepath.Join(template.Directory, "steward.plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := rsiplugin.Decode(templateBytes, &next); err != nil {
		t.Fatal(err)
	}
	next.Files = append(next.Files, rsiplugin.File{Path: "trial-recipe.json", Digest: recipeDigest})
	targetDigest, err := rsiplugin.Digest("steward.rsi.package/1", next)
	if err != nil {
		t.Fatal(err)
	}
	target := trial.Build{Template: template, Digest: targetDigest}
	targetRevision := trialRevision(t, target.Digest, "-candidate")
	return trial.Plan{
		Instance: "test", Baseline: baseline, BaselineConfig: json.RawMessage(`{"tag":"-baseline"}`), Target: target, TargetRevision: targetRevision,
		BaselinePolicy: rsi.Policy{ID: "owner-baseline", AllowedContracts: []string{"steward.echo/1", "steward.trial-draft/1", "steward.trial-proposal/1"}, AllowedRequests: []string{"evolution.propose"},
			Cases: []rsi.Case{
				{InstanceID: "test", Contract: "steward.echo/1", Input: json.RawMessage(`{"text":"gate"}`), Expected: json.RawMessage(`{"text":"gate-baseline"}`)},
				{InstanceID: "test", Contract: "steward.trial-draft/1", Input: json.RawMessage(`{}`), Expected: json.RawMessage(`{"config":{"tag":"-candidate"},"recipe":{"suffix":"-generated"}}`)},
				{InstanceID: "test", Contract: "steward.trial-proposal/1", Input: json.RawMessage(`{}`), Expected: json.RawMessage(`{"ready":true}`)},
			}},
		TargetPolicy: rsi.Policy{ID: "owner-candidate", AllowedContracts: []string{"steward.echo/1"},
			Cases: []rsi.Case{{InstanceID: "test", Contract: "steward.echo/1", Input: json.RawMessage(`{"text":"gate"}`), Expected: json.RawMessage(`{"text":"gate-candidate-generated"}`)}}},
		Generate: trial.Invocation{Contract: "steward.trial-draft/1", Input: json.RawMessage(`{}`)}, ProposalService: "steward.trial-proposal/1",
		Observe: trial.Invocation{Contract: "steward.echo/1", Input: json.RawMessage(`{"text":"effect"}`)}, Expected: json.RawMessage(`{"text":"effect-candidate-generated"}`), MaxCases: 7,
		// Give the full verification and rollback sequences time on race runners.
		TimeoutMS: 60_000, RollbackMS: 15_000,
	}
}

func TestPluginTrialUsesSDKAndRollsBackOnlyAfterObservedFailure(t *testing.T) {
	requireSandbox(t)
	plan := trialPlan(t)
	baseRevision := trialRevision(t, plan.Baseline.Digest, "-baseline")
	targetRevision := plan.TargetRevision
	targetDigest := plan.Target.Digest
	recipeDigest := rsiplugin.FileDigest([]byte(`{"suffix":"-generated"}`))
	for _, name := range []string{"passes", "mismatch", "unknown", "unavailable", "wrong-graph", "wrong-build", "budget", "independent-gate", "generator-cannot-propose"} {
		t.Run(name, func(t *testing.T) {
			p := plan
			var wantErr error
			wantObservation, wantRevision, wantCases, wantEpoch := "passed", targetRevision, 4, int64(2)
			switch name {
			case "mismatch":
				p.Expected = json.RawMessage(`{"text":"independent outcome"}`)
				wantObservation, wantRevision, wantCases, wantEpoch = "mismatch", baseRevision, 7, 3
			case "unknown":
				p.Observe.Input = json.RawMessage(`{"text":"timeout"}`)
				wantObservation, wantRevision, wantCases, wantEpoch = "unknown", baseRevision, 7, 3
			case "unavailable":
				p.Observe.Contract = "steward.unavailable/1"
				wantObservation, wantRevision, wantCases, wantEpoch = "unavailable", baseRevision, 7, 3
			case "wrong-graph":
				p.TargetRevision = trialRevision(t, targetDigest, "-unauthorized")
				wantErr, wantObservation, wantRevision, wantCases, wantEpoch = rsi.ErrConflict, "", baseRevision, 3, 1
			case "wrong-build":
				p.Generate.Input = json.RawMessage(`{"suffix":"-unapproved"}`)
				wantErr, wantObservation, wantRevision, wantCases, wantEpoch = rsi.ErrConflict, "", baseRevision, 3, 1
			case "budget":
				p.MaxCases = 6
				wantErr, wantObservation, wantRevision, wantCases, wantEpoch = rsi.ErrInvalid, "", "", 0, 0
			case "independent-gate":
				p.TargetPolicy.Cases = append([]rsi.Case(nil), p.TargetPolicy.Cases...)
				p.TargetPolicy.Cases[0].Expected = json.RawMessage(`{"text":"candidate cannot set this"}`)
				wantErr, wantObservation, wantRevision, wantCases, wantEpoch = rsi.ErrVerification, "", baseRevision, 4, 1
			case "generator-cannot-propose":
				request, _ := json.Marshal(rsiplugin.Proposal{Target: baseRevision, PolicyID: p.BaselinePolicy.ID, Goal: "out of scope"})
				p.Generate = trial.Invocation{Contract: p.ProposalService, Input: request}
				wantErr, wantObservation, wantRevision, wantCases, wantEpoch = rsi.ErrUnknown, "", baseRevision, 3, 1
			}
			if name != "passes" {
				p.ExportDirectory = t.TempDir()
			}
			report, err := trial.Run(context.Background(), p)
			if !errors.Is(err, wantErr) || report.Observation != wantObservation || report.Selected != (rsi.Status{Revision: wantRevision, Epoch: wantEpoch}) || report.Cases != wantCases {
				t.Fatalf("observation %q, selection %+v, cases %d, error %v", report.Observation, report.Selected, report.Cases, err)
			}
			if report.ExportDirectory != "" {
				t.Fatalf("unexpected export: %s", report.ExportDirectory)
			}
			if p.ExportDirectory != "" {
				entries, err := os.ReadDir(p.ExportDirectory)
				if err != nil || len(entries) != 0 {
					t.Fatalf("rejected candidate left files: %v, %v", entries, err)
				}
			}
			if wantObservation == "" {
				if name == "wrong-graph" || name == "wrong-build" {
					for _, a := range report.Audit {
						if a.Kind == "graph.prepared" && a.Reference == targetRevision {
							t.Fatal("unauthorized graph was prepared")
						}
					}
				}
				if name == "generator-cannot-propose" {
					for _, audit := range report.Audit {
						if audit.Kind == "candidate.proposed" && audit.Reference != "trial-baseline" {
							t.Fatal("generation gained proposal authority")
						}
					}
				}
				return
			}
			if !strings.HasPrefix(report.Candidate, "candidate-") {
				t.Fatalf("missing SDK proposal: %+v", report)
			}
			if report.Build == nil || *report.Build != (trial.BuildReceipt{Template: plan.Target.Template.Digest, Package: targetDigest, Recipe: recipeDigest}) {
				t.Fatalf("wrong sealed build: %+v", report.Build)
			}
			observations, accepted, completed := 0, 0, 0
			for _, a := range report.Audit {
				switch {
				case a.Kind == "trial.observed":
					observations++
					var observation rsi.TrialObservation
					if err := json.Unmarshal(a.Detail, &observation); err != nil || observation.RunID == "" || observation.Activation.Current != targetRevision || observation.PlanDigest != report.PlanDigest || observation.Outcome != wantObservation {
						t.Fatalf("observation: %+v, %v", observation, err)
					}
				case a.Reference == rsi.TrialObservationOperation && a.Kind == "call.accepted":
					accepted++
				case a.Reference == rsi.TrialObservationOperation && a.Kind == "call.completed":
					completed++
				}
			}
			wantAccepted, wantCompleted := 1, 1
			if wantObservation == "unavailable" {
				wantAccepted, wantCompleted = 0, 0
			}
			if wantObservation == "unknown" {
				wantCompleted = 0
			}
			if observations != 1 || accepted != wantAccepted || completed != wantCompleted {
				t.Fatalf("incorrect observation journal: %d observed, %d accepted, %d completed", observations, accepted, completed)
			}
			if wantEpoch == 3 && (report.Rollback == nil || report.Rollback.Previous != targetRevision || report.Rollback.Current != baseRevision) {
				t.Fatalf("missing rollback receipt: %+v", report.Rollback)
			}
		})
	}
}

func TestPluginTrialExportSupportsOwnerPromotion(t *testing.T) {
	requireSandbox(t)
	root := t.TempDir()
	bin := filepath.Join(root, "steward")
	build := exec.Command("go", "build", "-o", bin, "./cmd/steward")
	build.Dir = "../.."
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build steward: %s\n%v", out, err)
	}
	trialTemp, ownerRoot := filepath.Join(root, "temp"), filepath.Join(root, "owner")
	if err := os.Mkdir(trialTemp, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", trialTemp)
	t.Setenv("STEWARD_DATA_ROOT", ownerRoot)
	config := filepath.Join(root, "config.yaml")
	invoke := func(input any, args ...string) ([]byte, string, error) {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"-config", config, "plugin"}, args...)...)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if input != nil {
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stdin = bytes.NewReader(raw)
		}
		out, err := cmd.Output()
		return out, stderr.String(), err
	}
	cli := func(input any, output any, args ...string) {
		t.Helper()
		out, stderr, err := invoke(input, args...)
		if err != nil {
			t.Fatalf("plugin %v: %s\n%s\n%v", args, stderr, out, err)
		}
		if output != nil {
			if err := json.Unmarshal(out, output); err != nil {
				t.Fatalf("plugin %v: %s\n%v", args, out, err)
			}
		}
	}
	plan := trialPlan(t)
	var temporary trial.Report
	cli(plan, &temporary, "trial")
	if temporary.Observation != "passed" || temporary.ExportDirectory != "" {
		t.Fatalf("ordinary trial did not remain temporary: %+v", temporary)
	}
	plan.ExportDirectory = t.TempDir()
	var report trial.Report
	cli(plan, &report, "trial")
	if report.Observation != "passed" || report.Selected.Revision != plan.TargetRevision || report.Build == nil || report.Build.Package != plan.Target.Digest || report.ExportDirectory == "" {
		t.Fatalf("trial did not export the observed candidate: %+v", report)
	}
	if entries, err := os.ReadDir(trialTemp); err != nil || len(entries) != 0 {
		t.Fatalf("trial state was retained: %v, %v", entries, err)
	}
	if _, err := os.Stat(ownerRoot); !os.IsNotExist(err) {
		t.Fatalf("trial opened owner state: %v", err)
	}
	if info, err := os.Stat(report.ExportDirectory); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("export directory permissions: %v, %v", info, err)
	}
	packageDir := filepath.Join(report.ExportDirectory, "package")
	entry, err := os.ReadFile(filepath.Join(packageDir, "plugin"))
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join(plan.Target.Template.Directory, "plugin"))
	if err != nil || !bytes.Equal(entry, original) {
		t.Fatalf("exported executable differs from the approved template: %v", err)
	}
	recipe, err := os.ReadFile(filepath.Join(packageDir, "trial-recipe.json"))
	if err != nil || string(recipe) != `{"suffix":"-generated"}` {
		t.Fatalf("exported recipe differs from the observed recipe: %q, %v", recipe, err)
	}
	graph, err := os.ReadFile(filepath.Join(report.ExportDirectory, "graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("RSI_WORKER_FIXTURE_TOKEN", "local-worker-fixture-owner-token")
	if err := os.WriteFile(config, []byte("version: 1\nweb:\n  listen: 127.0.0.1:0\n  token_ref: env:RSI_WORKER_FIXTURE_TOKEN\nnats:\n  url: nats://127.0.0.1:1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	assertSelection := func(want rsi.Status) {
		t.Helper()
		var after rsi.Status
		cli(nil, &after, "status")
		if after != want {
			t.Fatalf("selection %+v, want %+v", after, want)
		}
	}
	assertSelection(rsi.Status{})
	// The trial generator has proposal authority. The target root instead
	// starts from an independently installed version of the pure service.
	baseline := manifest()
	baseline.PluginID, baseline.Hooks, baseline.Tools = "steward.trial-fixture", nil, nil
	source := trialSource(t, baseline)
	var installed rsi.Package
	cli(nil, &installed, "install", source.Directory)
	companion := manifest()
	companion.PluginID, companion.Tools = "steward.companion-fixture", nil
	companion.Provides[0].Contract = "steward.companion/1"
	companionSource := trialSource(t, companion)
	cli(nil, &installed, "install", companionSource.Directory)
	companionBinding := rsiplugin.Binding{InstanceID: "companion", PackageDigest: installed.Digest, Config: json.RawMessage(`{"tag":"-unchanged"}`), StateNamespace: "companion", StateVersion: 1}
	companionCase := rsi.Case{InstanceID: "companion", Contract: "steward.companion/1", Input: json.RawMessage(`{"text":"owner"}`), Expected: json.RawMessage(`{"text":"owner-unchanged"}`)}
	companionHook := rsi.Case{
		InstanceID: "companion", Hook: &rsiplugin.HookInput{Stage: rsiplugin.BeforeModelRequest},
		Expected: json.RawMessage(`{"additional_context":[{"kind":"plugin_context","text":"note:-unchanged"}]}`),
	}
	var baseGraph rsi.ResolvedGraph
	cli(rsiplugin.Graph{Protocol: rsiplugin.Protocol, Bindings: []rsiplugin.Binding{{
		InstanceID: "test", PackageDigest: source.Digest, Config: json.RawMessage(`{"tag":"-owner-base"}`), StateNamespace: "test", StateVersion: 1,
	}, companionBinding}}, &baseGraph, "prepare")
	contracts := []string{"steward.echo/1", "steward.companion/1"}
	hooks := []rsiplugin.Stage{rsiplugin.BeforeModelRequest}
	basePolicy := rsi.Policy{ID: "target-baseline-policy", AllowedContracts: contracts, AllowedHooks: hooks, Cases: []rsi.Case{{
		InstanceID: "test", Contract: "steward.echo/1", Input: json.RawMessage(`{"text":"owner"}`), Expected: json.RawMessage(`{"text":"owner-owner-base"}`),
	}, companionCase, companionHook}}
	cli(basePolicy, nil, "policy")
	cli(rsi.Candidate{ID: "target-baseline", Target: baseGraph.Revision, PolicyID: basePolicy.ID, Goal: "Install target baseline"}, nil, "propose")
	var decision struct {
		ID string `json:"decision_ref"`
	}
	cli(nil, &decision, "verify", "target-baseline")
	cli(rsi.Activation{OperationID: "target-baseline", Target: baseGraph.Revision, DecisionID: decision.ID}, nil, "activate")
	initial := rsi.Status{Revision: baseGraph.Revision, Epoch: 1}
	assertSelection(initial)

	var pkg rsi.Package
	cli(nil, &pkg, "install", packageDir)
	if pkg.Digest != plan.Target.Digest {
		t.Fatalf("installed digest %s, want %s", pkg.Digest, plan.Target.Digest)
	}
	assertSelection(initial)
	var prepared rsi.ResolvedGraph
	cli(json.RawMessage(graph), &prepared, "prepare")
	if prepared.Revision != plan.TargetRevision {
		t.Fatalf("prepared revision %s, want %s", prepared.Revision, plan.TargetRevision)
	}
	newGraph := prepared.Graph
	newGraph.Bindings = append(newGraph.Bindings, companionBinding)
	cli(newGraph, &prepared, "prepare")
	assertSelection(initial)
	ownerPolicy := rsi.Policy{ID: "owner-promotion-policy", AllowedContracts: contracts, AllowedHooks: hooks, Cases: []rsi.Case{{
		InstanceID: "test", Contract: "steward.echo/1", Input: json.RawMessage(`{"text":"owner"}`), Expected: json.RawMessage(`{"text":"owner-candidate-generated"}`),
	}, companionCase, companionHook}, Promotion: &rsi.PromotionRule{
		CandidateID: "owner-promotion", Baseline: initial.Revision, Target: prepared.Revision,
		ExpectedEpoch: initial.Epoch, ExpiresUnix: time.Now().Add(time.Hour).Unix(),
	}}
	cli(ownerPolicy, nil, "policy")
	candidate := rsi.Candidate{ID: "owner-promotion", Baseline: initial.Revision, Target: prepared.Revision, PolicyID: ownerPolicy.ID, Goal: "Owner approves promotion in a disposable root"}
	cli(candidate, nil, "propose")
	var trialDecision string
	for _, event := range report.Audit {
		var evidence rsi.Evidence
		if event.Kind == "candidate.decided" && json.Unmarshal(event.Detail, &evidence) == nil && evidence.CandidateID == report.Candidate && evidence.Passed {
			trialDecision = event.Reference
			break
		}
	}
	if trialDecision == "" {
		t.Fatal("trial verification did not record a decision")
	}
	if _, stderr, err := invoke(nil, "promote", candidate.ID, trialDecision); err == nil || !strings.Contains(stderr, rsi.ErrNotFound.Error()) {
		t.Fatalf("trial evidence was accepted in the target root: %v %s", err, stderr)
	}
	assertSelection(initial)
	cli(nil, &decision, "verify", candidate.ID)
	if decision.ID == "" {
		t.Fatal("owner verification did not return a decision")
	}
	assertSelection(initial)
	selected := rsi.Status{Revision: prepared.Revision, Epoch: initial.Epoch + 1}
	workerCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	worker := exec.CommandContext(workerCtx, bin, "-config", config, "-test-bridge", "main", "-test-events", "web", "serve")
	var workerLog bytes.Buffer
	worker.Stdout, worker.Stderr = &workerLog, &workerLog
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = worker.Process.Signal(os.Interrupt)
		if err := worker.Wait(); err != nil {
			t.Logf("background worker stopped: %v\n%s", err, workerLog.String())
		}
	}()
	for {
		var got rsi.Status
		cli(nil, &got, "status")
		if got == selected {
			break
		}
		if got != initial || workerCtx.Err() != nil {
			t.Fatalf("background worker selection %+v, want %+v", got, selected)
		}
		time.Sleep(50 * time.Millisecond)
	}
	cli(nil, nil, "work")
	assertSelection(selected)
	var audit []rsi.Audit
	cli(nil, &audit, "audit")
	promoted := 0
	for _, event := range audit {
		if event.Kind != "candidate.promoted" {
			continue
		}
		var detail struct {
			Candidate string `json:"candidate_id"`
			Decision  string `json:"decision_ref"`
		}
		if err := json.Unmarshal(event.Detail, &detail); err != nil || detail.Candidate != candidate.ID || detail.Decision != decision.ID {
			t.Fatalf("worker accepted the wrong proof: %+v, %v", detail, err)
		}
		promoted++
	}
	if promoted != 1 {
		t.Fatalf("expected one worker promotion, got %d", promoted)
	}
	t.Logf("package %s, target decision %s, target selection before promotion %+v, after %+v", pkg.Digest, decision.ID, initial, selected)
}

func trialSource(t *testing.T, m rsiplugin.Manifest) trial.Source {
	t.Helper()
	root := t.TempDir()
	data, err := os.ReadFile(fixtureExecutable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plugin"), data, 0700); err != nil {
		t.Fatal(err)
	}
	m, err = rsi.Seal(root, m)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(root, "steward.plugin.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	digest, err := rsiplugin.Digest("steward.rsi.package/1", m)
	if err != nil {
		t.Fatal(err)
	}
	return trial.Source{Directory: root, Digest: digest}
}

func trialRevision(t *testing.T, digest, tag string) string {
	t.Helper()
	config, _ := json.Marshal(map[string]string{"tag": tag})
	revision, err := rsiplugin.Digest("steward.rsi.graph/1", rsiplugin.Graph{Protocol: rsiplugin.Protocol,
		Bindings: []rsiplugin.Binding{{InstanceID: "test", PackageDigest: digest, Config: config, StateNamespace: "test", StateVersion: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	return revision
}
