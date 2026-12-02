// Package sqlite persists RSI authority on the Host's existing state connection.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

type Store struct {
	DB *sql.DB
	// Fence is supplied by the executing domain, never by an RPC caller.
	Fence func(context.Context, *sql.Tx) error
}

func (s *Store) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.Fence != nil {
		if err = s.Fence(ctx, tx); err != nil {
			return err
		}
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
func raw(v any) string { b, _ := json.Marshal(v); return string(b) }
func audit(ctx context.Context, tx *sql.Tx, kind, ref string, v any) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO rsi_audit(kind,reference,detail_json) VALUES(?,?,?)`, kind, ref, raw(v))
	return err
}
func readControlRecord[T any](row *sql.Row) (T, error) {
	var record T
	var value string
	err := row.Scan(&value)
	if err == sql.ErrNoRows {
		return record, rsi.ErrNotFound
	}
	if err == nil {
		err = json.Unmarshal([]byte(value), &record)
	}
	return record, err
}

// Install records the canonical package after Host has reconciled reclaim staging.
func (s *Store) Install(ctx context.Context, p rsi.Package) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		var digest string
		err := tx.QueryRowContext(ctx, `SELECT digest FROM rsi_package WHERE plugin_id=? AND version=?`, p.Manifest.PluginID, p.Manifest.Version).Scan(&digest)
		if err == nil {
			if digest != p.Digest {
				return rsi.ErrConflict
			}
			var phase string
			err = tx.QueryRowContext(ctx, `SELECT `+reclaimPhase+` FROM rsi_retired r WHERE digest=?`, digest).Scan(&phase)
			if err == sql.ErrNoRows {
				return nil
			}
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM rsi_retired WHERE digest=?`, digest); err != nil {
				return err
			}
			if phase == "package.reclaim-authorized" {
				if err = audit(ctx, tx, "package.reclaim-reconciled", digest, struct{}{}); err != nil {
					return err
				}
			}
			return audit(ctx, tx, "package.reinstalled", digest, struct{}{})
		}
		if err != sql.ErrNoRows {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO rsi_package VALUES(?,?,?,?)`, p.Digest, p.Manifest.PluginID, p.Manifest.Version, raw(p.Manifest)); err != nil {
			return err
		}
		return audit(ctx, tx, "package.installed", p.Digest, struct{ Plugin, Version string }{p.Manifest.PluginID, p.Manifest.Version})
	})
}
func (s *Store) PutGraph(ctx context.Context, g rsi.ResolvedGraph) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		for _, b := range g.Graph.Bindings {
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rsi_package WHERE digest=? AND NOT EXISTS(SELECT 1 FROM rsi_retired WHERE digest=rsi_package.digest))`, b.PackageDigest).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return rsi.ErrNotFound
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO rsi_graph VALUES(?,?,?) ON CONFLICT DO NOTHING`, g.Revision, raw(g.Graph), raw(g.Order))
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO rsi_graph_expiry
			SELECT ?, deadline, deadline FROM (
				SELECT CAST(unixepoch('subsec')*1000 AS INTEGER)+1000*graph_seconds AS deadline
				FROM rsi_retention WHERE graph_seconds>0
			)`, g.Revision); err != nil {
			return err
		}
		return audit(ctx, tx, "graph.prepared", g.Revision, struct{ Bindings int }{len(g.Graph.Bindings)})
	})
}
func (s *Store) Graph(ctx context.Context, id string) (rsi.ResolvedGraph, error) {
	out := rsi.ResolvedGraph{Revision: id}
	var graph, order string
	err := s.DB.QueryRowContext(ctx, `SELECT graph_json,order_json FROM rsi_graph WHERE revision=?`, id).Scan(&graph, &order)
	if err == sql.ErrNoRows {
		return out, rsi.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if json.Unmarshal([]byte(graph), &out.Graph) != nil || json.Unmarshal([]byte(order), &out.Order) != nil {
		return out, rsi.ErrInvalid
	}
	return out, nil
}

// ServiceBinding selects from Host-admitted manifests for exactly this frozen graph.
// The caller verifies the addressed package before use; no filesystem cache
// participates in integrity, quarantine or revocation checks.
func (s *Store) ServiceBinding(ctx context.Context, revision, contract string) (rsiplugin.Binding, error) {
	var b rsiplugin.Binding
	rows, err := s.DB.QueryContext(ctx, `SELECT b.value FROM rsi_graph g, json_each(g.graph_json,'$.bindings') b
      JOIN rsi_package p ON p.digest=json_extract(b.value,'$.package_digest')
      WHERE g.revision=? AND EXISTS(SELECT 1 FROM json_each(p.manifest_json,'$.provides') service
        WHERE json_extract(service.value,'$.contract')=?) LIMIT 2`, revision, contract)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		if b.InstanceID != "" {
			return b, rsi.ErrConflict
		}
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return b, err
		}
		if err := json.Unmarshal([]byte(raw), &b); err != nil || b.InstanceID == "" {
			return b, rsi.ErrInvalid
		}
	}
	if err := rows.Err(); err != nil {
		return b, err
	}
	if b.InstanceID == "" {
		return b, rsi.ErrNotFound
	}
	return b, nil
}

