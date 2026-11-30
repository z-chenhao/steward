package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/conversation"
	"github.com/z-chenhao/assistant/internal/interaction"
	"github.com/z-chenhao/assistant/internal/plugin/taskbranch/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/internal/task"
)

const branchGoal = "Use the selected reply as background for the new instructions."

func branchWebBinding(ctx context.Context, tx *sql.Tx) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT binding_id FROM channel_binding WHERE channel='web' AND subject=? AND destination=? AND enabled=1`,
		interaction.WebSubject, interaction.WebDestination).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", interaction.ErrUnauthorized
	}
	return id, err
}

func currentBranchGraph(ctx context.Context, tx *sql.Tx) (string, error) {
	var revision string
	err := tx.QueryRowContext(ctx, `SELECT coalesce(active_graph,'') FROM rsi_control
 WHERE singleton=1 AND stopped=0 AND NOT EXISTS(SELECT 1 FROM rsi_quarantine WHERE revision=active_graph)`).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && revision == "") {
		return "", rsi.ErrRevoked
	}
	return revision, err
}

func (s *Store) TaskBranchAvailable(ctx context.Context) bool {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false
	}
	revision, err := currentBranchGraph(ctx, tx)
	tx.Rollback()
	if err != nil {
		return false
	}
	_, err = s.Plugins().ServiceBinding(ctx, revision, contract.Service)
	return err == nil
}

type branchDelivery struct {
	taskID, messageID, agentID, conversationID, text string
}

func readBranchDelivery(ctx context.Context, tx *sql.Tx, source task.BranchSource) (branchDelivery, error) {
	var out branchDelivery
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT task_id,message_id,agent_id,conversation_id,message_json
 FROM task_branch_delivery WHERE task_ref=? AND sequence=? LIMIT 1`, source.TaskRef, source.Sequence).
		Scan(&out.taskID, &out.messageID, &out.agentID, &out.conversationID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, task.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	out.text, err = branchText(raw, contract.MaxSeedBytes)
	return out, err
}

func branchText(raw string, limit int) (string, error) {
	var message conversation.Message
	if json.Unmarshal([]byte(raw), &message) != nil {
		return "", agent.ErrStorage
	}
	var text []string
	for _, part := range message.Content {
		if part.Type == "text" && strings.TrimSpace(part.Text) != "" {
			text = append(text, part.Text)
		}
	}
	seed := strings.TrimSpace(strings.Join(text, "\n\n"))
	if len(seed) > limit {
		for !utf8.RuneStart(seed[limit]) {
			limit--
		}
		seed = strings.TrimSpace(seed[:limit])
	}
	if seed == "" {
		return "", task.ErrNotFound
	}
	return seed, nil
}

