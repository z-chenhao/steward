package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/z-chenhao/assistant/internal/rsi"
)

func (s *Store) BeginPromotionVerification(ctx context.Context, id string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		return clearPromotion(ctx, tx, id)
	})
}

func clearPromotion(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM rsi_promotion WHERE candidate_id=?`, id)
	return err
}

func (s *Store) workPromotion(ctx context.Context, catalog rsi.Catalog) error {
	work, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err := s.attemptPromotion(work, catalog)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return nil
	}
	return err
}

func (s *Store) attemptPromotion(ctx context.Context, catalog rsi.Catalog) error {
	now := time.Now()
	var id, decision string
	err := s.DB.QueryRowContext(ctx, `
		SELECT q.candidate_id,q.decision_id FROM rsi_promotion q
		JOIN rsi_candidate c USING(candidate_id)
		JOIN rsi_policy p USING(policy_id)
		JOIN rsi_control control ON control.singleton=1
		WHERE q.next_attempt<=? AND control.stopped=0
		  AND control.active_graph=json_extract(p.policy_json,'$.promotion.baseline')
		  AND control.epoch=json_extract(p.policy_json,'$.promotion.expected_epoch')
		  AND json_extract(p.policy_json,'$.promotion.expires_unix')>?
		ORDER BY q.next_attempt,q.candidate_id LIMIT 1`, now.UnixMilli(), now.Unix()).Scan(&id, &decision)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	// Delay a retry before opening package bytes. Another worker can handle
	// other rules, and a crash cannot leave a permanently claimed entry.
	claimed := false
	err = s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE rsi_promotion SET next_attempt=?
			WHERE candidate_id=? AND decision_id=? AND next_attempt<=?`,
			now.Add(30*time.Second).UnixMilli(), id, decision, now.UnixMilli())
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		claimed = n == 1
		return err
	})
	if err != nil || !claimed {
		return err
	}
	_, err = (rsi.Host{Catalog: catalog, Store: s}).Promote(ctx, id, decision)
	if errors.Is(err, rsi.ErrRevoked) || errors.Is(err, rsi.ErrConflict) || errors.Is(err, rsi.ErrNotFound) ||
		errors.Is(err, rsi.ErrInvalid) || errors.Is(err, rsi.ErrVerification) {
		return nil
	}
	return err
}
