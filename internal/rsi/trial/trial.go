// Package trial runs a one-shot, local rehearsal of a preauthorized plugin change.
package trial

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	agentsqlite "github.com/z-chenhao/assistant/internal/agent/sqlite"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

type Source struct {
	Directory string `json:"directory"`
	Digest    string `json:"digest"`
}

type Invocation struct {
	Contract string          `json:"contract"`
	Input    json.RawMessage `json:"input"`
}

type Plan struct {
	Instance        string          `json:"instance"`
	Baseline        Source          `json:"baseline"`
	BaselineConfig  json.RawMessage `json:"baseline_config"`
	BaselinePolicy  rsi.Policy      `json:"baseline_policy"`
	Target          Build           `json:"target"`
	TargetRevision  string          `json:"authorized_target_revision"`
	TargetPolicy    rsi.Policy      `json:"target_policy"`
	Generate        Invocation      `json:"generate"`
	ProposalService string          `json:"proposal_service"`
	Observe         Invocation      `json:"observe"`
	Expected        json.RawMessage `json:"expected"`
	MaxCases        int             `json:"max_cases"`
	TimeoutMS       int             `json:"timeout_ms"`
	RollbackMS      int             `json:"rollback_timeout_ms"`
	ExportDirectory string          `json:"export_directory,omitempty"`
}

type Report struct {
	PlanDigest      string        `json:"plan_digest,omitempty"`
	Build           *BuildReceipt `json:"build,omitempty"`
	Candidate       string        `json:"candidate_id,omitempty"`
	Observation     string        `json:"observation,omitempty"`
	Selected        rsi.Status    `json:"selection"`
	Cases           int           `json:"verification_cases"`
	ElapsedMS       int64         `json:"elapsed_ms"`
	Rollback        *rsi.Receipt  `json:"rollback,omitempty"`
	Audit           []rsi.Audit   `json:"audit,omitempty"`
	ExportDirectory string        `json:"export_directory,omitempty"`
}

// Run opens a fresh store before installing either package. It has no route
// to app configuration, a production provider, credentials, or external effects.
func Run(ctx context.Context, p Plan) (report Report, err error) {
	start := time.Now()
	if p.MaxCases < 2*len(p.BaselinePolicy.Cases)+len(p.TargetPolicy.Cases) ||
		p.TimeoutMS < 1 || p.TimeoutMS > 120_000 ||
		p.RollbackMS < 1 || p.RollbackMS > 30_000 ||
		rsi.ValidatePolicy(p.BaselinePolicy) != nil || rsi.ValidatePolicy(p.TargetPolicy) != nil ||
		!json.Valid(p.Expected) || p.Baseline.Digest == "" || p.Target.Digest == "" || p.Target.Template.Digest == "" || p.TargetRevision == "" {
		return report, rsi.ErrInvalid
	}
	report.PlanDigest, err = rsiplugin.Digest("steward.rsi.trial/1", p)
	if err != nil {
		return report, rsi.ErrInvalid
	}
	root, err := os.MkdirTemp("", "steward-plugin-trial-")
	if err != nil {
		return report, err
	}
	defer os.RemoveAll(root)
	deadline, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutMS)*time.Millisecond)
	defer cancel()
	store, err := agentsqlite.Open(deadline, root)
	if err != nil {
		return report, err
	}
	defer store.Close()
	h := rsi.Host{Catalog: rsi.NewCatalog(root), Store: store.Plugins()}
	probe, drain, closeRuns, err := openRuns(deadline, root, store, h.Catalog, p.Instance)
	if err != nil {
		return report, err
	}
	defer closeRuns()
	var observed *rsi.ResolvedGraph
	defer func() {
		report.ElapsedMS = time.Since(start).Milliseconds()
		read, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		var statusErr, auditErr error
		report.Selected, statusErr = h.Store.Status(read)
		report.Audit, auditErr = h.Store.Audit(read)
		err = errors.Join(err, statusErr, auditErr)
		if err == nil && observed != nil && p.ExportDirectory != "" {
			report.ExportDirectory, err = exportCandidate(deadline, p.ExportDirectory, h.Catalog, *observed)
		}
	}()

	if err = h.Store.PutPolicy(deadline, p.BaselinePolicy); err != nil {
		return report, err
	}
	if err = h.Store.PutPolicy(deadline, p.TargetPolicy); err != nil {
		return report, err
	}
	baseline, err := prepare(deadline, h, p.Baseline, p.Instance, p.BaselineConfig, "")
	if err != nil {
		return report, err
	}
	if err = h.Propose(deadline, rsi.Candidate{ID: "trial-baseline", Target: baseline.Revision, PolicyID: p.BaselinePolicy.ID, Goal: "Establish local baseline"}); err != nil {
		return report, err
	}
	initial, err := activate(deadline, h, &report, "trial-baseline", "", baseline.Revision, 0)
	if err != nil {
		return report, err
	}
	h.ProposalFence = func(context.Context, rsiplugin.Proposal) error { return rsi.ErrRevoked }
	_, generated, err := probe(deadline, h, "trial-generate", p.Generate)
	if err != nil {
		return report, err
	}
	var draft struct {
		Config json.RawMessage `json:"config"`
		Recipe json.RawMessage `json:"recipe"`
	}
	if rsiplugin.DecodeResult(generated, &draft) != nil || !json.Valid(draft.Config) {
		return report, rsi.ErrInvalid
	}
	if p.TargetRevision == baseline.Revision {
		return report, rsi.ErrConflict
	}
	source, built, err := buildCandidate(deadline, h.Catalog, p.Target, draft.Recipe)
	if err != nil {
		return report, err
	}
	report.Build = &built
	target, err := prepare(deadline, h, source, p.Instance, draft.Config, p.TargetRevision)
	if err != nil {
		return report, err
	}
	approved := rsiplugin.Proposal{Target: target.Revision, PolicyID: p.TargetPolicy.ID, Goal: "Evaluate preauthorized local candidate"}
	request, _ := json.Marshal(approved)
	h.ProposalFence = func(_ context.Context, received rsiplugin.Proposal) error {
		if received != approved {
			return rsi.ErrRevoked
		}
		return nil
	}
	_, proposed, err := probe(deadline, h, "trial-propose", Invocation{Contract: p.ProposalService, Input: request})
	if err != nil {
		return report, err
	}
	var receipt rsiplugin.ProposalReceipt
	if rsiplugin.DecodeResult(proposed, &receipt) != nil {
		return report, rsi.ErrInvalid
	}
	candidate, err := h.Store.Candidate(deadline, receipt.CandidateID)
	if err != nil {
		return report, err
	}
	if candidate.Baseline != baseline.Revision || candidate.Target != target.Revision || candidate.PolicyID != p.TargetPolicy.ID {
		return report, rsi.ErrConflict
	}
	report.Candidate = candidate.ID
	if err := drain(deadline); err != nil {
		return report, err
	}
	activation, err := activate(deadline, h, &report, candidate.ID, baseline.Revision, target.Revision, initial.Epoch)
	if err != nil {
		return report, err
	}
	runID, result, callErr := probe(deadline, h, rsi.TrialObservationOperation, p.Observe)
	report.Observation = observe(result, p.Expected, callErr)
	recovery, cancelRecovery := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(p.RollbackMS)*time.Millisecond)
	defer cancelRecovery()
	evidence := rsi.TrialObservation{Activation: activation, PlanDigest: report.PlanDigest, RunID: runID, Instance: p.Instance, Outcome: report.Observation}
	if len(result) > 0 {
		evidence.ResultDigest = rsiplugin.FileDigest(result)
	}
	auditErr := store.Plugins().RecordTrialObservation(recovery, evidence)
	if report.Observation == "passed" && auditErr == nil {
		observed = &target
		return report, nil
	}
	err = h.Propose(recovery, rsi.Candidate{ID: "trial-rollback", Baseline: target.Revision, Target: baseline.Revision, PolicyID: p.BaselinePolicy.ID, Goal: "Restore preauthorized local baseline"})
	if err == nil {
		var rollback rsi.Receipt
		rollback, err = activate(recovery, h, &report, "trial-rollback", target.Revision, baseline.Revision, activation.Epoch)
		if err == nil {
			report.Rollback = &rollback
		}
	}
	if err != nil {
		stop, cancelStop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancelStop()
		err = errors.Join(err, h.Store.Stop(stop, true))
	}
	return report, errors.Join(auditErr, err)
}