func (s *Store) PutPolicy(ctx context.Context, p rsi.Policy) error {
	if err := rsi.ValidatePolicy(p); err != nil {
		return err
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		var old string
		err := tx.QueryRowContext(ctx, `SELECT policy_json FROM rsi_policy WHERE policy_id=?`, p.ID).Scan(&old)
		if err == nil {
			if old != raw(p) {
				return rsi.ErrConflict
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO rsi_policy VALUES(?,?)`, p.ID, raw(p)); err != nil {
			return err
		}
		return audit(ctx, tx, "policy.created", p.ID, struct{}{})
	})
}
func (s *Store) Policy(ctx context.Context, id string) (rsi.Policy, error) {
	return readControlRecord[rsi.Policy](s.DB.QueryRowContext(ctx, `SELECT policy_json FROM rsi_policy WHERE policy_id=?`, id))
}
func (s *Store) Propose(ctx context.Context, c rsi.Candidate) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		var active string
		var stopped bool
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(active_graph,''),stopped FROM rsi_control WHERE singleton=1`).Scan(&active, &stopped); err != nil {
			return err
		}
		if stopped {
			return rsi.ErrRevoked
		}
		if active != c.Baseline {
			return rsi.ErrConflict
		}
		var old string
		err := tx.QueryRowContext(ctx, `SELECT candidate_json FROM rsi_candidate WHERE candidate_id=?`, c.ID).Scan(&old)
		if err == nil {
			if old != raw(c) {
				return rsi.ErrConflict
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		var expired bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rsi_audit WHERE kind='candidate.expired' AND reference=?)`, c.ID).Scan(&expired); err != nil {
			return err
		}
		if expired {
			return rsi.ErrConflict
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO rsi_candidate SELECT ?,?,revision,? FROM rsi_graph WHERE revision=?`, c.ID, raw(c), c.PolicyID, c.Target)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return rsi.ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO rsi_candidate_expiry
			SELECT ?, CAST(unixepoch('subsec')*1000 AS INTEGER)+1000*candidate_seconds
			FROM rsi_retention WHERE candidate_seconds>0`, c.ID); err != nil {
			return err
		}
		return audit(ctx, tx, "candidate.proposed", c.ID, struct{ Target string }{c.Target})
	})
}
func (s *Store) Candidate(ctx context.Context, id string) (rsi.Candidate, error) {
	return readControlRecord[rsi.Candidate](s.DB.QueryRowContext(ctx, `SELECT candidate_json FROM rsi_candidate WHERE candidate_id=?`, id))
}
func (s *Store) Decide(ctx context.Context, e rsi.Evidence) (string, error) {
	id, err := rsiplugin.Digest("steward.rsi.decision/1", e)
	if err != nil {
		return "", err
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		var candidate, policy string
		if err := tx.QueryRowContext(ctx, `SELECT c.candidate_json,p.policy_json FROM rsi_candidate c JOIN rsi_policy p USING(policy_id) WHERE c.candidate_id=?`, e.CandidateID).Scan(&candidate, &policy); err != nil {
			if err == sql.ErrNoRows {
				return rsi.ErrNotFound
			}
			return err
		}
		var c rsi.Candidate
		var p rsi.Policy
		if json.Unmarshal([]byte(candidate), &c) != nil || json.Unmarshal([]byte(policy), &p) != nil {
			return rsi.ErrInvalid
		}
		hash, _ := rsiplugin.Digest("steward.rsi.policy/1", p)
		if c.Target != e.Target || hash != e.PolicyDigest {
			return rsi.ErrConflict
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO rsi_decision VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, id, e.CandidateID, e.Target, e.Passed, raw(e))
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n != 0 {
			if err := audit(ctx, tx, "candidate.decided", id, e); err != nil {
				return err
			}
		}
		if p.Promotion == nil || !p.Promotion.Matches(c) {
			return nil
		}
		if !e.Passed {
			return clearPromotion(ctx, tx, c.ID)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO rsi_promotion(candidate_id,decision_id) VALUES(?,?)
			ON CONFLICT(candidate_id) DO UPDATE SET decision_id=excluded.decision_id,next_attempt=0`, c.ID, id)
		return err
	})
	return id, err
}

