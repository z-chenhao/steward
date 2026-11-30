package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/conversation"
	"github.com/z-chenhao/assistant/internal/interaction"
	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/skill"
	"github.com/z-chenhao/assistant/internal/task"
	"github.com/z-chenhao/assistant/internal/tool"
	"github.com/z-chenhao/assistant/internal/tool/codemode"
)

func TestExperienceApprovedRepeatedSuccessUsesIndependentEvidence(t *testing.T) {
	ctx := context.Background()
	s, r, a, run := outcomeRuntime(t)
	config := skill.Config{Root: t.TempDir(), Scope: "agent"}
	learner := func(name, ref string) string {
		return "/learn-success " + name + "\n" + ref + "\nReview a repeatable change.\nRead the independent review.\nRun the pinned validation."
	}
	first, _ := run("test-first", experienceTestCommand, "", 0)
	generic, _ := run("test-generic", "printf success", "", 0)
	if _, err := a.Submit(ctx, "generic-success", strings.ReplaceAll(learner("verified-method", generic), "\n", "\r\n")); !errors.Is(err, agent.ErrConflict) {
		t.Fatal("generic success was accepted as a test", err)
	}
	second, _ := run("test-second", experienceTestCommand, "", 0)
	items := outcomeCandidates(t, r, config)
	if len(items) != 0 {
		t.Fatal("unconsented successful tests became experience", items)
	}
	if _, err := s.BindChannel(ctx, "web", interaction.WebSubject, interaction.WebDestination, true, 0); err != nil {
		t.Fatal(err)
	}
	// Browser FormData sends CRLF while the CLI can send LF or a mixture.
	webText := strings.ReplaceAll(learner("verified-method", first), "\n", "\r\n")
	event := interaction.InboundEvent{
		Channel: "web", Subject: interaction.WebSubject, Destination: interaction.WebDestination,
		EventID: "learn-first", SourceID: "learn-first", Content: conversation.Text(webText),
	}
	one, err := r.AcceptInbound(ctx, event)
	if err != nil {
		t.Fatal("Web CRLF consent was not accepted", err)
	}
	retry, err := r.AcceptInbound(ctx, event)
	if err != nil {
		t.Fatal(err)
	}
	mustSubmit(t, a, "learn-same-proof", learner("verified-method", first))
	drift := strings.Replace(learner("verified-method", second), "pinned validation", "other validation", 1)
	mustSubmit(t, a, "different-method", drift)
	if one.MessageID != retry.MessageID || len(outcomeCandidates(t, r, config)) != 0 {
		t.Fatal("retry, duplicate proof or different method counted independently")
	}
	cliText := strings.Replace(learner("verified-method", second), "\nRead ", "\r\nRead ", 1)
	two := mustSubmit(t, a, "learn-second", cliText)
	mustDrain(t, a)
	for id, original := range map[string]string{one.MessageID: webText, two.MessageID: cliText} {
		accepted, err := r.history.Get(ctx, idAgent(t, s), id)
		if err != nil || !reflect.DeepEqual(accepted.Content, conversation.Text(original)) {
			t.Fatal("Conversation did not retain the original consent bytes", accepted, err)
		}
	}
	items = outcomeCandidates(t, r, config)
	if len(items) != 1 {
		t.Fatal("two authorized independent successes did not create a candidate", items)
	}
	q := skill.ReviewRequest{Operation: "view", CandidateRef: items[0]["candidate_ref"].(string), Version: 1}
	view, err := r.ReviewExperience(ctx, config, q)
	if err != nil || !reflect.DeepEqual(view["source_refs"], []string{"conversation:" + one.MessageID, first, "conversation:" + two.MessageID, second}) ||
		view["status"] != "candidate" || strings.Contains(view["procedure"].(string), "PRIVATE_COMMAND_OUTPUT") {
		t.Fatal("original evidence or private output boundary changed", view, err)
	}
	q.Operation = "promote"
	if _, err = r.ReviewExperience(ctx, config, q); !errors.Is(err, agent.ErrConflict) {
		t.Fatal("automatic candidate published without Reviewer verification", err)
	}
	q.Operation, q.VerificationRef = "verify", first
	if _, err = r.ReviewExperience(ctx, config, q); !errors.Is(err, agent.ErrConflict) {
		t.Fatal("original success served as its own independent verification", err)
	}
	q.VerificationRef, _ = run("unrelated-after-candidate", experienceTestCommand, "", 0)
	if _, err = r.ReviewExperience(ctx, config, q); !errors.Is(err, agent.ErrConflict) {
		t.Fatal("unrelated later Task verified the candidate method", err)
	}
	// Retain a receipt accepted before the authority fix. It must not count
	// toward the result of the first candidate-bound independent test.
	if _, err = s.db.Exec(`INSERT INTO skill_verification
 SELECT c.candidate_id,i.invocation_id,i.run_id,c.method_hash,i.result_ready_at FROM skill_candidate c CROSS JOIN tool_invocation i
 WHERE c.candidate_id=? AND i.invocation_id=?`, strings.TrimPrefix(q.CandidateRef, "experience:"), strings.TrimPrefix(q.VerificationRef, "invocation:")); err != nil {
		t.Fatal(err)
	}
	for i, key := range []string{"verify-one", "verify-two"} {
		sealedShell := i == 1
		if sealedShell {
			defs := []tool.Definition{codemode.Definition()}
			for _, spec := range a.Registry.Describe() {
				def, _ := a.Registry.Resolve(spec.Name)
				if spec.Name == "builtin__bash" {
					def.Spec.CodeModeOnly = true
				}
				defs = append(defs, def)
			}
			reg, err := tool.NewRegistry(defs)
			if err != nil {
				t.Fatal(err)
			}
			a.Registry, r.registry = reg, reg
			r.ConfigureJavaScript(realCodeRuntime(t))
		}
		start := skill.ReviewRequest{Operation: "start_verification", CandidateRef: q.CandidateRef, Version: q.Version, RequestKey: key}
		queued, err := r.ReviewExperience(ctx, config, start)
		if err != nil {
			t.Fatal(err)
		}
		taskRef := queued["task_ref"].(string)
		replay, err := r.ReviewExperience(ctx, config, start)
		if err != nil || replay["task_ref"] != taskRef {
			t.Fatal("verification request retry changed the Task", replay, err)
		}
		mustDrain(t, a)
		if scalar(t, s, `SELECT count(*) FROM tool_invocation i JOIN run r USING(run_id) JOIN task t USING(task_id)
 WHERE t.task_ref=? AND i.tool_name='builtin__bash' AND i.status='waiting' AND i.attempt_count=0
 AND (i.parent_invocation_id IS NOT NULL)=? AND json_extract(i.arguments_json,'$.command')=?`, taskRef, sealedShell, experienceTestCommand) != 1 {
			t.Fatalf("prebound verification did not reach exact approval (shell sealed=%v)", sealedShell)
		}
		approveOutcome(t, s, r)
		mustDrain(t, a)
		var id, request string
		if err = s.db.QueryRow(`SELECT i.invocation_id,g.request_json FROM tool_invocation i
 JOIN model_generation g ON g.generation_id=i.provider_exchange_id JOIN run r ON r.run_id=i.run_id JOIN task t USING(task_id)
 WHERE t.task_ref=? AND i.tool_name='builtin__bash' AND i.status='succeeded'`, taskRef).Scan(&id, &request); err != nil {
			t.Fatal(err)
		}
		var frozen llm.GenerationRequest
		if err = json.Unmarshal([]byte(request), &frozen); err != nil {
			t.Fatal(err)
		}
		if sealedShell && slices.ContainsFunc(frozen.Tools, func(spec llm.ToolSpec) bool { return spec.Name == "builtin__bash" }) {
			t.Fatal("sealed verification Worker was offered direct bash")
		}
		var brief string
		for _, message := range frozen.Messages {
			if message.Source != nil && message.Source.Kind == "task" {
				brief = message.Text
				break
			}
		}
		if !strings.HasSuffix(brief, "\n\n"+view["procedure"].(string)) {
			t.Fatal("verification Worker did not receive the frozen candidate method")
		}
		assess := strings.Index(brief, "Determine from the method and available evidence whether a change is needed.")
		approve := strings.Index(brief, "Request normal Bash approval for the exact test command `"+experienceTestCommand+"`")
		if assess < 0 || approve <= assess || !strings.Contains(brief[assess:approve], "leave the files as they are") {
			t.Fatal("verification Worker must assess whether the method needs an edit before requesting exact approval")
		}
		q.VerificationRef = "invocation:" + id
		result, err := r.ReviewExperience(ctx, config, q)
		want := []string{"candidate", "verified"}[i]
		if err != nil || result["status"] != want {
			t.Fatal("Reviewer did not keep independent proof threshold", result, err)
		}
		q.Version++
		if _, err = r.ReviewExperience(ctx, config, q); !errors.Is(err, agent.ErrConflict) {
			t.Fatal("duplicate verification advanced a candidate", err)
		}
	}
	q.Operation, q.VerificationRef = "promote", ""
	if _, err = r.ReviewExperience(ctx, config, q); err != nil {
		t.Fatal(err)
	}
	q.Operation, q.Version = "retire", 4
	if _, err = r.ReviewExperience(ctx, config, q); err != nil {
		t.Fatal(err)
	}
	mustSubmit(t, a, "learn-after-retire", learner("verified-method", second))
	items = outcomeCandidates(t, r, config)
	if len(items) != 1 || items[0]["status"] != "retired" {
		t.Fatal("a later trigger resurrected retired experience", items)
	}
	owner := idAgent(t, s)
	if err = r.write(ctx, func(tx *sql.Tx) error { return r.revokeMemory(ctx, tx, owner) }); err != nil {
		t.Fatal(err)
	}
	if len(outcomeCandidates(t, r, config)) != 0 {
		t.Fatal("Forget left a private outcome source visible")
	}
	if _, err = a.Submit(ctx, "learn-before-forget", learner("stale-method", first)); !errors.Is(err, agent.ErrConflict) {
		t.Fatal("pre-Forget proof was reauthorized", err)
	}
}