// BranchTask is an owner action. The plugin chooses a bounded excerpt and a
// label from reply size alone. Source resolution and admission are Host facts.
func (r *Runs) BranchTask(ctx context.Context, source task.BranchSource, key string) (string, error) {
	if !source.Valid() || !task.ValidBranchRequestKey(key) {
		return "", task.ErrInvalid
	}
	var reply branchDelivery
	var graph, existing string
	err := r.evidenceReadTx(ctx, func(tx *sql.Tx) error {
		if _, err := branchWebBinding(ctx, tx); err != nil {
			return err
		}
		var err error
		reply, err = readBranchDelivery(ctx, tx, source)
		if err != nil {
			return err
		}
		existing, err = branchReceipt(ctx, tx, key, reply)
		if err != nil || existing != "" {
			return err
		}
		graph, err = currentBranchGraph(ctx, tx)
		return err
	})
	if err != nil || existing != "" {
		return existing, err
	}
	if r.plugins == nil {
		return "", rsi.ErrNotFound
	}
	host := r.pluginHostWithFence(func(ctx context.Context, tx *sql.Tx) error {
		return branchDispatchFence(ctx, tx, source, graph)
	})
	input, _ := json.Marshal(contract.Facts{TextBytes: len(reply.text)})
	raw, err := host.ReadService(ctx, graph, contract.Service, input, nil)
	if err != nil {
		return "", err
	}
	var plan contract.Plan
	if json.Unmarshal(raw, &plan) != nil || plan.Title == "" || task.Title(plan.Title) != plan.Title ||
		strings.ContainsAny(plan.Title, "\r\n\x00") || plan.SeedBytes < 1 || plan.SeedBytes > len(reply.text) {
		return "", rsi.ErrInvalid
	}
	_, width := utf8.DecodeRuneInString(reply.text)
	if plan.SeedBytes < width {
		return "", rsi.ErrInvalid
	}
	reference := ""
	err = r.write(ctx, func(tx *sql.Tx) error {
		if _, err := branchWebBinding(ctx, tx); err != nil {
			return err
		}
		current, err := readBranchDelivery(ctx, tx, source)
		if err != nil {
			return err
		}
		reference, err = branchReceipt(ctx, tx, key, current)
		if err != nil || reference != "" {
			return err
		}
		if err := branchDispatchFence(ctx, tx, source, graph); err != nil {
			return err
		}
		change := taskChange{
			title: plan.Title, request: task.ManageRequest{Task: branchGoal, CompletionPolicy: "ongoing"},
			agentID: current.agentID, conversationID: current.conversationID, artifactsJSON: "[]", at: time.Now().UnixMicro(),
		}
		if err := r.insertTask(ctx, tx, &change); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_branch(task_id,source_task_id,source_message_id,request_key,graph_revision,seed_bytes) VALUES(?,?,?,?,?,?)`,
			change.id, current.taskID, current.messageID, key, graph, plan.SeedBytes); err != nil {
			return err
		}
		reference = change.reference
		return runEvent(ctx, tx, change.id, "task.branched", 1)
	})
	return reference, err
}

func branchDispatchFence(ctx context.Context, tx *sql.Tx, source task.BranchSource, graph string) error {
	if _, err := branchWebBinding(ctx, tx); err != nil {
		return err
	}
	current, err := currentBranchGraph(ctx, tx)
	if err != nil {
		return err
	}
	if current != graph {
		return rsi.ErrRevoked
	}
	var valid bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM task_branch_delivery WHERE task_ref=? AND sequence=?)`,
		source.TaskRef, source.Sequence).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return task.ErrNotFound
	}
	return nil
}

