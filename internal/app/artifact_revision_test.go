package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/z-chenhao/assistant/internal/artifact"
	"github.com/z-chenhao/assistant/internal/config"
	"github.com/z-chenhao/assistant/internal/conversation"
	"github.com/z-chenhao/assistant/internal/interaction/web"
	"github.com/z-chenhao/assistant/internal/llm/memory"
	presentation "github.com/z-chenhao/assistant/internal/plugin/webworkbench/contract"
	"github.com/z-chenhao/assistant/internal/rsi/builtin"
)

func TestArtifactRevisionActualTaskBrowser(t *testing.T) {
	if os.Getenv("STEWARD_TEST_APP_BROWSER") != "1" {
		t.Skip("run by browser gate")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	root := t.TempDir()
	cfg, err := config.Load("", func(k string) (string, bool) { return root, k == "STEWARD_DATA_ROOT" })
	if err != nil {
		t.Fatal(err)
	}
	secretStore := memory.New()
	a, err := OpenRuntimeWithSecrets(ctx, cfg, secretStore)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { a.Close() }()
	carrier := filepath.Join(t.TempDir(), "steward")
	buildTestBinary(t, "../../cmd/steward", carrier)
	h := a.Plugins()
	h.Catalog.Launcher = carrier
	a.store.ConfigureArtifactHost(h.Catalog)
	if err := builtin.EnsureDefault(ctx, h, builtin.Directories{DOCX: defaultFeaturePackage(t, "docx-reader", nil), Artifact: defaultFeaturePackage(t, "artifact-workbench", nil), WebWorkbench: defaultFeaturePackage(t, "web-workbench", nil)}); err != nil {
		t.Fatal(err)
	}
	binding, err := a.BindChannel(ctx, "web", web.Subject, web.Destination, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	const original = "\n# Original 报告\r\n\r\n<script>literal text</script>\r\n"
	sources := []struct{ id, media, name string }{
		{"markdown-light-desktop", "text/markdown", "report.md"},
		{"markdown-dark-mobile", "text/markdown; charset=UTF-8", "report.md"},
		{"text-light-mobile", "text/plain", "report.txt"},
		{"text-dark-desktop", "text/plain; charset=utf-8", "report.txt"},
	}
	for _, source := range sources {
		d, err := a.SaveArtifact(ctx, artifact.Input{Name: source.name, MediaType: source.media}, strings.NewReader(original))
		if err != nil {
			t.Fatal(err)
		}
		seedArtifactTaskDelivery(t, a, source.id, d.Ref)
	}
	serve := func() *httptest.Server {
		return httptest.NewServer(&web.Server{Core: a, Tasks: a.store.TaskReader(), WebWorkbench: func(ctx context.Context, ref string) (presentation.Presentation, string, bool, error) {
			return a.readWebWorkbenchWithHost(ctx, h, ref)
		}})
	}
	srv := serve()
	defer srv.Close()
	evidence := os.Getenv("STEWARD_ARTIFACT_REVISION_EVIDENCE")
	if evidence == "" {
		evidence = t.TempDir()
	}
	evidence, err = filepath.Abs(evidence)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", "../../tests/system/artifact_revision_browser.mjs", srv.URL, evidence)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser journey: %v\n%s", err, out)
	} else {
		t.Logf("%s", out)
	}
	if _, err = a.BindChannel(ctx, "web", web.Subject, web.Destination, false, binding.Version); err != nil {
		t.Fatal(err)
	}
	cmd = exec.CommandContext(ctx, "node", "../../tests/system/artifact_revision_browser.mjs", srv.URL, evidence, "revoked")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser revocation: %v\n%s", err, out)
	} else {
		t.Logf("%s", out)
	}
	if _, err = a.BindChannel(ctx, "web", web.Subject, web.Destination, true, binding.Version+1); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = OpenRuntimeWithSecrets(ctx, cfg, secretStore)
	if err != nil {
		t.Fatal(err)
	}
	h = a.Plugins()
	h.Catalog.Launcher = carrier
	a.store.ConfigureArtifactHost(h.Catalog)
	cold := serve()
	defer cold.Close()
	cmd = exec.CommandContext(ctx, "node", "../../tests/system/artifact_revision_browser.mjs", cold.URL, evidence, "cold")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser cold reopen: %v\n%s", err, out)
	} else {
		t.Logf("%s", out)
	}
}

