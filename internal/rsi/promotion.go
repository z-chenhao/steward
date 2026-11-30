package rsi

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

// PromotionRule is an owner's authorization for one candidate and one target
// selection in the same data root as the policy.
type PromotionRule struct {
	CandidateID   string `json:"candidate_id"`
	Baseline      string `json:"baseline"`
	Target        string `json:"target"`
	ExpectedEpoch int64  `json:"expected_epoch"`
	ExpiresUnix   int64  `json:"expires_unix"`
}

func (r PromotionRule) valid() bool {
	return identifier.MatchString(r.CandidateID) && contentDigest.MatchString(r.Baseline) &&
		contentDigest.MatchString(r.Target) && r.Baseline != r.Target && r.ExpectedEpoch > 0 && r.ExpiresUnix > 0
}

func (r PromotionRule) Matches(c Candidate) bool {
	return r.CandidateID == c.ID && r.Baseline == c.Baseline && r.Target == c.Target
}

// Promote consumes an existing local decision. It does not run a verification
// or business case, install packages, or apply a change to another root.
func (h Host) Promote(ctx context.Context, candidateID, decisionID string) (Receipt, error) {
	c, err := h.Store.Candidate(ctx, candidateID)
	if err != nil {
		return Receipt{}, err
	}
	p, err := h.Store.Policy(ctx, c.PolicyID)
	if err != nil {
		return Receipt{}, err
	}
	if p.Promotion == nil || !p.Promotion.Matches(c) {
		return Receipt{}, ErrRevoked
	}
	a := Activation{OperationID: "promotion:" + p.ID, Expected: c.Baseline, Target: c.Target,
		DecisionID: decisionID, ExpectedEpoch: &p.Promotion.ExpectedEpoch, PromotionPolicy: p.ID}
	return h.Activate(ctx, a)
}

func (h Host) checkPromotionScope(ctx context.Context, baseline string, target ResolvedGraph) error {
	base, err := h.Store.Graph(ctx, baseline)
	if err != nil {
		return err
	}
	if base.Graph.Protocol != target.Graph.Protocol || len(base.Graph.Bindings) != len(target.Graph.Bindings) {
		return ErrRevoked
	}
	var old, next rsiplugin.Binding
	// Prepare freezes bindings in instance-ID order.
	for i, baseBinding := range base.Graph.Bindings {
		targetBinding := target.Graph.Bindings[i]
		if baseBinding.InstanceID != targetBinding.InstanceID {
			return ErrRevoked
		}
		before, err := rsiplugin.Digest("steward.rsi.promotion-binding/1", baseBinding)
		if err != nil {
			return err
		}
		after, err := rsiplugin.Digest("steward.rsi.promotion-binding/1", targetBinding)
		if err != nil {
			return err
		}
		if before != after {
			if old.InstanceID != "" {
				return ErrRevoked
			}
			old, next = baseBinding, targetBinding
		}
	}
	if old.InstanceID == "" || old.StateNamespace != next.StateNamespace ||
		old.StateVersion != next.StateVersion || old.PackageDigest == next.PackageDigest ||
		len(old.Dependencies)+len(next.Dependencies) != 0 {
		return ErrRevoked
	}
	for _, b := range base.Graph.Bindings {
		for _, dependency := range b.Dependencies {
			if dependency.InstanceID == old.InstanceID {
				return ErrRevoked
			}
		}
	}
	original, err := h.Catalog.Load(old.PackageDigest)
	if err != nil {
		return err
	}
	candidate, err := h.Catalog.Load(next.PackageDigest)
	if err != nil {
		return err
	}
	before, after := original.Manifest, candidate.Manifest
	if before.PluginID != after.PluginID || !pureService(before) || !pureService(after) {
		return ErrRevoked
	}
	oldContract, err := promotionContract(before)
	if err != nil {
		return err
	}
	newContract, err := promotionContract(after)
	if err != nil {
		return err
	}
	if oldContract != newContract {
		return ErrRevoked
	}
	return nil
}

func pureService(m rsiplugin.Manifest) bool {
	return len(m.Provides) > 0 && len(m.Requests)+len(m.Hooks)+len(m.Tools)+len(m.Requires)+len(m.Resources) == 0
}

func promotionContract(m rsiplugin.Manifest) (string, error) {
	services := slices.Clone(m.Provides)
	slices.SortFunc(services, func(a, b rsiplugin.Service) int { return strings.Compare(a.Contract, b.Contract) })
	return rsiplugin.Digest("steward.rsi.promotion-contract/1", struct {
		Services []rsiplugin.Service
		Config   json.RawMessage
		State    rsiplugin.StateSpec
	}{services, m.ConfigSchema, m.State})
}
