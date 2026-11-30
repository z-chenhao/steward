package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/skill"
	"github.com/z-chenhao/assistant/internal/task"
)

// Both the source list and invocation arguments are immutable. The test that
// established the candidate defines the command for every later review.
func experienceCandidateCommand(ctx context.Context, tx *sql.Tx, sources string) (experienceCommand, error) {
	var command experienceCommand
	err := tx.QueryRowContext(ctx, `SELECT coalesce(json_extract(i.arguments_json,'$.command'),'')
 FROM json_each(?) s JOIN tool_invocation i ON s.value='invocation:'||i.invocation_id
 WHERE i.tool_name='builtin__bash' ORDER BY s.key LIMIT 1`, sources).Scan(&command)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !command.valid() {
		return "", agent.ErrConflict
	}
	return command, err
}

func (r *Runs) startExperienceVerification(ctx context.Context, tx *sql.Tx, owner, id, hash string, version int64, q skill.ReviewRequest, command experienceCommand) (map[string]any, error) {
	var taskRef string
	var savedVersion int64
	err := tx.QueryRowContext(ctx, `SELECT t.task_ref,b.review_version FROM experience_verification_task b JOIN task t USING(task_id)
 WHERE b.candidate_id=? AND b.request_key=?`, id, q.RequestKey).Scan(&taskRef, &savedVersion)
	if errors.Is(err, sql.ErrNoRows) {
		if q.Version != version {
			return nil, agent.ErrConflict
		}
		if r.registry == nil {
			return nil, agent.ErrSetup
		}
		change := taskChange{
			agentID: owner, conversationID: owner, at: time.Now().UnixMicro(), artifactsJSON: "[]",
			request: task.ManageRequest{
				Title: "Verify experience method",
				Task: "Independently verify the candidate method below in the workspace already assigned to this Task.\n" +
					"1. Read applicable project instructions and any files named by the method. In Code Mode, use `builtin__codemode_execute` with source `return await tools.builtin__read({path: \"AGENTS.md\"});` for the root instructions. " +
					"Use `builtin__read` directly only if it is exposed. Determine from the method and available evidence whether a change is needed. If the method calls for review and testing of existing behavior, leave the files as they are.\n" +
					"2. Request normal Bash approval for the exact test command `" + string(command) + "`. In Code Mode, use `builtin__codemode_execute` with source `return await tools.builtin__bash({command: \"" +
					string(command) + "\"});`. Use `builtin__bash` directly only if it is exposed. If the method names no test files, use the test result to guide any further review. " +
					"Skip exploratory shell commands and tool probes. Report the actual test result and any limits on your review.\n\nCandidate method:",
			},
		}
		if err = r.insertTask(ctx, tx, &change); err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO experience_verification_task(task_id,candidate_id,method_hash,request_key,review_version)
 VALUES(?,?,?,?,?)`, change.id, id, hash, q.RequestKey, version); err != nil {
			return nil, err
		}
		if err = r.createRoot(ctx, tx, change.id); err != nil {
			return nil, err
		}
		taskRef, savedVersion = change.reference, version
	} else if err != nil {
		return nil, err
	}
	if savedVersion != q.Version {
		return nil, agent.ErrConflict
	}
	return map[string]any{"candidate_ref": q.CandidateRef, "version": savedVersion, "task_ref": taskRef}, nil
}

func countExperienceVerification(ctx context.Context, tx *sql.Tx, candidate, hash string, automatic bool) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT v.run_id) FROM skill_verification v
 WHERE v.candidate_id=? AND v.method_hash=? AND (?=0 OR EXISTS(
 SELECT 1 FROM run r JOIN experience_verification_task b USING(task_id)
 WHERE r.run_id=v.run_id AND r.worker_position='root' AND r.task_epoch=1 AND b.candidate_id=v.candidate_id AND b.method_hash=v.method_hash))`,
		candidate, hash, automatic).Scan(&count)
	return count, err
}
