package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/tool"
)

type experienceCommand string

const (
	experienceTestCommand = "go test -race ./..."
	experienceNodeCommand = "node --test --test-reporter=tap"
)

func (c experienceCommand) valid() bool {
	return c == experienceTestCommand || c == experienceNodeCommand
}

// Only select the recipe here. Revalidate the original approval, Run and
// complete result in the same transaction that accepts the consent.
func (r *Runs) ownerExperienceCommand(ctx context.Context, ref string) (experienceCommand, error) {
	var command experienceCommand
	err := r.host.db.QueryRowContext(ctx, `SELECT coalesce(json_extract(i.arguments_json,'$.command'),'')
 FROM tool_invocation i JOIN run r USING(run_id) WHERE i.invocation_id=? AND i.tool_name='builtin__bash'
 AND r.kind='worker' AND r.agent_id=(SELECT agent_id FROM agent_config WHERE singleton=1)
 AND r.conversation_id=r.agent_id`, strings.TrimPrefix(ref, "invocation:")).Scan(&command)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !command.valid() {
		return "", agent.ErrConflict
	}
	return command, err
}

func (c experienceCommand) outcome(raw string) (int, bool) {
	var value tool.Result
	var proof struct {
		ExitCode  *int              `json:"exit_code"`
		TimedOut  *bool             `json:"timed_out"`
		Command   experienceCommand `json:"command"`
		Truncated *bool             `json:"truncated"`
		Output    string            `json:"output"`
	}
	if json.Unmarshal([]byte(raw), &value) != nil || value.Error != nil ||
		json.Unmarshal([]byte(value.Text), &proof) != nil ||
		proof.ExitCode == nil || *proof.ExitCode < 0 || proof.TimedOut == nil || *proof.TimedOut ||
		proof.Truncated == nil || *proof.Truncated || proof.Command != c {
		return 0, false
	}
	if c == experienceNodeCommand && !validNodeTAP(proof.Output, *proof.ExitCode) {
		return 0, false
	}
	return *proof.ExitCode, true
}

var nodeTAPSummary = regexp.MustCompile(`(?m)^# tests ([0-9]+)\n# suites [0-9]+\n# pass ([0-9]+)\n# fail ([0-9]+)\n# cancelled 0\n# skipped 0\n# todo 0\n# duration_ms [0-9]+(?:\.[0-9]+)?\n?\z`)

func validNodeTAP(output string, exit int) bool {
	if !strings.HasPrefix(output, "TAP version 13\n") {
		return false
	}
	counts := nodeTAPSummary.FindStringSubmatch(output)
	if counts == nil {
		return false
	}
	tests, errTests := strconv.Atoi(counts[1])
	passed, errPassed := strconv.Atoi(counts[2])
	failed, errFailed := strconv.Atoi(counts[3])
	return errTests == nil && errPassed == nil && errFailed == nil && tests > 0 && failed == tests-passed &&
		(exit == 0 && failed == 0 || exit == 1 && failed > 0)
}

type experienceOutcome struct {
	task, run, root, resource        string
	epoch, currentEpoch, started, at int64
	exit                             int
}

// Recognize only a completed test effect with its actual, exact approval and
// original result. Third-party text, model claims and unknown effects supply
// no facts to the Reviewer or plugin.
func approvedExperienceOutcome(ctx context.Context, tx *sql.Tx, owner, ref string, command experienceCommand) (experienceOutcome, error) {
	var v experienceOutcome
	var raw string
	var completed bool
	err := tx.QueryRowContext(ctx, `SELECT r.task_id,r.run_id,root.run_id,
 coalesce(json_extract(spec.value,'$.resource_hash'),''),r.task_epoch,t.task_epoch,r.started_at,i.result_ready_at,i.result_json,
 r.status='completed' AND root.status='completed'
 FROM tool_invocation i JOIN run r USING(run_id)
 JOIN run root ON root.run_id=coalesce(r.root_run_id,r.run_id)
 JOIN task t ON t.task_id=r.task_id
 JOIN capability_snapshot c ON c.snapshot_id=r.capability_snapshot_id
 JOIN approval a USING(invocation_id)
 JOIN json_each(c.tools_json) spec ON json_extract(spec.value,'$.name')=i.tool_name
 LEFT JOIN memory_privacy p ON p.agent_id=r.agent_id
 WHERE i.invocation_id=? AND r.kind='worker' AND r.agent_id=? AND r.conversation_id=r.agent_id
 AND c.data_scope=r.agent_id AND t.agent_id=r.agent_id AND t.conversation_id=r.conversation_id
 AND t.status IN ('active','completed') AND t.explicit_end_epoch<t.task_epoch
 AND r.status IN ('completed','failed') AND root.status IN ('completed','failed') AND r.desired_state='running' AND root.desired_state='running'
 AND coalesce((SELECT epoch FROM run_memory_epoch WHERE run_id=r.run_id),0)=coalesce(p.epoch,0)
 AND t.created_at>coalesce(p.updated_at,0) AND r.started_at>coalesce(p.updated_at,0)
 AND i.tool_name='builtin__bash' AND i.status='succeeded' AND i.replay_policy='never' AND i.attempt_count=1 AND json_extract(i.arguments_json,'$.command')=?
 AND a.status='approved' AND a.scope=r.agent_id AND a.frozen_arguments_hash=i.request_hash AND a.decided_at<=i.result_ready_at
 AND NOT EXISTS(SELECT 1 FROM run x JOIN tool_invocation u USING(run_id)
 WHERE x.task_id=r.task_id AND x.task_epoch=r.task_epoch AND u.status='unknown')`,
		strings.TrimPrefix(ref, "invocation:"), owner, command).
		Scan(&v.task, &v.run, &v.root, &v.resource, &v.epoch, &v.currentEpoch, &v.started, &v.at, &raw, &completed)
	if errors.Is(err, sql.ErrNoRows) {
		return v, agent.ErrConflict
	}
	if err != nil {
		return v, err
	}
	exit, ok := command.outcome(raw)
	if !ok || exit == 0 && !completed {
		return v, agent.ErrConflict
	}
	v.exit = exit
	return v, nil
}

