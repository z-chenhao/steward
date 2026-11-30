package sqlite

import (
	"context"
	"database/sql"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

// RecordTrialObservation links the observation to its accepted Run call and
// exact activation while preserving an ambiguous call's unfinished journal.
func (s *Store) RecordTrialObservation(ctx context.Context, o rsi.TrialObservation) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		a, err := readControlRecord[rsi.Receipt](tx.QueryRowContext(ctx, `SELECT receipt_json FROM rsi_activation WHERE operation_id=?`, o.Activation.OperationID))
		if err != nil {
			return err
		}
		var current string
		var epoch int64
		if err = tx.QueryRowContext(ctx, `SELECT coalesce(active_graph,''),epoch FROM rsi_control WHERE singleton=1`).Scan(&current, &epoch); err != nil {
			return err
		}
		if a != o.Activation || a.Current != current || a.Epoch != epoch {
			return rsi.ErrConflict
		}
		var result sql.NullString
		callFound := false
		if o.RunID != "" {
			revision, err := binding(ctx, tx, o.RunID)
			if err != nil || revision != a.Current {
				return rsi.ErrConflict
			}
			err = tx.QueryRowContext(ctx, `SELECT result_json FROM rsi_call WHERE run_id=? AND instance_id=? AND operation_id=?`, o.RunID, o.Instance, rsi.TrialObservationOperation).Scan(&result)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
			callFound = err == nil
		}
		switch o.Outcome {
		case "passed", "mismatch":
			if !result.Valid || rsiplugin.FileDigest([]byte(result.String)) != o.ResultDigest {
				return rsi.ErrConflict
			}
		case "unknown":
			if !callFound || result.Valid || o.ResultDigest != "" {
				return rsi.ErrConflict
			}
		case "unavailable":
			if callFound || o.ResultDigest != "" {
				return rsi.ErrConflict
			}
		default:
			return rsi.ErrInvalid
		}
		return audit(ctx, tx, "trial.observed", a.OperationID, o)
	})
}