func (s *Store) Decision(ctx context.Context, id string) (rsi.Evidence, error) {
	return readControlRecord[rsi.Evidence](s.DB.QueryRowContext(ctx, `SELECT evidence_json FROM rsi_decision WHERE decision_id=?`, id))
}
func (s *Store) Activate(ctx context.Context, a rsi.Activation) (rsi.Receipt, error) {
	var out rsi.Receipt
	if a.OperationID == "" || len(a.OperationID) > 256 {
		return out, rsi.ErrInvalid
	}
	hash, err := rsiplugin.Digest("steward.rsi.activate/1", a)
	if err != nil {
		return out, err
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		var oldHash, receipt string
		err := tx.QueryRowContext(ctx, `SELECT request_hash,receipt_json FROM rsi_activation WHERE operation_id=?`, a.OperationID).Scan(&oldHash, &receipt)
		if err == nil {
			if oldHash != hash {
				return rsi.ErrConflict
			}
			return json.Unmarshal([]byte(receipt), &out)
		}
		if err != sql.ErrNoRows {
			return err
		}
		var current string
		var epoch int64
		var stopped bool
		if err = tx.QueryRowContext(ctx, `SELECT coalesce(active_graph,''),epoch,stopped FROM rsi_control WHERE singleton=1`).Scan(&current, &epoch, &stopped); err != nil {
			return err
		}
		if stopped {
			return rsi.ErrRevoked
		}
		if current != a.Expected || a.ExpectedEpoch != nil && epoch != *a.ExpectedEpoch {
			return rsi.ErrConflict
		}
		var target string
		var passed bool
		var candidateJSON string
		if err = tx.QueryRowContext(ctx, `SELECT d.target,d.passed,c.candidate_json FROM rsi_decision d JOIN rsi_candidate c USING(candidate_id) WHERE d.decision_id=?`, a.DecisionID).Scan(&target, &passed, &candidateJSON); err != nil {
			return rsi.ErrVerification
		}
		var candidate rsi.Candidate
		if json.Unmarshal([]byte(candidateJSON), &candidate) != nil || !passed || target != a.Target || candidate.Baseline != a.Expected {
			return rsi.ErrVerification
		}
		protectedBaseline := ""
		if a.PromotionPolicy != "" {
			protectedBaseline = a.Expected
		}
		var quarantined bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rsi_quarantine WHERE revision IN (?,?))`, target, protectedBaseline).Scan(&quarantined); err != nil {
			return err
		}
		if quarantined {
			return rsi.ErrRevoked
		}
		var graphJSON string
		if err = tx.QueryRowContext(ctx, `SELECT graph_json FROM rsi_graph WHERE revision=?`, target).Scan(&graphJSON); err != nil {
			return err
		}
		var graph rsiplugin.Graph
		if json.Unmarshal([]byte(graphJSON), &graph) != nil {
			return rsi.ErrInvalid
		}
		for _, b := range graph.Bindings {
			var manifestJSON string
			if err = tx.QueryRowContext(ctx, `SELECT manifest_json FROM rsi_package WHERE digest=? AND NOT EXISTS(SELECT 1 FROM rsi_retired WHERE digest=rsi_package.digest)`, b.PackageDigest).Scan(&manifestJSON); err != nil {
				return err
			}
			var m rsiplugin.Manifest
			if json.Unmarshal([]byte(manifestJSON), &m) != nil {
				return rsi.ErrInvalid
			}

		}
		if a.PromotionPolicy != "" {
			if err := authorizePromotion(ctx, tx, a, candidate); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE rsi_control SET active_graph=?,epoch=epoch+1 WHERE singleton=1 AND epoch=? AND coalesce(active_graph,'')=? AND stopped=0`, target, epoch, a.Expected)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return rsi.ErrConflict
		}
		out = rsi.Receipt{OperationID: a.OperationID, Previous: current, Current: target, Epoch: epoch + 1}
		if _, err = tx.ExecContext(ctx, `INSERT INTO rsi_activation VALUES(?,?,?)`, a.OperationID, hash, raw(out)); err != nil {
			return err
		}
		if a.PromotionPolicy != "" {
			if err := clearPromotion(ctx, tx, candidate.ID); err != nil {
				return err
			}
			detail := struct {
				CandidateID string `json:"candidate_id"`
				DecisionID  string `json:"decision_ref"`
				PolicyID    string `json:"policy_id"`
			}{candidate.ID, a.DecisionID, a.PromotionPolicy}
			if err = audit(ctx, tx, "candidate.promoted", a.OperationID, detail); err != nil {
				return err
			}
		}
		return audit(ctx, tx, "graph.activated", a.OperationID, out)
	})
	return out, err
}

