package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/artifact"
	"github.com/z-chenhao/assistant/internal/interaction"
	"github.com/z-chenhao/assistant/internal/plugin/artifactworkbench/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
)

func revisionTask(t *testing.T, s *Store, id, ref string) artifact.TaskRevisionTarget {
	t.Helper()
	now := time.Now().UnixMicro()
	if _, err := s.db.Exec(`INSERT INTO task(task_id,task_ref,agent_id,conversation_id,title,anchor_task,anchor_artifact_refs,status,task_epoch,created_at,updated_at,version)
 SELECT ?,?,agent_id,agent_id,'Revision fixture','Read the report',json_array(?),'active',1,?,?,1 FROM agent_config WHERE singleton=1`, id, "task:"+id, ref, now, now); err != nil {
		t.Fatal(err)
	}
	return artifact.TaskRevisionTarget{TaskRef: "task:" + id, Ref: ref}
}

func revisionDraft(t *testing.T, s *Store, target artifact.TaskRevisionTarget, text string) artifact.TaskRevisionSave {
	t.Helper()
	v, err := s.ViewTaskArtifactRevision(context.Background(), target)
	if err != nil || v.Guard == nil {
		t.Fatalf("edit unavailable: %+v %v", v, err)
	}
	return artifact.TaskRevisionSave{Target: target, Guard: *v.Guard, Text: text}
}

func TestArtifactRevisionConcurrentRetriesAreAtomic(t *testing.T) {
	ctx := context.Background()
	s, _, _ := artifactOwnerFixture(t)
	if _, err := s.BindChannel(ctx, "web", interaction.WebSubject, interaction.WebDestination, true, 0); err != nil {
		t.Fatal(err)
	}
	original := createOwnerArtifact(t, s, "report.md", "text/markdown", []byte("original\r\n"))
	target := revisionTask(t, s, "report", original)
	one := revisionDraft(t, s, target, "first draft")
	two := one
	two.Text = "second draft"
	results := make(chan struct {
		request artifact.TaskRevisionSave
		receipt artifact.TaskRevisionReceipt
		err     error
	}, 3)
	start := make(chan struct{})
	var staged sync.WaitGroup
	staged.Add(3)
	s.MainBoundary = func(point string) {
		if point == "before_artifact_revision_commit" {
			staged.Done()
			<-start
		}
	}
	for _, request := range []artifact.TaskRevisionSave{one, one, two} {
		go func() {
			receipt, err := s.SaveTaskArtifactRevision(ctx, request)
			results <- struct {
				request artifact.TaskRevisionSave
				receipt artifact.TaskRevisionReceipt
				err     error
			}{request, receipt, err}
		}()
	}
	go func() {
		staged.Wait()
		close(start)
	}()
	var winner artifact.TaskRevisionSave
	var ref string
	var accepted, reused, conflicts int
	for range 3 {
		select {
		case result := <-results:
			switch {
			case errors.Is(result.err, artifact.ErrConflict):
				conflicts++
			case result.err != nil:
				t.Fatal(result.err)
			case result.receipt.Reused:
				reused++
				if ref != "" && ref != result.receipt.Ref {
					t.Fatal("retry changed the revision ref", result.receipt)
				}
				ref = result.receipt.Ref
			default:
				accepted++
				winner = result.request
				if ref != "" && ref != result.receipt.Ref {
					t.Fatal("receipt does not match retry", result.receipt)
				}
				ref = result.receipt.Ref
			}
		case <-time.After(20 * time.Second):
			t.Fatal("timed out staging concurrent revisions")
		}
	}
	s.MainBoundary = nil
	if accepted != 1 || reused+conflicts != 2 || conflicts < 1 || scalar(t, s, `SELECT count(*) FROM artifact_revision`) != 1 || scalar(t, s, `SELECT count(*) FROM artifact`) != 2 {
		t.Fatal("concurrent saves did not converge", accepted, reused, conflicts)
	}
	owner := artifactOwner(t, s)
	for candidate, want := range map[string]string{ref: winner.Text, original: "original\r\n"} {
		r, err := s.Artifacts().Open(ctx, owner, candidate)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil || string(got) != want {
			t.Fatalf("wrong bytes for %s: %q %v", candidate, got, err)
		}
	}
	retry, err := s.SaveTaskArtifactRevision(ctx, winner)
	if err != nil || !retry.Reused || retry.Ref != ref {
		t.Fatal("the exact accepted submission was not idempotent", retry, err)
	}
	foreign := revisionTask(t, s, "other", original)
	foreign.Ref = ref
	if _, err := s.ViewTaskArtifactRevision(ctx, foreign); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatal("revision became visible as another Task's revision", err)
	}
	secondTarget := target
	secondTarget.Ref = ref
	three, err := s.SaveTaskArtifactRevision(ctx, revisionDraft(t, s, secondTarget, "third"))
	if err != nil || three.Ref == ref {
		t.Fatal(three, err)
	}
	retry, err = s.SaveTaskArtifactRevision(ctx, winner)
	if err != nil || !retry.Reused || retry.Ref != ref {
		t.Fatal("retry lost its exact receipt after a newer save", retry, err)
	}
	thirdTarget := target
	thirdTarget.Ref = three.Ref
	third, err := s.ViewTaskArtifactRevision(ctx, thirdTarget)
	if err != nil || third.Number != 3 || third.Source != original || third.Parent != ref || third.Head != three.Ref || third.Text != "third" {
		t.Fatal("latest revision lost its ancestry", third, err)
	}
	if scalar(t, s, `SELECT count(*) FROM artifact a JOIN artifact_revision r ON r.revision_ref=a.artifact_ref WHERE a.task_id=r.task_id AND a.visibility='agent'`) != 2 {
		t.Fatal("revision widened the source's grant")
	}
}

