package tavily

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/z-chenhao/assistant/internal/llm"
)

const ExtractBodyLimit = 2 << 20

type ExtractRow struct {
	URL           string `json:"url"`
	RawContent    string `json:"raw_content"`
	PublishedDate string `json:"published_date"`
}

type ExtractFacts struct {
	Results       []ExtractRow `json:"results"`
	FailedResults []struct {
		URL string `json:"url"`
	} `json:"failed_results"`
	Usage *struct {
		Credits *int `json:"credits"`
	} `json:"usage"`
}

// Extract issues one bounded POST. After dispatch, a lost receipt is ambiguous
// because the provider can already have consumed credits.
func Extract(ctx context.Context, c Connection, urls []string, secrets llm.SecretStore, transport http.RoundTripper) (facts ExtractFacts, code string) {
	if secrets == nil || c.SecretRef == "" {
		return facts, "AUTH_REQUIRED"
	}
	secret, err := secrets.Get(ctx, c.SecretRef)
	if err != nil || len(secret) == 0 || len(secret) > 16384 || strings.ContainsAny(string(secret), "\r\n\x00") {
		return facts, "AUTH_REQUIRED"
	}
	containsSecret := func(value string) bool {
		return strings.Contains(value, string(secret)) || strings.Contains(value, url.QueryEscape(string(secret))) || strings.Contains(value, url.PathEscape(string(secret)))
	}
	for _, target := range urls {
		if containsSecret(target) {
			return facts, "INVALID_ARGUMENT"
		}
	}
	payload, _ := json.Marshal(struct {
		URLs                 []string `json:"urls"`
		ExtractDepth         string   `json:"extract_depth"`
		Format               string   `json:"format"`
		IncludePublishedDate bool     `json:"include_published_date"`
		IncludeUsage         bool     `json:"include_usage"`
	}{URLs: urls, ExtractDepth: "basic", Format: "markdown", IncludePublishedDate: true, IncludeUsage: true})
	if ctx.Err() != nil {
		return facts, "CANCELLED"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.tavily.com/extract", bytes.NewReader(payload))
	if err != nil {
		return facts, "INVALID_ARGUMENT"
	}
	request.Header.Set("Authorization", "Bearer "+string(secret))
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: transport, Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return facts, "UNKNOWN_SIDE_EFFECT"
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return facts, "AUTH_REQUIRED"
	case http.StatusTooManyRequests:
		return facts, "RATE_LIMITED"
	case 432: // Tavily plan usage limit.
		return facts, "RESOURCE_LIMIT"
	default:
		if response.StatusCode >= 500 {
			return facts, "UNKNOWN_SIDE_EFFECT"
		}
		return facts, "PROVIDER_UNAVAILABLE"
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, ExtractBodyLimit+1))
	if err != nil {
		return facts, "UNKNOWN_SIDE_EFFECT"
	}
	if len(raw) > ExtractBodyLimit {
		return facts, "RESOURCE_LIMIT"
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, &facts) != nil || facts.Results == nil || facts.FailedResults == nil {
		return ExtractFacts{}, "INVALID_PROVIDER_RESPONSE"
	}
	for _, row := range facts.Results {
		if containsSecret(row.URL) || containsSecret(row.RawContent) || containsSecret(row.PublishedDate) {
			return ExtractFacts{}, "INVALID_PROVIDER_RESPONSE"
		}
	}
	for _, row := range facts.FailedResults {
		if containsSecret(row.URL) {
			return ExtractFacts{}, "INVALID_PROVIDER_RESPONSE"
		}
	}
	return facts, ""
}