func (r *Runs) materializeOutcomeLearning(ctx context.Context, tx *sql.Tx, owner, messageID string, p *experienceLearning) error {
	latestRef := p.proofs[len(p.proofs)-1]
	latest, err := approvedExperienceOutcome(ctx, tx, owner, latestRef, p.command)
	if err != nil {
		return err
	}
	if latest.exit != 0 || latest.epoch != latest.currentEpoch {
		return agent.ErrConflict
	}
	q := p.request
	q.SourceRefs = []string{"conversation:" + messageID, latestRef}
	if q.Reason == "recovered_failure" {
		failed, err := approvedExperienceOutcome(ctx, tx, owner, p.proofs[0], p.command)
		if err != nil {
			return err
		}
		if failed.exit == 0 || failed.task != latest.task || failed.root == latest.root ||
			failed.resource != latest.resource || latest.epoch != failed.epoch+1 || failed.at >= latest.started {
			return agent.ErrConflict
		}
		q.SourceRefs = []string{"conversation:" + messageID, p.proofs[0], latestRef}
	} else {
		prior, err := independentOutcomeAuthorizations(ctx, tx, owner, messageID, p, latest)
		if err != nil {
			return err
		}
		if len(prior)+2 != 2*p.count {
			return nil
		}
		q.SourceRefs = append(prior, q.SourceRefs...)
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM skill_candidate WHERE agent_id=? AND name=?)`, owner, q.Name).Scan(&exists); err != nil || exists {
		return err
	}
	_, err = persistExperience(ctx, tx, owner, q, p.original, p.policy)
	return err
}

func independentOutcomeAuthorizations(ctx context.Context, tx *sql.Tx, owner, messageID string, p *experienceLearning, latest experienceOutcome) ([]string, error) {
	header := learnSuccess + p.request.Name + "\n"
	rows, err := tx.QueryContext(ctx, `WITH consent AS (
 SELECT ci.message_id,ci.sequence,`+experienceConsentTextSQL+` text
 FROM main_input i JOIN conversation_intent ci USING(message_id)
 WHERE i.agent_id=? AND ci.message_id!=? AND ci.sequence>coalesce((SELECT history_floor FROM memory_privacy WHERE agent_id=i.agent_id),0)
 AND ci.message_json->>'$.role'='user' AND ci.message_json->>'$.source' IN ('cli','web')
 AND json_array_length(ci.message_json,'$.content')=1 AND ci.message_json->>'$.content[0].type'='text'
 ), marked AS (
 SELECT message_id,sequence,substr(text,length(?)+1) line FROM consent
 WHERE substr(text,1,length(?))=?
 ) SELECT message_id,substr(line,1,instr(line,char(10))-1) ref FROM marked
 WHERE trim(substr(line,instr(line,char(10))+1),char(10)||char(13)||char(9)||' ')=?
 ORDER BY sequence`, owner, messageID, header, header, header, p.method)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{latest.task: true}
	var refs []string
	for len(seen) < p.count && rows.Next() {
		var id, ref string
		if err = rows.Scan(&id, &ref); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(ref, "invocation:") {
			continue
		}
		v, err := approvedExperienceOutcome(ctx, tx, owner, ref, p.command)
		if errors.Is(err, agent.ErrConflict) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if v.exit == 0 && v.epoch == v.currentEpoch && !seen[v.task] {
			seen[v.task] = true
			refs = append(refs, "conversation:"+id, ref)
		}
	}
	return refs, rows.Err()
}

func checkIndependentOutcomeVerification(ctx context.Context, tx *sql.Tx, owner, candidate, hash, ref, sources string, createdAt int64, command experienceCommand) (string, error) {
	proof, err := approvedExperienceOutcome(ctx, tx, owner, ref, command)
	if err != nil {
		return "", err
	}
	if proof.exit != 0 || proof.run != proof.root || proof.epoch != 1 || proof.epoch != proof.currentEpoch || proof.started <= createdAt {
		return "", agent.ErrConflict
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM experience_verification_task b WHERE b.task_id=? AND b.candidate_id=? AND b.method_hash=?
 AND NOT EXISTS(SELECT 1 FROM task_instruction i WHERE i.task_id=b.task_id AND i.task_epoch=1)
 ) AND NOT EXISTS(
 SELECT 1 FROM json_each(?) s JOIN tool_invocation i ON s.value='invocation:'||i.invocation_id
 JOIN run r USING(run_id) WHERE r.task_id=?
 UNION ALL
 SELECT 1 FROM skill_verification v JOIN run r USING(run_id) WHERE v.candidate_id=? AND r.task_id=?)`,
		proof.task, candidate, hash, sources, proof.task, candidate, proof.task).Scan(&allowed)
	if err == nil && !allowed {
		return "", agent.ErrConflict
	}
	return proof.run, err
}
