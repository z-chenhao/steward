package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/internal/artifact"
	"github.com/z-chenhao/assistant/internal/evidence"
	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/observer/github"
	"github.com/z-chenhao/assistant/internal/tool"
)

func TestGitHubLinkedEvidenceIsOwnerOnlyAndRechecksBinding(t *testing.T) {
	ctx := context.Background()
	s, r, a, _, cfg, taskRef := continuationFixture(t, "once")
	watchBatch(t, s, cfg, "")
	bindTask(t, s, cfg, taskRef)
	for _, key := range []string{"earlier-accepted", "later-accepted"} {
		watchBatch(t, s, cfg, key)
		mustDrain(t, a)
	}
	var sequence int64
	if err := s.db.QueryRow(`SELECT min(observation_sequence) FROM github_task_followup WHERE state='continued'`).Scan(&sequence); err != nil {
		t.Fatal(err)
	}
	githubRef := fmt.Sprintf("github:%d", sequence)
	q := evidence.Request{Ref: taskRef}
	page, err := r.ReadGitHubLinkedEvidence(ctx, q, &cfg)
	if err != nil || !hasEvidenceLink(page, githubRef) {
		t.Fatal("same-generation earlier evidence unavailable", err)
	}
	input := mustSubmit(t, a, "unrelated", "Read Task evidence")
	claim, err := r.Claim(ctx, input.RunID)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release(ctx, claim)
	mainPage, err := r.readEvidence(ctx, q, claim)
	if err != nil || hasEvidenceLink(mainPage, githubRef) {
		t.Fatal("Main Task links exposed local GitHub evidence", err)
	}
	binding, err := s.GitHubTaskBinding(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.MainBoundary = func(point string) {
		if point == "after_evidence_read" {
			s.MainBoundary = nil
			if err := s.BindGitHubTask(ctx, cfg, github.BindingRequest{Version: binding.Version}, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	page, err = r.ReadGitHubLinkedEvidence(ctx, q, &cfg)
	if err != nil || hasEvidenceLink(page, githubRef) || page.Kind != "task" {
		t.Fatal("late unbind leaked a link or hid the original Task", err)
	}
	if page, err := r.ReadGitHubLinkedEvidence(ctx, evidence.Request{Ref: githubRef}, &cfg); !errors.Is(err, artifact.ErrNotFound) || page.Ref != "" {
		t.Fatal("direct access survived unbinding", err)
	}
}

func TestGitHubMainEvidenceUsesFrozenVersionAndItsOwnTaskBinding(t *testing.T) {
	ctx := context.Background()
	s, r, a, p, cfg, taskRef := continuationFixture(t, "once")
	managed := evidence.Definition()
	other := cfg
	other.PullNumber++
	watches := []github.Config{cfg, other}
	if err := s.ConfigureGitHubWatches(ctx, watches); err != nil {
		t.Fatal(err)
	}
	mustSubmit(t, a, "other-pr-task", "Work on the other PR")
	mustDrain(t, a)
	var otherTask string
	if err := s.db.QueryRow(`SELECT task_ref FROM task WHERE task_ref!=?`, taskRef).Scan(&otherTask); err != nil {
		t.Fatal(err)
	}
	for i, watch := range watches {
		watchBatch(t, s, watch, "")
		ref := []string{taskRef, otherTask}[i]
		if err := s.BindGitHubTaskIn(ctx, watch, watches, github.BindingRequest{TaskRef: ref, TaskEpoch: 1}, true); err != nil {
			t.Fatal(err)
		}
		watchBatch(t, s, watch, "joined-earlier")
		if i == 0 {
			mustDrain(t, a)
		} else {
			// Only admit this PR observation. The fixture's default response
			// would try to append to the first Task.
			original := p.respond
			p.respond = func(req llm.GenerationRequest) (llm.GenerationResult, error) {
				if isGitHubFollowup(req) && !githubToolReturned(req) {
					args, _ := json.Marshal(map[string]string{"operation": "append", "taskRef": otherTask, "instruction": "Follow up within this Task."})
					return calls("builtin__task_manage", string(args)), nil
				}
				return original(req)
			}
			mustDrain(t, a)
			p.respond = original
		}
	}
	var otherSequence int64
	if err := s.db.QueryRow(`SELECT observation_sequence FROM github_task_followup WHERE scope=? AND state='continued'`, other.Scope()).Scan(&otherSequence); err != nil {
		t.Fatal(err)
	}
	setRegistry := func(def tool.Definition) {
		t.Helper()
		registry, err := tool.NewRegistry([]tool.Definition{def})
		if err != nil {
			t.Fatal(err)
		}
		r.registry, a.Registry = registry, registry
	}
	setRegistry(tool.Definition{Host: true, Spec: managed.PreviousSpecs[0]})
	watchBatch(t, s, cfg, "v1-assigned")
	if err := r.recoverGitHubFollowups(ctx); err != nil {
		t.Fatal(err)
	}
	setRegistry(managed)
	installEvidencePlugin(t, s, r)
	stage := 0
	p.respond = func(req llm.GenerationRequest) (llm.GenerationResult, error) {
		stage++
		last := req.Messages[len(req.Messages)-1]
		switch stage {
		case 1:
			if len(req.Tools) != 1 || req.Tools[0].InputSchema != evidence.Schema {
				return llm.GenerationResult{}, fmt.Errorf("historical request changed on restart: %v", req.Tools)
			}
			return calls(evidence.ToolName, fmt.Sprintf(`{"ref":%q}`, taskRef)), nil
		case 2:
			if !strings.Contains(last.Text, "exact repository PR") || strings.Contains(last.Text, "github:") {
				return llm.GenerationResult{}, fmt.Errorf("version 1 page gained GitHub links: %s", last.Text)
			}
			return llm.GenerationResult{Text: "Historical Task inspected"}, nil
		case 3:
			return calls(evidence.ToolName, fmt.Sprintf(`{"ref":%q}`, taskRef)), nil
		case 4:
			var page evidence.Page
			if err := json.Unmarshal([]byte(last.Text), &page); err != nil {
				return llm.GenerationResult{}, fmt.Errorf("invalid Task page %q: %w", last.Text, err)
			}
			for _, link := range page.Links {
				if link.Kind == "github" && link.Relation == "github_observation" {
					return calls(evidence.ToolName, fmt.Sprintf(`{"ref":%q}`, link.Ref)), nil
				}
			}
			return llm.GenerationResult{}, fmt.Errorf("bound Task lacks exact PR observation: %s", last.Text)
		case 5:
			var page evidence.Page
			if err := json.Unmarshal([]byte(last.Text), &page); err != nil || page.Text != "review feedback" ||
				len(page.Links) != 1 || page.Links[0].Relation != "associated_task" || tool.ObjectRef("task", page.Links[0].Ref) != taskRef {
				return llm.GenerationResult{}, fmt.Errorf("exact PR read missed original body or Task: %s (%v)", last.Text, err)
			}
			return calls(evidence.ToolName, fmt.Sprintf(`{"kind":"github","ref":%q}`, fmt.Sprint(otherSequence))), nil
		case 6:
			if !strings.Contains(last.Text, "NOT_FOUND") || strings.Contains(last.Text, "review feedback") {
				return llm.GenerationResult{}, fmt.Errorf("Main read a different Task PR: %s", last.Text)
			}
			return llm.GenerationResult{Text: "Bound PR inspected"}, nil
		}
		return llm.GenerationResult{}, fmt.Errorf("unexpected model stage %d", stage)
	}
	mustDrain(t, a)
	if stage != 2 {
		t.Fatal("historical Run did not resume", stage)
	}
	watchBatch(t, s, cfg, "v2-new-content")
	mustDrain(t, a)
	if stage != 6 {
		t.Fatal("Main never navigated the durable observations", stage)
	}
}
