package sqlite

import (
	"context"
	"database/sql"
)

// EraseRunPayloads clears plugin content for an Agent's Runs during Forget.
// The Host supplies the transaction that advances the privacy epoch and
// revokes unfinished work. Event and call identities remain readable for audit.
func EraseRunPayloads(ctx context.Context, tx *sql.Tx, agentID string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE rsi_event SET input_json=NULL WHERE run_id IN(SELECT run_id FROM run WHERE agent_id=?)`, agentID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE rsi_call SET result_json=NULL WHERE run_id IN(SELECT run_id FROM run WHERE agent_id=?)`, agentID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM rsi_state WHERE substr(namespace,1,instr(namespace,':')-1) IN(SELECT run_id FROM run WHERE agent_id=?)`, agentID)
	return err
}
