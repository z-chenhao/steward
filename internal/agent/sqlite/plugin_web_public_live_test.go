package sqlite

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/plugin/webaccess"
	"github.com/z-chenhao/assistant/internal/webcontent"
)

func TestLiveWebAccessManagedPublicPage(t *testing.T) {
	if os.Getenv("STEWARD_WEB_ACCESS_LIVE") != "1" {
		t.Skip("explicit live-network opt-in")
	}
	t.Run("public TLS literal", func(t *testing.T) {
		checkLiveManagedPage(t, webaccess.Config{}, "https://1.1.1.1/cdn-cgi/trace", "", "tls=", nil)
	})
	t.Run("public HTML direct", func(t *testing.T) {
		checkLiveManagedPage(t, webaccess.Config{}, "https://go.dev/doc/", "Documentation", "Getting started", nil)
	})
	t.Run("public HTML with explicit HTTPS DNS", func(t *testing.T) {
		cfg := webaccess.Config{PublicDNS: webcontent.CloudflarePublicDNS}
		checkLiveManagedPage(t, cfg, "https://go.dev/doc/", "Documentation", "Getting started", nil)
	})
	t.Run("public HTML capture", func(t *testing.T) {
		path := os.Getenv("STEWARD_WEB_ACCESS_PAGE_CAPTURE")
		if path == "" {
			t.Skip("set STEWARD_WEB_ACCESS_PAGE_CAPTURE to a fresh HTTPS capture of https://go.dev/doc/")
		}
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) == 0 || len(raw) > 2<<20 {
			t.Fatal("invalid capture", err)
		}
		t.Logf("HTML capture SHA256=%s", webaccess.Hash(string(raw)))
		checkLiveManagedPage(t, webaccess.Config{}, "https://go.dev/doc/", "Documentation", "Getting started", raw)
	})
}

func checkLiveManagedPage(t *testing.T, cfg webaccess.Config, sourceURL, title, marker string, capture []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	calls := []llm.ToolCall{{ID: "managed-public-page", Name: webaccess.FetchName, Arguments: `{"url":"` + sourceURL + `"}`}}
	s, r, claim, executor, exchange := admitPolicyRun(t, webaccess.Definitions(cfg), calls, false, func(s *Store, r *Runs) {
		r.ConfigureWebAccess(cfg, nil)
		if capture != nil {
			// Swap only the public network response. The accepted call, route,
			// managed HTML decoder, and durable publication use their real paths.
			r.webFetch = func(c context.Context, requested string) (webcontent.Page, error) {
				page := webcontent.Page{URL: requested, MediaType: "text/html", RetrievedAt: time.Now().UTC().Format(time.RFC3339), Untrusted: true}
				return webcontent.DecodePage(c, webcontent.Config{}, page, "fetch", "", capture)
			}
		}
		installRuntimeFeature(t, s, r, "web-access", webOwnerPolicy(5, 0))
	})
	defer r.Release(context.Background(), claim)
	stop := keepRunClaim(r, claim)
	defer stop()
	results, err := executor.Execute(ctx, exchange, calls)
	if err != nil || len(results) != 1 {
		t.Fatal(results, err)
	}
	if results[0].Error != nil {
		if cfg.PublicDNS == "" && capture == nil && title != "" && len(results[0].ArtifactRefs) == 0 && results[0].Error.Code == "WEB_ADDRESS_BLOCKED" && !results[0].Error.Retryable {
			ips, _ := net.DefaultResolver.LookupNetIP(ctx, "ip", "go.dev")
			for _, ip := range ips {
				if netip.MustParsePrefix("198.18.0.0/15").Contains(ip.Unmap()) {
					if _, err := (webcontent.Config{}).Fetch(ctx, sourceURL); err == nil || err.Error() != "WEB_ADDRESS_BLOCKED" {
						t.Fatal("reserved DNS did not trigger the public fetch guard", err)
					}
					t.Skip("direct hostname fetch refused: DNS resolved to 198.18.0.0/15")
				}
			}
		}
		t.Fatal(results[0].Error)
	}
	if len(results[0].ArtifactRefs) != 1 {
		t.Fatal("missing durable source artifact")
	}
	var envelope struct {
		webaccess.Page
		Ref        string `json:"artifact_ref"`
		TotalBytes int    `json:"total_bytes"`
		NextOffset int    `json:"next_offset"`
		HasMore    bool   `json:"has_more"`
	}
	if json.Unmarshal([]byte(results[0].Text), &envelope) != nil || envelope.URL != sourceURL || !strings.Contains(envelope.Title, title) || envelope.RetrievedAt == "" || !envelope.Untrusted || envelope.Ref != results[0].ArtifactRefs[0] {
		t.Fatal("managed public fetch lost page data or attribution")
	}
	full := readArtifact(t, s, toolRunScope(t, s, claim.RunID()), envelope.Ref)
	if !strings.Contains(full, marker) || len(full) != envelope.TotalBytes || !strings.HasPrefix(full, envelope.Text) || envelope.NextOffset != len(envelope.Text) || envelope.HasMore != (len(full) > len(envelope.Text)) {
		t.Fatal("public page evidence or continuation differs from source result")
	}
	if scalar(t, s, `SELECT count(*) FROM rsi_run r,json_each(r.managed_services_json) c WHERE r.run_id=? AND c.value=?`, claim.RunID(), webaccess.FetchContract) != 1 {
		t.Fatal("public page skipped the frozen managed service")
	}
	t.Logf("%s title=%q extracted=%d preview=%d", envelope.URL, envelope.Title, len(full), len(envelope.Text))
}
