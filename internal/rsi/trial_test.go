package rsi_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/internal/rsi/trial"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func TestPluginTrialUsesSDKAndRollsBackOnlyAfterObservedFailure(t *testing.T) {
	requireSandbox(t)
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
	baseRevision := trialRevision(t, baseline.Digest, "-baseline")
	targetRevision := trialRevision(t, target.Digest, "-candidate")
	plan := trial.Plan{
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
		Observe: trial.Invocation{Contract: "steward.echo/1", Input: json.RawMessage(`{"text":"effect"}`)}, Expected: json.RawMessage(`{"text":"effect-candidate-generated"}`), MaxCases: 7, TimeoutMS: 15000, RollbackMS: 8000,
	}
	for _, name := range []string{"passes", "mismatch", "unknown", "wrong-graph", "wrong-build", "budget", "independent-gate", "generator-cannot-propose"} {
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
			case "wrong-graph":
				p.TargetRevision = trialRevision(t, target.Digest, "-unauthorized")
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
			report, err := trial.Run(context.Background(), p)
			if !errors.Is(err, wantErr) || report.Observation != wantObservation || report.Selected != (rsi.Status{Revision: wantRevision, Epoch: wantEpoch}) || report.Cases != wantCases {
				t.Fatalf("observation %q, selection %+v, cases %d, error %v", report.Observation, report.Selected, report.Cases, err)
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
			if report.Build == nil || *report.Build != (trial.BuildReceipt{Template: template.Digest, Package: targetDigest, Recipe: recipeDigest}) {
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
			if observations != 1 || accepted != 1 || (completed == 0) != (wantObservation == "unknown") {
				t.Fatalf("incorrect observation journal: %d observed, %d accepted, %d completed", observations, accepted, completed)
			}
			if wantEpoch == 3 && (report.Rollback == nil || report.Rollback.Previous != targetRevision || report.Rollback.Current != baseRevision) {
				t.Fatalf("missing rollback receipt: %+v", report.Rollback)
			}
		})
	}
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
