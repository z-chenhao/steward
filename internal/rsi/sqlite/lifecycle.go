package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
	sqlitedriver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Deactivate is an explicit owner operation: new Runs select the built-in
// composition while existing bindings keep their retained graph and resources.
func (s *Store) Deactivate(ctx context.Context, operation, expected string) (rsi.Receipt, error) {
	var out rsi.Receipt
	if operation == "" || len(operation) > 256 {
		return out, rsi.ErrInvalid
	}
	hash, _ := rsiplugin.Digest("steward.rsi.deactivate/1", struct{ Operation, Expected string }{operation, expected})
	err := s.write(ctx, func(tx *sql.Tx) error {
		var prior, value string
		err := tx.QueryRowContext(ctx, `SELECT request_hash,receipt_json FROM rsi_activation WHERE operation_id=?`, operation).Scan(&prior, &value)
		if err == nil {
			if prior != hash {
				return rsi.ErrConflict
			}
			return json.Unmarshal([]byte(value), &out)
		}
		if err != sql.ErrNoRows {
			return err
		}
		var current string
		var epoch int64
		if err = tx.QueryRowContext(ctx, `SELECT coalesce(active_graph,''),epoch FROM rsi_control WHERE singleton=1`).Scan(&current, &epoch); err != nil {
			return err
		}
		if current != expected {
			return rsi.ErrConflict
		}
		res, err := tx.ExecContext(ctx, `UPDATE rsi_control SET active_graph=NULL,epoch=epoch+1 WHERE singleton=1 AND epoch=?`, epoch)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return rsi.ErrConflict
		}
		out = rsi.Receipt{OperationID: operation, Previous: current, Epoch: epoch + 1}
		if _, err = tx.ExecContext(ctx, `INSERT INTO rsi_activation VALUES(?,?,?)`, operation, hash, raw(out)); err != nil {
			return err
		}
		return audit(ctx, tx, "graph.deactivated", operation, out)
	})
	return out, err
}

// AbandonGraph discards only an owner's exact, unreferenced preparation. The
// audit and delete share a transaction, and retries cannot discard a later preparation.
func (s *Store) AbandonGraph(ctx context.Context, request rsi.GraphAbandonment) error {
	if request.OperationID == "" || len(request.OperationID) > 256 || request.Revision == "" {
		return rsi.ErrInvalid
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		var previous string
		err := tx.QueryRowContext(ctx, `SELECT reference FROM rsi_audit WHERE kind='graph.abandoned' AND json_extract(detail_json,'$.operation_id')=?`, request.OperationID).Scan(&previous)
		if err == nil {
			if previous != request.Revision {
				return rsi.ErrConflict
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		detail := struct {
			OperationID string `json:"operation_id"`
		}{request.OperationID}
		if err := audit(ctx, tx, "graph.abandoned", request.Revision, detail); err != nil {
			return err
		}
		return deletePreparedGraph(ctx, tx, request.Revision)
	})
}

func deletePreparedGraph(ctx context.Context, tx *sql.Tx, revision string) error {
	res, err := tx.ExecContext(ctx, `DELETE FROM rsi_graph WHERE revision=?`, revision)
	if err != nil {
		var sq *sqlitedriver.Error
		if errors.As(err, &sq) && (sq.Code() == sqlite3.SQLITE_CONSTRAINT_TRIGGER || sq.Code() == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY) {
			return rsi.ErrConflict
		}
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return rsi.ErrNotFound
	}
	return err
}

func (s *Store) Retire(ctx context.Context, digest string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		var active bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rsi_control c JOIN rsi_graph g ON g.revision=c.active_graph,json_each(g.graph_json,'$.bindings') b WHERE json_extract(b.value,'$.package_digest')=?)`, digest).Scan(&active); err != nil {
			return err
		}
		if active {
			return rsi.ErrConflict
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO rsi_retired VALUES(?) ON CONFLICT DO NOTHING`, digest)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return audit(ctx, tx, "package.retired", digest, struct{}{})
	})
}

// All retained graphs pin package bytes, including preparations that the owner
// has not abandoned and graphs with live or historical references.
const referencesPackage = `EXISTS(SELECT 1 FROM rsi_graph g,json_each(g.graph_json,'$.bindings') b WHERE json_extract(b.value,'$.package_digest')=r.digest)`
const reclaimPhase = `coalesce((SELECT kind FROM rsi_audit WHERE reference=r.digest AND kind IN('package.retired','package.reclaim-authorized','package.reclaimed') ORDER BY sequence DESC LIMIT 1),'')`

func (s *Store) AuthorizeReclaim(ctx context.Context, digest string) (bool, error) {
	pending := false
	err := s.write(ctx, func(tx *sql.Tx) error {
		var referenced bool
		var phase string
		err := tx.QueryRowContext(ctx, `SELECT `+referencesPackage+`, `+reclaimPhase+` FROM rsi_retired r WHERE r.digest=?`, digest).Scan(&referenced, &phase)
		if errors.Is(err, sql.ErrNoRows) || referenced {
			return rsi.ErrConflict
		}
		if err != nil {
			return err
		}
		switch phase {
		case "package.reclaimed":
			return nil
		case "package.reclaim-authorized":
			pending = true
			return nil
		default:
			pending = true
			return audit(ctx, tx, "package.reclaim-authorized", digest, struct{}{})
		}
	})
	return pending, err
}

func (s *Store) FinishReclaim(ctx context.Context, digest string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		return audit(ctx, tx, "package.reclaimed", digest, struct{}{})
	})
}

func (s *Store) maintainCatalog(ctx context.Context, catalog rsi.Catalog) error {
	// A package installation or preparation may hold the filesystem lock.
	// Prefer a later tick to holding up normal lifecycle-event dispatch.
	work, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	err := s.expirePreparations(work)
	if err == nil {
		err = s.reclaimBatch(work, catalog)
	}
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return nil
	}
	return err
}

func (s *Store) reclaimBatch(ctx context.Context, catalog rsi.Catalog) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.digest FROM rsi_retired r WHERE NOT `+referencesPackage+` AND `+reclaimPhase+`!='package.reclaimed' ORDER BY r.digest LIMIT 8`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var batch []string
	for rows.Next() {
		var digest string
		if err := rows.Scan(&digest); err != nil {
			return err
		}
		batch = append(batch, digest)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	h := rsi.Host{Catalog: catalog, Store: s}
	for _, digest := range batch {
		err := h.Reclaim(ctx, digest)
		// A new install can revoke eligibility between the scan and the lock.
		if err != nil && !errors.Is(err, rsi.ErrConflict) {
			return err
		}
	}
	return nil
}
