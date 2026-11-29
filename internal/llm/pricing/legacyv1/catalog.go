// Package pricing matches private Host reference estimates to the bundled
// model catalog. Quotes are USD API list prices, never provider invoices.
package pricing

import (
	"math/big"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/llm/pricing/catalogv1"
	"github.com/z-chenhao/assistant/internal/llm/provider"
)

type Catalog struct{ base catalogv1.Catalog }

func New() *Catalog {
	return &Catalog{base: catalogv1.New()}
}

func (c *Catalog) Quote(snapshot llm.Snapshot, usage llm.TokenUsage) (agent.ReferencePrice, bool) {
	e, ok := c.base.Find(snapshot.ProviderKind, snapshot.EndpointHash, snapshot.WireAPI, snapshot.ModelID)
	if !ok || usage.InputTokens < 0 || usage.OutputTokens < 0 || usage.CacheReadTokens < 0 || usage.CacheWriteTokens < 0 {
		return agent.ReferencePrice{}, false
	}
	// Compare without overflowing the sum of disjoint input buckets.
	input := new(big.Int).Add(big.NewInt(usage.InputTokens), big.NewInt(usage.CacheReadTokens))
	input.Add(input, big.NewInt(usage.CacheWriteTokens))
	rates := e.Model.Cost
	threshold := int64(-1)
	for _, tier := range rates.Tiers {
		if input.Cmp(big.NewInt(tier.InputTokensAbove)) > 0 && tier.InputTokensAbove > threshold {
			rates = provider.CostRates{Input: tier.Input, Output: tier.Output, CacheRead: tier.CacheRead, CacheWrite: tier.CacheWrite}
			threshold = tier.InputTokensAbove
		}
	}
	values := []float64{rates.Input, rates.Output, rates.CacheRead, rates.CacheWrite}
	converted := [4]int64{}
	for i, value := range values {
		rate, valid := catalogv1.MicroRate(value)
		if !valid {
			return agent.ReferencePrice{}, false
		}
		converted[i] = rate
	}
	return agent.ReferencePrice{Currency: "USD", Source: e.Source, Price: agent.ModelPrice{
		Model: snapshot.ModelID, Version: e.Version, Input: converted[0], Output: converted[1], CacheRead: converted[2], CacheWrite: converted[3],
	}}, true
}
