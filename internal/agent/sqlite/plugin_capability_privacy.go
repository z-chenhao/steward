package sqlite

import (
	"context"
	"database/sql"
	"strings"

	"github.com/z-chenhao/assistant/internal/agent"
)

// Candidate preparation retains the privacy ticket from the original
// admission across the rollback and retry.
type capabilityPrivacy struct {
	owner string
	epoch int64
}

type capabilityPreparation struct {
	privacy       capabilityPrivacy
	prepare       func(context.Context) error
	reason        string
	retryBoundary string
}

// Each projection owner supplies its own preparation. The writer runs
// these in admission order after the transaction rolls back.
type capabilityPreparations []capabilityPreparation

func (p capabilityPreparations) Error() string {
	reasons := make([]string, len(p))
	for i, entry := range p {
		reasons[i] = entry.reason
	}
	return strings.Join(reasons, "\n")
}

func readCapabilityPrivacy(ctx context.Context, tx *sql.Tx) (capabilityPrivacy, error) {
	var p capabilityPrivacy
	err := tx.QueryRowContext(ctx, `SELECT a.agent_id,coalesce(p.epoch,0) FROM agent_config a LEFT JOIN memory_privacy p USING(agent_id) WHERE a.singleton=1`).Scan(&p.owner, &p.epoch)
	return p, err
}

func (p capabilityPrivacy) check(ctx context.Context, tx *sql.Tx) error {
	current, err := readCapabilityPrivacy(ctx, tx)
	if err != nil {
		return err
	}
	if current != p {
		return agent.ErrClaimLost
	}
	return nil
}

func readActiveCapability(ctx context.Context, tx *sql.Tx, contract string) (graph string, available, blocked bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT coalesce(c.active_graph,''),EXISTS(
SELECT 1 FROM rsi_graph g,json_each(g.graph_json,'$.bindings') b
JOIN rsi_package p ON p.digest=json_extract(b.value,'$.package_digest'),json_each(p.manifest_json,'$.provides') s
WHERE g.revision=c.active_graph AND json_extract(s.value,'$.contract')=?),
c.stopped=1 OR EXISTS(SELECT 1 FROM rsi_quarantine q WHERE q.revision=c.active_graph)
FROM rsi_control c WHERE c.singleton=1`, contract).Scan(&graph, &available, &blocked)
	return
}