// Seed the historical accepted Main delivery, then exercise all revision
// actions against the real Task reader, isolated producers and Artifact store.
func seedArtifactTaskDelivery(t *testing.T, a *App, id, ref string) {
	t.Helper()
	ctx := context.Background()
	d, err := a.store.Diagnostics(ctx)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	body, err := json.Marshal(conversation.Message{MessageID: id + "-message", ConversationID: d.AgentID, Role: "assistant", Source: "agent", Content: append(conversation.Text("Here is the delivered report."), conversation.ContentPart{Type: "file", ArtifactRef: ref}), CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	now := at.UnixMicro()
	err = a.store.Transaction(ctx, func(tx *sql.Tx) error {
		for _, step := range []struct {
			query string
			args  []any
		}{
			{`INSERT INTO model_profile(profile_id,name,provider_kind,endpoint,wire_api,model_id,context_window,max_output_tokens,generation_defaults_json,compatibility_json,capabilities_json,status,created_at,updated_at,version)
 VALUES(?,'fixture','openai_compatible','http://127.0.0.1:1','openai_completions','fixture',1000,100,'{}','{}','{}','unverified',?,?,1)`, []any{id, now, now}},
			{`INSERT INTO model_snapshot(snapshot_id,profile_id,profile_version,provider_kind,wire_api,model_id,context_window,max_output_tokens,generation_defaults_json,compatibility_json,capabilities_json,created_at)
 SELECT profile_id,profile_id,1,provider_kind,wire_api,model_id,context_window,max_output_tokens,'{}','{}','{}',created_at FROM model_profile WHERE profile_id=?`, []any{id}},
			{`INSERT INTO capability_snapshot(snapshot_id,agent_config_version,role,tool_specs_hash,skill_set_hash,data_scope,can_spawn_agents,tools_json,created_at)
 VALUES(?,1,'main','fixture','fixture','local',0,'[]',?)`, []any{id, now}},
			{`INSERT INTO task(task_id,task_ref,agent_id,conversation_id,title,anchor_task,anchor_artifact_refs,status,task_epoch,created_at,updated_at,version)
 VALUES(?,?,?,?,'Revision fixture','Review the delivered report','[]','active',1,?,?,1)`, []any{id, "task:" + id, d.AgentID, d.AgentID, now, now}},
			{`INSERT INTO run(run_id,agent_id,conversation_id,task_id,kind,worker_position,status,task_epoch,capability_snapshot_id,model_snapshot_id,checkpoint_json,history_boundary,created_at,updated_at,version)
 VALUES(?,?,?,?,'worker','root','queued',1,?,?,'{}',0,?,?,1)`, []any{id + "-root", d.AgentID, d.AgentID, id, id, id, now, now}},
			{`INSERT INTO run(run_id,agent_id,conversation_id,kind,status,capability_snapshot_id,model_snapshot_id,checkpoint_json,history_boundary,created_at,updated_at,version)
 VALUES(?,?,?,'main','queued',?,?,'{}',0,?,?,1)`, []any{id + "-main", d.AgentID, d.AgentID, id, id, now, now}},
			{`UPDATE run SET status='running',version=2 WHERE run_id IN (?,?)`, []any{id + "-main", id + "-root"}},
			{`UPDATE run SET status='completed',version=3,ended_at=? WHERE run_id IN (?,?)`, []any{now, id + "-main", id + "-root"}},
			{`INSERT INTO task_update(event_id,task_id,root_run_id,task_epoch,kind,content,artifact_refs,occurred_at)
 VALUES(?,?,?,1,'completed','original report',json_array(?),?)`, []any{id + "-event", id, id + "-root", ref, now}},
			{`INSERT INTO main_inbox(event_id,request_id,agent_id,run_id,message_json,created_at)
 VALUES(?,?,?,?,'{}',?)`, []any{id + "-event", id, d.AgentID, id + "-main", now}},
			{`INSERT INTO conversation_intent(message_id,message_json) VALUES(?,?)`, []any{id + "-message", string(body)}},
			{`INSERT INTO model_generation(generation_id,run_id,step_index,request_json,request_hash,owner_token,status,created_at)
 VALUES(?,?,1,'{}','fixture','fixture','completed',?)`, []any{id + "-gen", id + "-main", now}},
			{`INSERT INTO main_reply(exchange_id,run_id,message_id,delivery_id) VALUES(?,?,?,?)`, []any{id + "-gen", id + "-main", id + "-message", id}},
		} {
			if _, err := tx.ExecContext(ctx, step.query, step.args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
