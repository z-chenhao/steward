package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/connector/tavily"
	"github.com/z-chenhao/assistant/internal/plugin/webaccess"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/internal/tool"
	"github.com/z-chenhao/assistant/internal/webcontent"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func (r *Runs) tavilyExtractSpecs(ctx context.Context, tx *sql.Tx, specs []tool.Spec) ([]tool.Spec, error) {
	index := slices.IndexFunc(specs, func(spec tool.Spec) bool { return spec.Name == webaccess.TavilyExtractName })
	if index < 0 {
		return specs, nil
	}
	var available bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rsi_control c JOIN rsi_graph g ON g.revision=c.active_graph,
json_each(g.graph_json,'$.bindings') b JOIN rsi_package p ON p.digest=json_extract(b.value,'$.package_digest'),json_each(p.manifest_json,'$.provides') s
WHERE c.stopped=0 AND NOT EXISTS(SELECT 1 FROM rsi_quarantine q WHERE q.revision=g.revision) AND json_extract(s.value,'$.contract')=?)`, webaccess.TavilyExtractContract).Scan(&available)
	if err != nil || available {
		return specs, err
	}
	return slices.Delete(slices.Clone(specs), index, index+1), nil
}

func (t *tools) executeTavilyExtract(ctx context.Context, inv tool.Invocation, run agent.Run, args string) (tool.Result, error) {
	var request webaccess.TavilyExtractRequest
	if json.Unmarshal([]byte(args), &request) != nil || len(request.URLs) == 0 || len(request.URLs) > webaccess.TavilyExtractMaxURLs {
		return tool.Failure("INVALID_ARGUMENT"), nil
	}
	seen := make(map[string]bool, len(request.URLs))
	urlBytes := 0
	for _, target := range request.URLs {
		urlBytes += len(target)
		if urlBytes > 4096 {
			return tool.Failure("RESOURCE_LIMIT"), nil
		}
		if webcontent.ValidURL(target) != nil || seen[target] {
			return tool.Failure("INVALID_ARGUMENT"), nil
		}
		u, _ := url.Parse(target)
		if u.Fragment != "" || !strings.Contains(strings.TrimSuffix(u.Hostname(), "."), ".") && !strings.Contains(u.Hostname(), ":") {
			return tool.Failure("INVALID_ARGUMENT"), nil
		}
		seen[target] = true
	}
	if t.runs.plugins == nil || !t.runs.webAccess.AllowsTavilyExtract() {
		return tool.Failure("PERMISSION_DENIED"), nil
	}
	managed, err := t.runs.managedRunService(ctx, t.claim.RunID(), webaccess.TavilyExtractContract)
	if err != nil {
		return tool.Result{}, err
	}
	if !managed {
		return tool.Failure("PROVIDER_UNAVAILABLE"), nil
	}
	h := t.runs.pluginHostWithFence(t.fence)
	revision, err := requiredRunBinding(ctx, h.Store, t.claim.RunID())
	if err != nil {
		return tool.Result{}, err
	}
	check := func(c context.Context) error {
		return t.runs.evidenceReadTx(c, func(tx *sql.Tx) error {
			_, name, original, err := t.acceptedBuiltin(c, tx, inv)
			if err != nil {
				return err
			}
			if name != webaccess.TavilyExtractName || original != args || t.runs.webResourceIdentity(run, name) != runWebResource(run, name) {
				return tool.ErrApprovalDenied
			}
			return t.runs.pluginDispatchFence(c, tx, t.claim.RunID())
		})
	}
	dispatched := false
	var failure string
	var evidence webaccess.TavilyExtractEvidence
	port := rsi.Resource{
		Contract:     webaccess.TavilyExtractSource,
		InputSchema:  json.RawMessage(`{"type":"object","additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","properties":{"texts":{"type":"array","minItems":1,"maxItems":5,"items":{"type":"string","maxLength":2097152}}},"required":["texts"],"additionalProperties":false}`),
		Invoke: func(c context.Context, key string, _ json.RawMessage) (json.RawMessage, error) {
			if key != "accepted-urls" || dispatched {
				return nil, tool.ErrApprovalDenied
			}
			dispatched = true
			cfg := t.runs.webAccess
			facts, code := tavily.Extract(c, tavily.Connection{SecretRef: cfg.TavilySecretRef}, request.URLs, t.runs.webSecrets, t.runs.tavilyTransport)
			if code == "" {
				evidence, code = tavilyEvidence(request.URLs, facts, time.Now().UTC())
			}
			if code != "" {
				failure = code
				return nil, rsi.ErrInvalid
			}
			texts := make([]string, len(request.URLs))
			for i, receipt := range evidence.Receipts {
				if receipt.PageIndex != nil {
					texts[i] = evidence.Pages[*receipt.PageIndex].Text
				}
			}
			return json.Marshal(webaccess.TavilyExtractReply{Texts: texts})
		},
	}
	input, _ := json.Marshal(request)
	raw, err := h.DriveService(ctx, revision, webaccess.TavilyExtractContract, input, nil, check, []rsi.Resource{port})
	t.runs.host.boundary("after_tavily_extract_method")
	if authority := t.runs.evidenceReadTx(context.WithoutCancel(ctx), func(tx *sql.Tx) error { return t.fence(context.WithoutCancel(ctx), tx) }); authority != nil {
		return tool.Result{}, authority
	}
	switch failure {
	case "AUTH_REQUIRED":
		return tool.Failure("PERMISSION_DENIED"), nil
	case "RATE_LIMITED", "RESOURCE_LIMIT":
		return tool.Failure("RESOURCE_LIMIT"), nil
	case "INVALID_PROVIDER_RESPONSE", "PROVIDER_UNAVAILABLE":
		return tool.Failure("PROVIDER_UNAVAILABLE"), nil
	case "UNKNOWN_SIDE_EFFECT", "CANCELLED", "INVALID_ARGUMENT":
		return tool.Failure(failure), nil
	}
	var plan webaccess.TavilyExtractPlan
	if err != nil || !dispatched || rsiplugin.DecodeResult(raw, &plan) != nil || len(plan.PreviewBytes) != len(request.URLs) {
		if dispatched {
			return tool.Failure("UNKNOWN_SIDE_EFFECT"), nil
		}
		return tool.Failure("PROVIDER_UNAVAILABLE"), nil
	}
	body, err := json.Marshal(evidence)
	if err != nil || len(body) > webaccess.MaxEvidenceBytes {
		return tool.Failure("RESOURCE_LIMIT"), nil
	}
	preview := evidence
	preview.Pages = append([]webaccess.Page(nil), evidence.Pages...)
	for i, receipt := range evidence.Receipts {
		n := plan.PreviewBytes[i]
		if receipt.PageIndex == nil {
			if n != 0 {
				return tool.Failure("UNKNOWN_SIDE_EFFECT"), nil
			}
			continue
		}
		page := &preview.Pages[*receipt.PageIndex]
		text, valid := webOriginalRange(page.Text, 0, n)
		if !valid || n > webaccess.TavilyExtractPreviewBytes {
			return tool.Failure("UNKNOWN_SIDE_EFFECT"), nil
		}
		page.Text = text
	}
	result := tool.Result{HostFence: webPublicationReceipt{Revision: revision, Name: webaccess.TavilyExtractName}}
	envelope := struct {
		webaccess.TavilyExtractEvidence
		ResponseID string `json:"responseId,omitempty"`
		HasMore    bool   `json:"has_more"`
	}{TavilyExtractEvidence: preview, HasMore: len(evidence.Pages) > 0}
	if size, _ := json.Marshal(envelope); len(size) > 60<<10 {
		// Keep all source receipts even if JSON escaping exhausts the preview budget.
		envelope.Pages = nil
	}
	if len(evidence.Pages) == 0 {
		raw, _ := json.Marshal(envelope)
		result.Text = string(raw)
		return result, nil
	}
	result.Output = &tool.BinaryOutput{Name: "tavily-extract-evidence.json", MediaType: "application/json", Reader: bytes.NewReader(body), ResultJSON: func(ref string) string {
		envelope.ResponseID = ref
		out, _ := json.Marshal(envelope)
		return string(out)
	}}
	return result, nil
}

func tavilyEvidence(urls []string, facts tavily.ExtractFacts, observed time.Time) (webaccess.TavilyExtractEvidence, string) {
	got := make(map[string]tavily.ExtractRow, len(facts.Results))
	failed := make(map[string]bool, len(facts.FailedResults))
	for _, row := range facts.Results {
		if _, duplicate := got[row.URL]; duplicate {
			return webaccess.TavilyExtractEvidence{}, "INVALID_PROVIDER_RESPONSE"
		}
		got[row.URL] = row
	}
	for _, row := range facts.FailedResults {
		if _, conflict := got[row.URL]; conflict || failed[row.URL] {
			return webaccess.TavilyExtractEvidence{}, "INVALID_PROVIDER_RESPONSE"
		}
		failed[row.URL] = true
	}
	if len(got)+len(failed) != len(urls) {
		return webaccess.TavilyExtractEvidence{}, "INVALID_PROVIDER_RESPONSE"
	}
	out := webaccess.TavilyExtractEvidence{
		Document: webaccess.Document{Version: 1}, Provider: "tavily", Operation: "extract",
		RetrievedAt: observed.Format(time.RFC3339Nano), Untrusted: true,
	}
	if facts.Usage != nil && facts.Usage.Credits != nil && *facts.Usage.Credits >= 0 {
		out.Credits = facts.Usage.Credits
	}
	for _, source := range urls {
		receipt := webaccess.TavilySourceReceipt{URL: source, Status: "extraction_failed"}
		row, ok := got[source]
		switch {
		case ok && strings.TrimSpace(row.RawContent) != "":
			index := len(out.Pages)
			receipt.Status, receipt.PageIndex = "extracted", &index
			receipt.ContentHash = webaccess.Hash(row.RawContent)
			receipt.ContentBytes = len(row.RawContent)
			if _, err := time.Parse(time.RFC3339Nano, row.PublishedDate); err == nil {
				receipt.PublishedDate = row.PublishedDate
			} else if _, err := time.Parse(time.DateOnly, row.PublishedDate); err == nil {
				receipt.PublishedDate = row.PublishedDate
			}
			out.Pages = append(out.Pages, webaccess.Page{URL: source, Text: row.RawContent, RetrievedAt: out.RetrievedAt, MediaType: "text/markdown", Untrusted: true, Freshness: "provider extraction may omit original page content"})
		case ok:
			receipt.Status = "missing_content"
		case !failed[source]:
			return webaccess.TavilyExtractEvidence{}, "INVALID_PROVIDER_RESPONSE"
		}
		out.Receipts = append(out.Receipts, receipt)
	}
	return out, ""
}