func TestExperienceApprovedRecoveryRequiresExactFailedPredecessor(t *testing.T) {
	for _, tc := range []struct{ name, command string }{{"Go", experienceTestCommand}, {"Node", experienceNodeCommand}} {
		t.Run(tc.name, func(t *testing.T) { testExperienceApprovedRecovery(t, tc.command) })
	}
}

func testExperienceApprovedRecovery(t *testing.T, command string) {
	ctx := context.Background()
	s, r, a, run := outcomeRuntime(t)
	config := skill.Config{Root: t.TempDir(), Scope: "agent"}
	failed, taskRef := run("test-failed", command, "", 1)
	other, _ := run("test-unrelated", command, "", 0)
	note := func(a, b string) string {
		return "/learn-recovery recovered-method\r\n" + a + "\r\n" + b + "\r\nRecover a failed test.\nInspect the failing assertion.\r\nRepair it and rerun the test."
	}
	for key, text := range map[string]string{"cross-task": note(failed, other), "no-failure": note(other, other)} {
		if _, err := a.Submit(ctx, key, text); !errors.Is(err, agent.ErrConflict) {
			t.Fatal(key, err)
		}
	}
	passed, _ := run("test-recovered", command, taskRef, 0)
	original := mustSubmit(t, a, "learn-recovery", note(failed, passed))
	mustDrain(t, a)
	items := outcomeCandidates(t, r, config)
	if len(items) != 1 {
		t.Fatal("authorized same-Task recovery did not trigger Reviewer", items)
	}
	q := skill.ReviewRequest{Operation: "view", CandidateRef: items[0]["candidate_ref"].(string), Version: 1}
	view, err := r.ReviewExperience(ctx, config, q)
	if err != nil || view["reason"] != "recovered_failure" || !reflect.DeepEqual(view["source_refs"], []string{"conversation:" + original.MessageID, failed, passed}) {
		t.Fatal("exact failed and recovered results missing", view, err)
	}
	mustSubmit(t, a, "learn-current-forget", strings.Replace(note(failed, passed), "recovered-method", "forgotten-method", 1))
	items = outcomeCandidates(t, r, config)
	var currentRef string
	for _, item := range items {
		if item["name"] == "forgotten-method" {
			currentRef = item["candidate_ref"].(string)
		}
	}
	if currentRef == "" {
		t.Fatal("fresh recovery candidate missing")
	}
	mustDrain(t, a)
	q.Operation = "reject"
	if _, err = r.ReviewExperience(ctx, config, q); err != nil {
		t.Fatal(err)
	}
	mustSubmit(t, a, "learn-rejected-recovery", note(failed, passed))
	mustDrain(t, a)
	items = outcomeCandidates(t, r, config)
	if len(items) != 2 || items[0]["status"] != "rejected" {
		t.Fatal("rejected recovery was resurrected", items)
	}
	run("test-later", command, taskRef, 0)
	if _, err := a.Submit(ctx, "stale-recovery", note(failed, passed)); !errors.Is(err, agent.ErrConflict) {
		t.Fatal("stale recovery remained learnable", err)
	}
	owner := idAgent(t, s)
	if err = r.write(ctx, func(tx *sql.Tx) error { return r.revokeMemory(ctx, tx, owner) }); err != nil {
		t.Fatal(err)
	}
	start := skill.ReviewRequest{Operation: "start_verification", CandidateRef: currentRef, Version: 1, RequestKey: "after-forget"}
	if _, err = r.ReviewExperience(ctx, config, start); !errors.Is(err, agent.ErrConflict) {
		t.Fatal("forgotten method could be queued for verification", err)
	}
}