func TestArtifactRevisionLateRevocationAndPolicyVersions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, runs, host := artifactOwnerFixture(t)
	owner := artifactOwner(t, s)
	binding, err := s.BindChannel(ctx, "web", interaction.WebSubject, interaction.WebDestination, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	ref := createOwnerArtifact(t, s, "report.md", "text/markdown", []byte("# source"))
	target := revisionTask(t, s, "policy-versions", ref)
	for _, cause := range []string{"forget", "stop", "channel"} {
		t.Run(cause, func(t *testing.T) {
			form := revisionDraft(t, s, target, "pending draft")
			s.MainBoundary = func(point string) {
				if point != "before_artifact_revision_commit" {
					return
				}
				switch cause {
				case "forget":
					err = s.Transaction(ctx, func(tx *sql.Tx) error { return runs.revokeMemory(ctx, tx, owner.AgentID) })
				case "stop":
					err = host.Store.Stop(ctx, true)
				case "channel":
					binding, err = s.BindChannel(ctx, "web", interaction.WebSubject, interaction.WebDestination, false, binding.Version)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			defer func() { s.MainBoundary = nil }()
			_, saveErr := s.SaveTaskArtifactRevision(ctx, form)
			want := artifact.ErrNotFound
			if cause == "stop" {
				want = artifact.ErrUnavailable
			}
			if !errors.Is(saveErr, want) || scalar(t, s, `SELECT count(*) FROM artifact_revision`) != 0 || scalar(t, s, `SELECT count(*) FROM artifact`) != 1 {
				t.Fatal("staged draft committed after revocation", cause, saveErr)
			}
			switch cause {
			case "stop":
				err = host.Store.Stop(ctx, false)
			case "channel":
				binding, err = s.BindChannel(ctx, "web", interaction.WebSubject, interaction.WebDestination, true, binding.Version)
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
	form := revisionDraft(t, s, target, "retained")
	old, err := host.Store.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.SaveTaskArtifactRevision(ctx, form)
	if err != nil {
		t.Fatal(err)
	}
	newTarget := target
	newTarget.Ref = first.Ref
	policy := artifactOwnerPolicy("revision-txt-only")
	for i := range policy.Cases {
		c := &policy.Cases[i]
		var input contract.RevisionRequest
		if c.Contract == contract.Revision && json.Unmarshal(c.Input, &input) == nil && input.MediaType == "text/markdown; charset=UTF-8" {
			c.Expected = json.RawMessage(`{"decision":"unsupported"}`)
		}
	}
	replacement := artifactChangedPackage(t, "1.0.4")
	upgraded := activateArtifactPolicyPackage(t, host, replacement, policy)
	assertPreview := func(canEdit bool) {
		t.Helper()
		view, err := s.ViewTaskArtifactRevision(ctx, newTarget)
		if err != nil || view.Text != "retained" || view.Source != ref || (view.Guard != nil) != canEdit {
			t.Fatal("retained version was recast or ignored active policy", view, err)
		}
	}
	assertPreview(false)
	acceptArtifactOwnerGraph(t, host, old.Revision, artifactOwnerPolicy("revision-rollback"))
	assertPreview(true)
	again := revisionDraft(t, s, newTarget, "will not replace retained")
	if _, err := host.Store.Deactivate(ctx, "revision-disable", old.Revision); err != nil {
		t.Fatal(err)
	}
	assertPreview(false)
	if _, err := s.SaveTaskArtifactRevision(ctx, again); !errors.Is(err, artifact.ErrUnavailable) {
		t.Fatal(fmt.Errorf("disabled revision producer must not fall back: %w", err))
	}
	if _, err := host.ServiceInstance(ctx, upgraded, contract.Revision); err != nil && !errors.Is(err, rsi.ErrRevoked) {
		t.Fatal("independently selected revision service missing", err)
	}
}
