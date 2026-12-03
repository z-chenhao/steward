package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/config"
	secretmemory "github.com/z-chenhao/assistant/internal/llm/memory"
	"github.com/z-chenhao/assistant/internal/observer/github"
	"github.com/z-chenhao/assistant/internal/rsi/builtin"
)

type githubDefaultTransport struct {
	source    *url.URL
	transport http.RoundTripper
}

func (p githubDefaultTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.Host != "api.github.com" {
		return nil, errors.New("foreign source origin")
	}
	clone := req.Clone(req.Context())
	clone.URL.Scheme = p.source.Scheme
	clone.URL.Host = p.source.Host
	return p.transport.RoundTrip(clone)
}

func TestGitHubDefaultProductionControlPollAndColdLifecycle(t *testing.T) {
	carrier := os.Getenv("STEWARD_TEST_APP_DEFAULT_BUNDLE")
	if carrier == "" {
		t.Skip("requires the complete default distribution supplied by the github-plugins system gate")
	}
	carrier, err := filepath.Abs(carrier)
	if err != nil {
		t.Fatal(err)
	}
	directories, err := builtin.ShippedDirectories(carrier)
	if err != nil || directories.GitHub == "" {
		t.Fatal("complete default distribution missing", err)
	}
	ctx := context.Background()
	root := t.TempDir()
	cfg, err := config.Load("", func(key string) (string, bool) { return root, key == "STEWARD_DATA_ROOT" })
	if err != nil {
		t.Fatal(err)
	}
	watch := github.Config{Repository: "owner/repo", PullNumber: 7, CredentialRef: "credential:github-default", PollSeconds: 5}
	cfg.GitHub = &watch
	secrets := secretmemory.New()
	if err = secrets.Put(ctx, watch.CredentialRef, []byte("synthetic-source-only-token")); err != nil {
		t.Fatal(err)
	}
	var calls, commentVersion, mergeAt atomic.Int64
	var unavailable atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		if req.Header.Get("Authorization") != "Bearer synthetic-source-only-token" {
			t.Error("source credential identity changed")
		}
		switch req.URL.Path {
		case "/user":
			fmt.Fprint(w, `{"id":1,"login":"owner"}`)
		case "/repos/owner/repo/pulls/7":
			merged := mergeAt.Load()
			state, stamp := "open", "null"
			if merged != 0 {
				state = "closed"
				stamp = fmt.Sprintf("%q", time.Unix(merged, 0).UTC().Format(time.RFC3339))
			}
			fmt.Fprintf(w, `{"id":809,"number":7,"html_url":"https://github.com/owner/repo/pull/7","state":%q,"merged":%t,"merged_at":%s,"head":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"base":{"repo":{"id":99,"full_name":"owner/repo"}}}`, state, merged != 0, stamp)
		case "/repos/owner/repo/pulls/7/comments":
			if unavailable.Load() {
				http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprintf(w, `[{"id":1,"body":"PRIVATE review text %d","updated_at":"2026-11-01T10:00:00Z","html_url":"https://github.com/owner/repo/pull/7#discussion_r1","user":{"id":2,"login":"reviewer"}}]`, commentVersion.Load())
		case "/repos/owner/repo/pulls/7/reviews":
			fmt.Fprint(w, `[]`)
		default:
			fmt.Fprint(w, `{"check_runs":[]}`)
		}
	}))
	defer server.Close()
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	openControl := func() *App {
		t.Helper()
		a, err := open(ctx, cfg, "", secrets, true)
		if err != nil {
			t.Fatal(err)
		}
		host := a.Plugins()
		host.Catalog.Launcher = carrier
		a.runtimeRuns().ConfigurePlugins(host.Catalog)
		// Only the trusted executable-path seam is injected. App/Store/policies,
		// full independent bootstrap and fixed-origin verified TLS reads are real.
		a.githubWatches[watch.Scope()].Prepare = func(ctx context.Context) error {
			web, err := prepareWebDefault(ctx, host, cfg, directories.Extract)
			if err != nil {
				return err
			}
			return builtin.EnsureDefault(ctx, host, directories, web)
		}
		a.githubWatches[watch.Scope()].Client.HTTP = &http.Client{Transport: githubDefaultTransport{endpoint, server.Client().Transport}}
		return a
	}
	a := openControl()
	defer func() {
		if a != nil {
			a.Close()
		}
	}()
	if _, err = a.GitHubStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = a.GitHubTaskBinding(ctx); err != nil {
		t.Fatal(err)
	}
	status, err := a.Plugins().Store.Status(ctx)
	if err != nil || status.Epoch != 0 || calls.Load() != 0 {
		t.Fatal("read-only control initialized runtime or source", status, err)
	}
	service := a.githubWatches[watch.Scope()]
	prepare := service.Prepare
	var startupAttempts atomic.Int64
	service.Prepare = func(ctx context.Context) error {
		if startupAttempts.Add(1) == 1 {
			return errors.New("synthetic initial plugin preparation failure")
		}
		if calls.Load() != 0 {
			t.Error("background watch used the source before plugin preparation succeeded")
		}
		return prepare(ctx)
	}
	if err = a.WithEvents(ctx, cfg, func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			status, err := a.GitHubStatus(ctx)
			if err != nil || status.State == "healthy" {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		}
	}); err != nil {
		t.Fatal("fresh background watcher failed", err)
	}
	selected, err := a.Plugins().Store.Status(ctx)
	if err != nil || selected.Epoch != 1 || startupAttempts.Load() != 2 {
		t.Fatal(selected, err)
	}
	service.Prepare = prepare
	graph, err := a.Plugins().Store.Graph(ctx, selected.Revision)
	if err != nil || len(graph.Graph.Bindings) != len(readDefaultOwnerInventory(t).Instances) {
		t.Fatal("source did not use the full default graph", err)
	}
	var source, method string
	if err = a.store.Transaction(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT content_json,source_method_json FROM github_observation`).Scan(&source, &method)
	}); err != nil {
		t.Fatal(err)
	}
	var frozen github.Method
	if json.Unmarshal([]byte(method), &frozen) != nil || frozen.GraphRevision != selected.Revision {
		t.Fatal("actual App bypassed source method")
	}
	t.Run("Task workbench rule lifecycle", func(t *testing.T) {
		verifyGitHubRuleWorkbench(t, a, carrier, func() { commentVersion.Add(1) }, unavailable.Store, func() {
			mergeAt.Store(time.Now().Add(time.Second).Unix())
		})
	})
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	a = openControl()
	if err = a.PollGitHub(ctx); err != nil {
		t.Fatal("first dependent cold poll", err)
	}
	again, err := a.Plugins().Store.Status(ctx)
	if err != nil || again != selected {
		t.Fatal("cold source changed selection", err)
	}
	if _, err = a.Plugins().Store.Deactivate(ctx, "github-default-stop", selected.Revision); err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	a = openControl()
	err = a.PollGitHub(ctx)
	var failure *github.Failure
	if !errors.As(err, &failure) || failure.Code != "METHOD_UNAVAILABLE" || calls.Load() != before {
		t.Fatal("cold disabled source restored native", err)
	}
	if err = a.SetGitHubWatch(ctx, false); err != nil {
		t.Fatal("independent owner stop unavailable", err)
	}
}
