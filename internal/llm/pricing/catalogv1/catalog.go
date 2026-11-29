// Package catalogv1 indexes the original bundled API reference price catalog.
package catalogv1

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/llm/provider"
)

type key struct{ endpoint, model string }
type Entry struct {
	Model           provider.Model
	Version, Source string
}
type Catalog struct{ models map[key]Entry }

func New() Catalog {
	c := Catalog{models: map[key]Entry{}}
	ambiguous := map[key]bool{}
	for _, name := range provider.Providers() {
		for _, m := range provider.Models(name) {
			if m.Type != "chat" || (m.API != provider.OpenAICompletions && m.API != provider.OpenAIResponses && m.API != provider.CodexResponses) {
				continue
			}
			hash, err := llm.EndpointHash(strings.TrimRight(m.BaseURL, "/"))
			if err != nil || hash == "" {
				continue
			}
			if name == "openai-codex" {
				hash = "account" // Subscription reference rates; no endpoint in its snapshot.
			}
			k := key{hash, m.ID}
			data, _ := json.Marshal(m.Cost)
			if old, exists := c.models[k]; exists {
				previous, _ := json.Marshal(old.Model.Cost)
				if string(data) != string(previous) {
					ambiguous[k] = true
				}
				continue
			}
			sum := sha256.Sum256(data)
			c.models[k] = Entry{m, "catalog-" + hex.EncodeToString(sum[:8]), "Bundled catalog (Pi AI 1.5.0) / " + name}
		}
	}
	for k := range ambiguous {
		delete(c.models, k)
	}
	aliases := map[key]Entry{}
	for k, e := range c.models {
		if k.endpoint != "account" {
			hash, _ := llm.EndpointHash(strings.TrimRight(e.Model.BaseURL, "/") + "/")
			aliases[key{hash, k.model}] = e
		}
	}
	for k, e := range aliases {
		c.models[k] = e
	}
	return c
}

func (c Catalog) Find(kind, endpointHash, wire, model string) (Entry, bool) {
	endpoint := endpointHash
	switch kind {
	case "openai_account":
		endpoint = "account"
	case "openai_compatible":
		if endpoint == "" || (wire != "openai_completions" && wire != "openai_responses") {
			return Entry{}, false
		}
	default:
		return Entry{}, false
	}
	entry, ok := c.models[key{endpoint, model}]
	return entry, ok
}

func MicroRate(value float64) (int64, bool) {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return 0, false
	}
	r, ok := new(big.Rat).SetString(strconv.FormatFloat(value, 'f', -1, 64))
	if !ok {
		return 0, false
	}
	r.Mul(r, big.NewRat(1000000, 1))
	if !r.IsInt() || !r.Num().IsInt64() {
		return 0, false
	}
	return r.Num().Int64(), true
}
