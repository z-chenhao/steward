// Package searchv1 computes the original lexical and related-term scores.
package searchv1

import (
	"iter"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"
)

type TermOrder uint8

const (
	NativeOrder TermOrder = iota
	SortedOrder
)

type Score struct {
	Index int
	Value float64
}

func entries(counts map[string]float64, order TermOrder) iter.Seq2[string, float64] {
	if order == NativeOrder {
		return maps.All(counts)
	}
	ordered := slices.Sorted(maps.Keys(counts))
	return func(yield func(string, float64) bool) {
		for _, word := range ordered {
			if !yield(word, counts[word]) {
				return
			}
		}
	}
}

func terms(text string) map[string]float64 {
	out := map[string]float64{}
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	for _, word := range words {
		if len([]rune(word)) > 1 {
			out[word]++
		}
		// CJK has no whitespace word boundaries. Index adjacent characters as well.
		rs := []rune(word)
		for i := 0; i+1 < len(rs); i++ {
			if unicode.Is(unicode.Han, rs[i]) && unicode.Is(unicode.Han, rs[i+1]) {
				out[string(rs[i:i+2])]++
			}
		}
	}
	return out
}

// Scores captures the shared lexical and co-occurrence calculation. Ordering
// among retained Task records remains specific to each original caller.
func Scores(text []string, query string, order TermOrder) []Score {
	vectors := make([]map[string]float64, len(text))
	df := map[string]float64{}
	q := terms(query)
	queryTerms := entries(q, order)
	for i, document := range text {
		vectors[i] = terms(document)
		for word := range vectors[i] {
			df[word]++
		}
	}
	idf := func(word string) float64 { return 1 + math.Log(1+float64(len(text))/(1+df[word])) }
	// Expansion only uses terms from documents with lexical evidence.
	expansion := map[string]float64{}
	for _, v := range vectors {
		overlap := 0.0
		for word := range queryTerms {
			if v[word] > 0 {
				overlap += idf(word)
			}
		}
		if overlap > 0 {
			norm := math.Sqrt(float64(len(v)))
			for word := range entries(v, order) {
				expansion[word] += overlap * idf(word) / norm
			}
		}
	}
	for word := range queryTerms {
		expansion[word] += 2 * idf(word)
	}
	expanded := entries(expansion, order)
	queryNorm := 0.0
	if order == SortedOrder {
		queryNorm = normSquared(expanded)
	}
	ranked := []Score{}
	for i, v := range vectors {
		lexical := 0.0
		dot, norm := 0.0, 0.0
		for word, count := range entries(v, order) {
			weight := (1 + math.Log(count)) * idf(word)
			norm += weight * weight
			dot += weight * expansion[word]
			if q[word] > 0 {
				lexical += idf(word)
			}
		}
		if order == NativeOrder {
			queryNorm = normSquared(expanded)
		}
		semantic := 0.0
		if norm > 0 && queryNorm > 0 {
			semantic = dot / math.Sqrt(norm*queryNorm)
		}
		if query != "" && lexical == 0 && semantic < 0.15 {
			continue
		}
		ranked = append(ranked, Score{Index: i, Value: lexical + semantic})
	}
	return ranked
}

func normSquared(terms iter.Seq2[string, float64]) float64 {
	var norm float64
	for _, weight := range terms {
		norm += weight * weight
	}
	return norm
}