func branchReceipt(ctx context.Context, tx *sql.Tx, key string, source branchDelivery) (string, error) {
	var reference, taskID, messageID string
	err := tx.QueryRowContext(ctx, `SELECT CASE WHEN b.revoked_at IS NULL THEN t.task_ref ELSE '' END,b.source_task_id,b.source_message_id FROM task_branch b JOIN task t USING(task_id)
 WHERE b.request_key=? AND t.agent_id=? AND t.conversation_id=?`, key, source.agentID, source.conversationID).
		Scan(&reference, &taskID, &messageID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err == nil {
		if taskID != source.taskID || messageID != source.messageID {
			return "", agent.ErrConflict
		}
		if reference == "" {
			return "", task.ErrNotFound
		}
	}
	return reference, err
}

// A new owner instruction goes straight to its Task, so the shared Main
// transcript cannot augment it with later messages from the source Task.
func (r *Runs) ContinueTaskBranch(ctx context.Context, ref, key, text string) error {
	if !task.ValidRef(ref) || !task.ValidBranchRequestKey(key) || !task.ValidBranchInstruction(text) {
		return task.ErrInvalid
	}
	return r.write(ctx, func(tx *sql.Tx) error {
		if _, err := branchWebBinding(ctx, tx); err != nil {
			return err
		}
		change := taskChange{
			reference: ref, request: task.ManageRequest{Operation: "append", Instruction: text},
			artifactsJSON: "[]", at: time.Now().UnixMicro(),
		}
		err := tx.QueryRowContext(ctx, `SELECT t.task_id,t.status,t.task_epoch,t.version
 FROM task_branch b JOIN task t USING(task_id)
 WHERE t.task_ref=? AND t.agent_id=(SELECT agent_id FROM agent_config WHERE singleton=1) AND b.revoked_at IS NULL
`, ref).Scan(&change.id, &change.status, &change.epoch, &change.version)
		if errors.Is(err, sql.ErrNoRows) {
			return task.ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := requireBranchSource(ctx, tx, change.id); err != nil {
			return err
		}
		hash := digest(text)
		var saved string
		err = tx.QueryRowContext(ctx, `SELECT request_hash FROM task_branch_input WHERE task_id=? AND request_key=?`, change.id, key).Scan(&saved)
		if err == nil {
			if hash != saved {
				return agent.ErrConflict
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		if err := r.appendTask(ctx, tx, &change); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_branch_input VALUES(?,?,?)`, change.id, key, hash); err != nil {
			return err
		}
		return runEvent(ctx, tx, change.id, "task.append", change.epoch)
	})
}

type taskBranchSeed struct {
	task.BranchSource
	Text string `json:"text"`
}

func loadTaskBranchSeed(ctx context.Context, tx *sql.Tx, taskID string) (*taskBranchSeed, error) {
	var seed taskBranchSeed
	var raw, source sql.NullString
	var sequence sql.NullInt64
	var limit int
	err := tx.QueryRowContext(ctx, `SELECT d.task_ref,d.sequence,d.message_json,b.seed_bytes
 FROM task_branch b LEFT JOIN task_branch_delivery d ON d.task_id=b.source_task_id AND d.message_id=b.source_message_id AND b.revoked_at IS NULL
 WHERE b.task_id=? LIMIT 1`, taskID).Scan(&source, &sequence, &raw, &limit)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !raw.Valid {
		return nil, task.ErrNotFound
	}
	seed.TaskRef, seed.Sequence = source.String, sequence.Int64
	seed.Text, err = branchText(raw.String, limit)
	return &seed, err
}

// A channel withdrawal revokes dependent seeds even if the channel is later
// re-enabled. An active tree is stopped through the normal Task fence.
func (s *Store) revokeChannelBranches(ctx context.Context, tx *sql.Tx, binding string) error {
	now := time.Now().UnixMicro()
	rows, err := tx.QueryContext(ctx, `WITH RECURSIVE affected(task_id) AS (
 SELECT b.task_id FROM task_branch b JOIN message_route m ON m.message_id=b.source_message_id WHERE m.binding_id=?
 UNION SELECT b.task_id FROM task_branch b JOIN affected a ON a.task_id=b.source_task_id
 ) UPDATE task_branch SET revoked_at=? WHERE revoked_at IS NULL AND task_id IN affected RETURNING task_id`, binding, now)
	if err != nil {
		return err
	}
	var tasks []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		tasks = append(tasks, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range tasks {
		var status string
		var epoch, version int64
		if err := tx.QueryRowContext(ctx, `SELECT status,task_epoch,version FROM task WHERE task_id=?`, id).Scan(&status, &epoch, &version); err != nil {
			return err
		}
		if status == "active" || status == "paused" {
			if err := s.stopTask(ctx, tx, id, "cancelled", epoch, version); err != nil {
				return err
			}
		}
	}
	return nil
}

func requireBranchSource(ctx context.Context, tx *sql.Tx, id string) error {
	var revoked bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM task_branch b WHERE b.task_id=? AND
 (b.revoked_at IS NOT NULL OR NOT EXISTS(SELECT 1 FROM task_branch_delivery d
 WHERE d.task_id=b.source_task_id AND d.message_id=b.source_message_id)))`, id).Scan(&revoked); err != nil {
		return err
	}
	if revoked {
		return task.ErrNotFound
	}
	return nil
}
