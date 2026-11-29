// Package referencepricing owns the bundled reference-rate policy.
package referencepricing

import (
	"sort"

	"github.com/z-chenhao/assistant/internal/llm/pricing/catalogv1"
	"github.com/z-chenhao/assistant/internal/llm/provider"
	"github.com/z-chenhao/assistant/internal/plugin/referencepricing/contract"
)

type Catalog struct{ base catalogv1.Catalog }

func New() *Catalog {
	return &Catalog{base: catalogv1.New()}
}

func (c *Catalog) Lookup(req contract.Request) *contract.Table {
	e, ok := c.base.Find(req.ProviderKind, req.EndpointHash, req.WireAPI, req.ModelID)
	if !ok {
		return nil
	}
	convert := func(in provider.CostRates) (contract.Rates, bool) {
		values := []float64{in.Input, in.Output, in.CacheRead, in.CacheWrite}
		out := [4]int64{}
		for i, v := range values {
			n, ok := catalogv1.MicroRate(v)
			if !ok {
				return contract.Rates{}, false
			}
			out[i] = n
		}
		return contract.Rates{Input: out[0], Output: out[1], CacheRead: out[2], CacheWrite: out[3]}, true
	}
	base, ok := convert(e.Model.Cost)
	if !ok {
		return nil
	}
	out := &contract.Table{Currency: "USD", Source: e.Source, Version: e.Version, Base: base, Tiers: []contract.Tier{}}
	seen := map[int64]bool{}
	for _, tier := range e.Model.Cost.Tiers {
		if seen[tier.InputTokensAbove] {
			continue
		}
		seen[tier.InputTokensAbove] = true
		rates, ok := convert(provider.CostRates{Input: tier.Input, Output: tier.Output, CacheRead: tier.CacheRead, CacheWrite: tier.CacheWrite})
		if !ok {
			return nil
		}
		out.Tiers = append(out.Tiers, contract.Tier{Above: tier.InputTokensAbove, Rates: rates})
	}
	sort.Slice(out.Tiers, func(i, j int) bool { return out.Tiers[i].Above < out.Tiers[j].Above })
	return out
}
