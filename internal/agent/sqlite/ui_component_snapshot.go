package sqlite

import (
	"context"
	"strconv"
	"strings"

	"github.com/z-chenhao/assistant/internal/agent"
)

type componentViewSnapshot struct {
	index                   int
	document, result, graph string
}

// kind comes from the owning Store methods' fixed table names. The reference
// and service identifier are SQLite parameters.
func (s *Store) loadComponentViewSnapshot(ctx context.Context, ref, kind, service string) (componentViewSnapshot, error) {
	base, index, ok := strings.Cut(ref, "#")
	i, err := strconv.Atoi(index)
	if !ok || err != nil || i < 0 || strconv.Itoa(i) != index || len(ref) > 256 {
		return componentViewSnapshot{}, agent.ErrNotFound
	}

	snapshot := componentViewSnapshot{index: i}
	var receipt string
	var managed bool
	err = s.db.QueryRowContext(ctx, `SELECT `+uiStoredColumns+`, p.result_json, p.graph_revision
		FROM ui_widget w JOIN ui_`+kind+`_view_snapshot p USING(invocation_id)
		JOIN run r USING(run_id) JOIN rsi_run b USING(run_id)
		JOIN tool_invocation t USING(invocation_id)
		JOIN conversation_intent c ON c.message_id=w.message_id
		WHERE w.ui_ref=? AND r.kind='main'
		  AND r.agent_id=(SELECT agent_id FROM agent_config WHERE singleton=1)
		  AND t.status='succeeded' AND p.graph_revision=b.graph_revision
		  AND EXISTS(SELECT 1 FROM json_each(b.managed_services_json) WHERE value=?)`, base, service).
		Scan(&snapshot.document, &managed, &receipt, &snapshot.result, &snapshot.graph)
	if err != nil {
		return componentViewSnapshot{}, agent.ErrNotFound
	}
	// Forget clears the accepted normalizer receipt. A component snapshot
	// surviving that operation cannot make the original widget readable.
	if _, _, err := storedUI(snapshot.document, managed, receipt); err != nil {
		return componentViewSnapshot{}, agent.ErrStorage
	}
	return snapshot, nil
}
