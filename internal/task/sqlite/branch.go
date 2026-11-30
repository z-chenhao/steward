package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/z-chenhao/assistant/internal/task"
)

func readBranch(ctx context.Context, tx *sql.Tx, ref string) (*task.Branch, error) {
	var source sql.NullString
	var sequence sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT d.task_ref,d.sequence
 FROM task_branch b JOIN task t USING(task_id)
 LEFT JOIN task_branch_delivery d ON d.task_id=b.source_task_id AND d.message_id=b.source_message_id AND b.revoked_at IS NULL
 WHERE t.task_ref=? AND t.agent_id=(SELECT agent_id FROM agent_config WHERE singleton=1) LIMIT 1`,
		ref).Scan(&source, &sequence)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b := &task.Branch{}
	if source.Valid && sequence.Valid {
		b.Source = &task.BranchSource{TaskRef: source.String, Sequence: sequence.Int64}
	}
	return b, nil
}