func authorizePromotion(ctx context.Context, tx *sql.Tx, a rsi.Activation, c rsi.Candidate) error {
	if a.PromotionPolicy != c.PolicyID || a.OperationID != "promotion:"+c.PolicyID || a.ExpectedEpoch == nil {
		return rsi.ErrVerification
	}
	p, err := readControlRecord[rsi.Policy](tx.QueryRowContext(ctx, `SELECT policy_json FROM rsi_policy WHERE policy_id=?`, c.PolicyID))
	if err != nil {
		return err
	}
	rule := p.Promotion
	if rule == nil || !rule.Matches(c) || rule.ExpectedEpoch != *a.ExpectedEpoch || rule.ExpiresUnix <= time.Now().Unix() {
		return rsi.ErrRevoked
	}
	var currentDecision string
	err = tx.QueryRowContext(ctx, `SELECT decision_id FROM rsi_promotion WHERE candidate_id=?`, c.ID).Scan(&currentDecision)
	if err == sql.ErrNoRows || err == nil && currentDecision != a.DecisionID {
		return rsi.ErrVerification
	}
	return err
}

func (s *Store) ActivationReceipt(ctx context.Context, a rsi.Activation) (rsi.Receipt, error) {
	var out rsi.Receipt
	hash, err := rsiplugin.Digest("steward.rsi.activate/1", a)
	if err != nil {
		return out, err
	}
	var old, value string
	err = s.DB.QueryRowContext(ctx, `SELECT request_hash,receipt_json FROM rsi_activation WHERE operation_id=?`, a.OperationID).Scan(&old, &value)
	if err == sql.ErrNoRows {
		return out, rsi.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if old != hash {
		return out, rsi.ErrConflict
	}
	return out, json.Unmarshal([]byte(value), &out)
}
func (s *Store) Status(ctx context.Context) (rsi.Status, error) {
	var out rsi.Status
	err := s.DB.QueryRowContext(ctx, `SELECT coalesce(active_graph,''),epoch,stopped FROM rsi_control WHERE singleton=1`).Scan(&out.Revision, &out.Epoch, &out.Stopped)
	return out, err
}
func (s *Store) Stop(ctx context.Context, stop bool) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE rsi_control SET stopped=?,epoch=epoch+1 WHERE singleton=1`, stop); err != nil {
			return err
		}
		return audit(ctx, tx, "control.stopped", "", struct{ Stopped bool }{stop})
	})
}
func (s *Store) Quarantine(ctx context.Context, id string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO rsi_quarantine VALUES(?) ON CONFLICT DO NOTHING`, id); err != nil {
			return err
		}
		return audit(ctx, tx, "graph.quarantined", id, struct{}{})
	})
}
func (s *Store) Audit(ctx context.Context) ([]rsi.Audit, error) {
	out := []rsi.Audit{}
	rows, err := s.DB.QueryContext(ctx, `SELECT sequence,kind,reference,detail_json FROM rsi_audit ORDER BY sequence DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a rsi.Audit
		var value string
		if err = rows.Scan(&a.Sequence, &a.Kind, &a.Reference, &value); err != nil {
			return nil, err
		}
		a.Detail = json.RawMessage(value)
		out = append(out, a)
	}
	return out, rows.Err()
}

// FreezeRunBinding records the selected plugin graph in the Host's admission
// transaction. A parent binding wins even when it predates managed plugins.
func FreezeRunBinding(ctx context.Context, tx *sql.Tx, run string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO rsi_run(run_id,graph_revision,managed_services_json)
 SELECT run_id,
 CASE WHEN parent_run_id IS NOT NULL THEN (SELECT graph_revision FROM rsi_run b WHERE b.run_id=run.parent_run_id) ELSE (SELECT active_graph FROM rsi_control WHERE singleton=1) END,
 CASE WHEN parent_run_id IS NOT NULL THEN COALESCE((SELECT managed_services_json FROM rsi_run b WHERE b.run_id=run.parent_run_id),'[]') ELSE (
 SELECT json_group_array(contract) FROM (
 SELECT DISTINCT json_extract(s.value,'$.contract') AS contract FROM rsi_activation a
 JOIN rsi_graph g ON g.revision=json_extract(a.receipt_json,'$.graph_revision'),json_each(g.graph_json,'$.bindings') b
 JOIN rsi_package p ON p.digest=json_extract(b.value,'$.package_digest'),json_each(p.manifest_json,'$.provides') s ORDER BY contract)) END
 FROM run WHERE run_id=?`, run)
	return err
}