func outcomeRuntime(t *testing.T) (*Store, *Runs, agent.Actor, func(key, command, taskRef string, exit int) (string, string)) {
	t.Helper()
	exit := 0
	bash := tool.Definition{
		Spec: tool.Spec{Name: "builtin__bash", Version: 1, Permission: "external_effect", Risk: "high", ReplayPolicy: "never", TimeoutMS: 10000, OutputBytes: 16384, Provider: "fixture", ConflictPolicy: "none", InputSchema: `{"type":"object","properties":{"command":{"type":"string"}},"required":["command"],"additionalProperties":false}`},
		Invoke: func(_ context.Context, req tool.Request) tool.Outcome {
			var args struct{ Command string }
			_ = json.Unmarshal([]byte(req.Arguments), &args)
			output := "PRIVATE_COMMAND_OUTPUT"
			if args.Command == experienceNodeCommand {
				output = fmt.Sprintf("TAP version 13\n1..1\n# tests 1\n# suites 0\n# pass %d\n# fail %d\n# cancelled 0\n# skipped 0\n# todo 0\n# duration_ms 62.107333\n", 1-exit, exit)
			}
			out, _ := json.Marshal(map[string]any{"exit_code": exit, "timed_out": false, "command": args.Command, "truncated": false, "output": output})
			return tool.Outcome{Result: tool.Result{Text: string(out)}}
		},
	}
	s, r, a, p := childFixture(t, bash)
	installExperiencePlugin(t, s, r)
	var command, taskRef string
	p.respond = func(req llm.GenerationRequest) (llm.GenerationResult, error) {
		last := req.Messages[len(req.Messages)-1]
		switch {
		case isRoot(req) && last.Role != "tool":
			args, _ := json.Marshal(map[string]string{"command": command})
			source := `return await tools.builtin__bash({command: "` + command + `"});`
			if strings.Contains(last.Text, source) &&
				slices.ContainsFunc(req.Tools, func(spec llm.ToolSpec) bool { return spec.Name == codemode.ToolName }) &&
				!slices.ContainsFunc(req.Tools, func(spec llm.ToolSpec) bool { return spec.Name == bash.Spec.Name }) {
				code, _ := json.Marshal(map[string]string{"source": source})
				return calls(codemode.ToolName, string(code)), nil
			}
			return calls(bash.Spec.Name, string(args)), nil
		case isRoot(req) && exit != 0:
			return llm.GenerationResult{}, llm.ModelNotFound
		case last.Role == "tool" || isFollowup(req) || strings.Contains(last.Text, "/learn-"):
			return llm.GenerationResult{Text: "Test outcome recorded"}, nil
		case taskRef != "":
			args, _ := json.Marshal(map[string]string{"operation": "append", "taskRef": taskRef, "instruction": "Retry after inspecting the failed test."})
			return calls(task.ManageName, string(args)), nil
		default:
			return calls(task.ManageName, `{"operation":"create","task":"Run the independently approved test."}`), nil
		}
	}
	return s, r, a, func(key, cmd, ref string, status int) (string, string) {
		t.Helper()
		command, taskRef, exit = cmd, ref, status
		prior := scalar(t, s, `SELECT count(*) FROM tool_invocation WHERE tool_name='builtin__bash'`)
		mustSubmit(t, a, key, "Execute this independent trial.")
		mustDrain(t, a)
		approveOutcome(t, s, r)
		mustDrain(t, a)
		if scalar(t, s, `SELECT count(*) FROM tool_invocation WHERE tool_name='builtin__bash' AND status='succeeded'`) != prior+1 {
			t.Fatal("approved test did not settle exactly once")
		}
		if err := s.db.QueryRow(`SELECT i.invocation_id,t.task_ref FROM tool_invocation i JOIN run r USING(run_id) JOIN task t USING(task_id)
 WHERE i.tool_name='builtin__bash' ORDER BY i.created_at DESC LIMIT 1`).Scan(&ref, &taskRef); err != nil {
			t.Fatal(err)
		}
		return "invocation:" + ref, taskRef
	}
}

func approveOutcome(t *testing.T, s *Store, r *Runs) {
	t.Helper()
	ctx := context.Background()
	approvals, err := r.Approvals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, approval := range approvals {
		if approval.Status == "pending" {
			if err = r.Decide(ctx, idAgent(t, s), approval.ID, approval.Hash, "approved"); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func outcomeCandidates(t *testing.T, r *Runs, config skill.Config) []map[string]any {
	t.Helper()
	v, err := r.ReviewExperience(context.Background(), config, skill.ReviewRequest{Operation: "list"})
	if err != nil {
		t.Fatal(err)
	}
	return v["candidates"].([]map[string]any)
}