func prepare(ctx context.Context, h rsi.Host, source Source, instance string, config json.RawMessage, targetRevision string) (rsi.ResolvedGraph, error) {
	p, err := h.Install(ctx, source.Directory)
	if err != nil {
		return rsi.ResolvedGraph{}, err
	}
	m := p.Manifest
	if p.Digest != source.Digest || len(m.Hooks) != 0 || len(m.Tools) != 0 || len(m.Requires) != 0 {
		return rsi.ResolvedGraph{}, rsi.ErrInvalid
	}
	if targetRevision == "" && (len(m.Requests) != 1 || m.Requests[0] != "evolution.propose") || targetRevision != "" && len(m.Requests) != 0 {
		return rsi.ResolvedGraph{}, rsi.ErrRevoked
	}
	binding := rsiplugin.Binding{InstanceID: instance, PackageDigest: p.Digest, Config: config, StateNamespace: instance, StateVersion: m.State.Version}
	graph := rsiplugin.Graph{Protocol: rsiplugin.Protocol, Bindings: []rsiplugin.Binding{binding}}
	if targetRevision != "" {
		resolved, err := h.Catalog.Resolve(graph)
		if err != nil {
			return rsi.ResolvedGraph{}, err
		}
		if resolved.Revision != targetRevision {
			return rsi.ResolvedGraph{}, rsi.ErrConflict
		}
	}
	return h.Prepare(ctx, graph)
}

func activate(ctx context.Context, h rsi.Host, report *Report, id, previous, revision string, epoch int64) (rsi.Receipt, error) {
	decision, err := h.Verify(ctx, id)
	if decision != "" {
		evidence, evidenceErr := h.Store.Decision(ctx, decision)
		if evidenceErr != nil {
			return rsi.Receipt{}, evidenceErr
		}
		report.Cases += evidence.Cases
	}
	if err != nil {
		return rsi.Receipt{}, err
	}
	return h.Activate(ctx, rsi.Activation{OperationID: id, Expected: previous, Target: revision, DecisionID: decision, ExpectedEpoch: &epoch})
}

func observe(result, expected json.RawMessage, err error) string {
	if errors.Is(err, rsi.ErrUnknown) {
		return "unknown"
	}
	if err != nil {
		return "unavailable"
	}
	got, err := rsiplugin.Canonical(result)
	want, expectedErr := rsiplugin.Canonical(expected)
	if err != nil || expectedErr != nil || !bytes.Equal(got, want) {
		return "mismatch"
	}
	return "passed"
}
