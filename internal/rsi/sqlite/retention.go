package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/z-chenhao/assistant/internal/rsi"
)

// Policy changes set deadlines on future preparations and proposals. Existing
// records keep their original deadline (or no deadline).
func (s *Store) PutRetention(ctx context.Context, p rsi.RetentionPolicy) error {
	const maxSeconds = 365 * 24 * 60 * 60
	if p.GraphSeconds < 0 || p.GraphSeconds > maxSeconds || p.CandidateSeconds < 0 || p.CandidateSeconds > maxSeconds {
		return rsi.ErrInvalid
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE rsi_retention SET graph_seconds=?,candidate_seconds=?
			WHERE singleton=1 AND (graph_seconds!=? OR candidate_seconds!=?)`, p.GraphSeconds, p.CandidateSeconds, p.GraphSeconds, p.CandidateSeconds)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return audit(ctx, tx, "retention.updated", "", p)
	})
}

func (s *Store) expirePreparations(ctx context.Context) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		candidates, err := retentionBatch(ctx, tx, `
			SELECT e.candidate_id FROM rsi_candidate_expiry e JOIN rsi_candidate c USING(candidate_id)
			WHERE e.expires_at<=?
			  AND NOT EXISTS(SELECT 1 FROM rsi_activation a WHERE json_extract(a.receipt_json,'$.graph_revision')=c.target
			                 OR json_extract(a.receipt_json,'$.previous_graph_revision')=c.target)
			  AND NOT EXISTS(SELECT 1 FROM rsi_quarantine q WHERE q.revision=c.target)
			ORDER BY e.expires_at,e.candidate_id LIMIT 8`, now)
		if err != nil {
			return err
		}
		for _, id := range candidates {
			if err := expireCandidate(ctx, tx, id); err != nil {
				return err
			}
		}
		graphs, err := retentionBatch(ctx, tx, `
			SELECT revision FROM rsi_graph_expiry e WHERE e.next_attempt<=?
			  AND NOT EXISTS(SELECT 1 FROM rsi_activation a WHERE json_extract(a.receipt_json,'$.graph_revision')=e.revision
			                 OR json_extract(a.receipt_json,'$.previous_graph_revision')=e.revision)
			  AND NOT EXISTS(SELECT 1 FROM rsi_quarantine q WHERE q.revision=e.revision)
			  AND NOT EXISTS(SELECT 1 FROM rsi_candidate c WHERE c.target=e.revision
			                 OR json_extract(c.candidate_json,'$.baseline')=e.revision)
			  AND NOT EXISTS(SELECT 1 FROM rsi_control c WHERE c.active_graph=e.revision)
			ORDER BY e.next_attempt,e.revision LIMIT 8`, now)
		if err != nil {
			return err
		}
		for _, revision := range graphs {
			if err := expireGraph(ctx, tx, revision, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func retentionBatch(ctx context.Context, tx *sql.Tx, query string, now int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func expireCandidate(ctx context.Context, tx *sql.Tx, id string) error {
	var detail struct {
		Baseline string `json:"baseline"`
		Target   string `json:"target"`
		PolicyID string `json:"policy_id"`
	}
	if err := tx.QueryRowContext(ctx, `SELECT json_extract(candidate_json,'$.baseline'),target,policy_id
		FROM rsi_candidate WHERE candidate_id=?`, id).Scan(&detail.Baseline, &detail.Target, &detail.PolicyID); err != nil {
		return err
	}
	if err := audit(ctx, tx, "candidate.expired", id, detail); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM rsi_decision WHERE candidate_id=?`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM rsi_candidate WHERE candidate_id=?`, id)
	return err
}

func expireGraph(ctx context.Context, tx *sql.Tx, revision string, now int64) error {
	// The graph's domain references are enforced by SQLite foreign keys. A
	// savepoint lets another graph in the batch proceed if this one is pinned.
	if _, err := tx.ExecContext(ctx, `SAVEPOINT expire_graph`); err != nil {
		return err
	}
	if err := audit(ctx, tx, "graph.expired", revision, struct{}{}); err != nil {
		return err
	}
	err := deletePreparedGraph(ctx, tx, revision)
	if errors.Is(err, rsi.ErrConflict) {
		if _, err := tx.ExecContext(ctx, `ROLLBACK TO expire_graph`); err != nil {
			return err
		}
		next := now + time.Hour.Milliseconds()
		if _, err := tx.ExecContext(ctx, `UPDATE rsi_graph_expiry SET next_attempt=? WHERE revision=?`, next, revision); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `RELEASE expire_graph`)
	return err
}