func binding(ctx context.Context, tx *sql.Tx, run string) (string, error) {
	var revision string
	var stopped, bad bool
	err := tx.QueryRowContext(ctx, `SELECT coalesce(b.graph_revision,''),c.stopped,EXISTS(SELECT 1 FROM rsi_quarantine q WHERE q.revision=b.graph_revision) FROM rsi_run b JOIN rsi_control c ON c.singleton=1 WHERE b.run_id=?`, run).Scan(&revision, &stopped, &bad)
	if err == sql.ErrNoRows {
		return "", rsi.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if revision != "" && (stopped || bad) {
		return "", rsi.ErrRevoked
	}
	return revision, nil
}
func (s *Store) HookBindings(ctx context.Context, revision string, stage rsiplugin.Stage) ([]rsiplugin.Binding, error) {
	g, err := s.Graph(ctx, revision)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT json_extract(b.value,'$.instance_id') FROM rsi_graph g, json_each(g.graph_json,'$.bindings') b
      JOIN rsi_package p ON p.digest=json_extract(b.value,'$.package_digest')
      WHERE g.revision=? AND EXISTS(SELECT 1 FROM json_each(p.manifest_json,'$.hooks') h
        WHERE json_extract(h.value,'$.stage')=?)`, revision, string(stage))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	subscribed := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		subscribed[id] = true
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(subscribed) == 0 {
		return nil, nil
	}
	byID := make(map[string]rsiplugin.Binding, len(g.Graph.Bindings))
	for _, b := range g.Graph.Bindings {
		if subscribed[b.InstanceID] {
			byID[b.InstanceID] = b
		}
	}
	out := make([]rsiplugin.Binding, 0, len(byID))
	for _, id := range g.Order {
		if b, ok := byID[id]; ok {
			out = append(out, b)
		}
	}
	return out, nil
}

func (s *Store) Binding(ctx context.Context, run string) (string, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if s.Fence != nil {
		if err = s.Fence(ctx, tx); err != nil {
			return "", err
		}
	}
	return binding(ctx, tx, run)
}

// CheckGraph is also used by explicitly authorized owner reads without a Run.
// The domain's supplied Fence is rechecked before any input chunk is released.
func (s *Store) CheckGraph(ctx context.Context, revision string) error {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if s.Fence != nil {
		if err = s.Fence(ctx, tx); err != nil {
			return err
		}
	}
	var exists, blocked bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rsi_graph g WHERE revision=? AND EXISTS(SELECT 1 FROM rsi_activation a WHERE json_extract(a.receipt_json,'$.graph_revision')=g.revision)),(SELECT stopped FROM rsi_control WHERE singleton=1) OR EXISTS(SELECT 1 FROM rsi_quarantine WHERE revision=?)`, revision, revision).Scan(&exists, &blocked); err != nil {
		return err
	}
	if !exists {
		return rsi.ErrNotFound
	}
	if blocked {
		return rsi.ErrRevoked
	}
	return nil
}
func stateFor(ctx context.Context, tx *sql.Tx, run, instance string) (string, rsiplugin.State, error) {
	var state rsiplugin.State
	revision, err := binding(ctx, tx, run)
	if err != nil {
		return "", state, err
	}
	var graphJSON, agent string
	if err = tx.QueryRowContext(ctx, `SELECT g.graph_json,r.agent_id FROM rsi_graph g JOIN rsi_run b ON b.graph_revision=g.revision JOIN run r ON r.run_id=b.run_id WHERE b.run_id=? AND g.revision=?`, run, revision).Scan(&graphJSON, &agent); err != nil {
		return "", state, err
	}
	var graph rsiplugin.Graph
	if json.Unmarshal([]byte(graphJSON), &graph) != nil {
		return "", state, rsi.ErrInvalid
	}
	for _, b := range graph.Bindings {
		if b.InstanceID != instance {
			continue
		}
		var m rsiplugin.Manifest
		var manifest string
		if err = tx.QueryRowContext(ctx, `SELECT manifest_json FROM rsi_package WHERE digest=?`, b.PackageDigest).Scan(&manifest); err != nil {
			return "", state, err
		}
		if json.Unmarshal([]byte(manifest), &m) != nil {
			return "", state, rsi.ErrInvalid
		}
		namespace := run + ":" + b.StateNamespace
		hash, _ := rsiplugin.Digest("steward.rsi.schema/1", m.State.Schema)
		if _, err = tx.ExecContext(ctx, `INSERT INTO rsi_state VALUES(?,?,?,?,0,?) ON CONFLICT DO NOTHING`, namespace, m.PluginID, b.StateVersion, hash, string(m.State.Initial)); err != nil {
			return "", state, err
		}
		var owner, schema, value string
		var version int
		if err = tx.QueryRowContext(ctx, `SELECT plugin_id,format_version,schema_hash,version,value_json FROM rsi_state WHERE namespace=?`, namespace).Scan(&owner, &version, &schema, &state.Version, &value); err != nil {
			return "", state, err
		}
		if owner != m.PluginID || version != b.StateVersion || schema != hash {
			return "", state, rsi.ErrConflict
		}
		state.Value = json.RawMessage(value)
		return namespace, state, nil
	}
	return "", state, rsi.ErrNotFound
}
func (s *Store) BeginCall(ctx context.Context, run, instance, key, hash string) (json.RawMessage, *rsiplugin.State, error) {
	var result json.RawMessage
	var state *rsiplugin.State
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, current, err := stateFor(ctx, tx, run, instance)
		if err != nil {
			return err
		}
		var old string
		var value sql.NullString
		err = tx.QueryRowContext(ctx, `SELECT request_hash,result_json FROM rsi_call WHERE run_id=? AND instance_id=? AND operation_id=?`, run, instance, key).Scan(&old, &value)
		if err == nil {
			if old != hash {
				return rsi.ErrConflict
			}
			if !value.Valid {
				return rsi.ErrUnknown
			}
			result = json.RawMessage(value.String)
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO rsi_call VALUES(?,?,?,?,?,NULL)`, run, instance, key, hash, current.Version); err != nil {
			return err
		}
		state = &current
		return audit(ctx, tx, "call.accepted", key, struct{ Run, Instance string }{run, instance})
	})
	return result, state, err
}
func (s *Store) FinishCall(ctx context.Context, run, instance, key string, old rsiplugin.State, change *json.RawMessage, value json.RawMessage) error {
	if !json.Valid(value) {
		return rsi.ErrInvalid
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		namespace, current, err := stateFor(ctx, tx, run, instance)
		if err != nil {
			return err
		}
		if current.Version != old.Version {
			return rsi.ErrConflict
		}
		if change != nil {
			res, e := tx.ExecContext(ctx, `UPDATE rsi_state SET value_json=?,version=version+1 WHERE namespace=? AND version=?`, string(*change), namespace, old.Version)
			if e != nil {
				return e
			}
			n, _ := res.RowsAffected()
			if n != 1 {
				return rsi.ErrConflict
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE rsi_call SET result_json=? WHERE run_id=? AND instance_id=? AND operation_id=? AND state_version=? AND result_json IS NULL`, string(value), run, instance, key, old.Version)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return rsi.ErrConflict
		}
		return audit(ctx, tx, "call.completed", key, struct{ Run, Instance string }{run, instance})
	})
}

var _ rsi.Store = (*Store)(nil)
