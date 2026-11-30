package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/evidence"
	"github.com/z-chenhao/assistant/internal/observer/github"
	"github.com/z-chenhao/assistant/internal/plugin/githubfollowup/contract"
)

func TestGitHubPRMergeRefusesNativeRule(t *testing.T) {
	ctx := context.Background()
	s, _, _, _, cfg, ref := continuationFixture(t, "once")
	watchBatch(t, s, cfg, "")
	err := s.BindGitHubTask(ctx, cfg, github.BindingRequest{TaskRef: ref, TaskEpoch: 1, Mode: "automatic", EventKind: contract.PRMerged}, true)
	var failure *github.Failure
	if !errors.As(err, &failure) || failure.Code != "METHOD_UNAVAILABLE" {
		t.Fatal("native source accepted a managed-only rule", err)
	}
	b, err := s.GitHubTaskBinding(ctx, cfg)
	if err != nil || b.State != "unbound" {
		t.Fatal("unsupported merge rule changed binding", b, err)
	}
}

func TestGitHubPRMergeNeedsCurrentRuleAndContinuesOriginalTaskOnce(t *testing.T) {
	pkg := githubVersionPackage(t, "1.0.4")
	for _, scenario := range []string{"observe", "automatic", "already merged", "closed without merge", "revoked during scan", "foreign URL"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			s, runs, actor, _, cfg, ref := continuationFixture(t, "once")
			installRuntimePackage(t, s, runs, "github-pr-followup", githubOwnerPolicy("1.0.4"), pkg)
			var mergedAt atomic.Int64
			var closed, stop, foreign atomic.Bool
			peer := githubServicePeer(t, s, cfg, func(w http.ResponseWriter, req *http.Request) {
				switch {
				case req.URL.Path == "/user":
					fmt.Fprint(w, `{"id":1,"login":"owner"}`)
				case req.URL.Path == "/repos/owner/repo/pulls/7":
					if stop.Load() {
						b, err := s.GitHubTaskBinding(ctx, cfg)
						if err == nil {
							err = s.BindGitHubTask(ctx, cfg, github.BindingRequest{Version: b.Version}, false)
						}
						if err != nil {
							t.Error(err)
						}
					}
					var stamp *time.Time
					if v := mergedAt.Load(); v != 0 {
						utc := time.Unix(v, 0).UTC()
						stamp = &utc
					}
					state, source := "open", "https://github.com/owner/repo/pull/7"
					if stamp != nil || closed.Load() {
						state = "closed"
					}
					if foreign.Load() {
						source = "https://github.com/owner/repo/pull/8"
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"id": 809, "number": 7, "state": state, "merged": stamp != nil,
						"merged_at": stamp, "html_url": source,
						"head": map[string]string{"sha": strings.Repeat("a", 40)},
						"base": map[string]any{"repo": map[string]any{"id": 99, "full_name": "owner/repo"}},
					})
				case req.URL.Path == "/repos/owner/repo/pulls/7/comments" || req.URL.Path == "/repos/owner/repo/pulls/7/reviews":
					fmt.Fprint(w, "[]")
				case strings.HasSuffix(req.URL.Path, "/check-runs"):
					fmt.Fprint(w, `{"check_runs":[]}`)
				default:
					t.Error("unexpected source path", req.URL.Path)
					http.NotFound(w, req)
				}
			})
			poll := func() {
				t.Helper()
				if err := peer.Poll(ctx); err != nil {
					t.Fatal(err)
				}
			}
			bind := func(mode string) {
				t.Helper()
				b, err := s.GitHubTaskBinding(ctx, cfg)
				if err != nil {
					t.Fatal(err)
				}
				q := github.BindingRequest{TaskRef: ref, TaskEpoch: 1, Version: b.Version, Mode: mode, EventKind: contract.PRMerged}
				if err := s.BindGitHubTask(ctx, cfg, q, true); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "already merged" {
				mergedAt.Store(time.Now().Add(-time.Hour).Unix())
			}
			poll()
			mode := "automatic"
			if scenario == "observe" {
				mode = "observe"
			}
			bind(mode)
			switch scenario {
			case "closed without merge":
				closed.Store(true)
			case "already merged":
			default:
				mergedAt.Store(time.Now().Add(time.Second).Unix())
			}
			switch scenario {
			case "revoked during scan":
				stop.Store(true)
				if err := peer.Poll(ctx); !errors.Is(err, github.ErrStopped) {
					t.Fatal("revoked poll", err)
				}
				stop.Store(false)
			case "foreign URL":
				foreign.Store(true)
				var failure *github.Failure
				if err := peer.Poll(ctx); !errors.As(err, &failure) || failure.Code != "INVALID_RESPONSE" {
					t.Fatal("foreign URL", err)
				}
			default:
				poll()
				poll()
			}
			decisions, err := s.GitHubRuleDecisions(ctx, cfg, 0)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "observe" || scenario == "automatic" {
				if len(decisions) != 1 || decisions[0].Kind != contract.PRMerged || !decisions[0].Matched || decisions[0].TaskRef != ref || decisions[0].Mode != mode {
					t.Fatal("expected one decision for the bound task", decisions)
				}
				if scenario == "automatic" {
					mustDrain(t, actor)
				}
				page, err := runs.ReadGitHubLinkedEvidence(ctx, evidence.Request{Ref: fmt.Sprintf("github:%d", decisions[0].Sequence)}, &cfg)
				if err != nil || page.SourceURL != "https://github.com/owner/repo/pull/7" || !strings.Contains(page.Text, "merged") {
					t.Fatal("wrong merge evidence", page, err)
				}
			} else if len(decisions) != 0 {
				t.Fatal("accepted out-of-scope or stale merge", decisions)
			}
			if scenario == "observe" {
				mustDrain(t, actor)
				if scalar(t, s, "SELECT count(*) FROM github_task_followup") != 0 {
					t.Fatal("observe mode started work")
				}
				bind("automatic")
				poll()
			}
			mustDrain(t, actor)
			want := 0
			if scenario == "automatic" {
				want = 1
			}
			if scalar(t, s, "SELECT count(*) FROM task") != 1 || scalar(t, s, "SELECT count(*) FROM task_instruction") != want ||
				scalar(t, s, "SELECT count(*) FROM github_task_followup WHERE state='continued'") != want {
				t.Fatal("wrong continuation for the original task")
			}
		})
	}
}
