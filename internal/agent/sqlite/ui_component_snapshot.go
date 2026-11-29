package sqlite

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/delivery/ui"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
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

type indexedView interface{ ComponentIndex() int }

func loadComponentView[V indexedView](ctx context.Context, s *Store, ref, kind, service string, validate func(string, contract.ComponentViews[V]) error) (V, componentViewSnapshot, error) {
	var zero V
	snapshot, err := s.loadComponentViewSnapshot(ctx, ref, kind, service)
	if err != nil {
		return zero, componentViewSnapshot{}, err
	}
	views, err := decodeComponentViews(snapshot.document, snapshot.result, validate)
	if err != nil {
		return zero, componentViewSnapshot{}, err
	}
	for _, view := range views {
		if view.ComponentIndex() == snapshot.index {
			return view, snapshot, nil
		}
	}
	return zero, componentViewSnapshot{}, agent.ErrNotFound
}

func loadComponentViewFacts[V indexedView](ctx context.Context, s *Store, ref, kind, service string, validate func(string, contract.ComponentViews[V]) error) (V, ui.Component, string, error) {
	var zero V
	view, snapshot, err := loadComponentView(ctx, s, ref, kind, service, validate)
	if err != nil {
		return zero, ui.Component{}, "", err
	}
	document, err := managedUIDocument(snapshot.document)
	if err != nil {
		return zero, ui.Component{}, "", agent.ErrStorage
	}
	return view, document.Components[snapshot.index], snapshot.graph, nil
}

type componentViewReceipts struct {
	planReceipt, cardsReceipt, tableReceipt, chartReceipt, formViewReceipt sql.NullString
}

func (v componentViewReceipts) bind(document, ref string, components []ui.Component) error {
	if err := bindComponentViewRefs(document, ref, components, v.planReceipt, validPlanViews); err != nil {
		return err
	}
	if err := bindComponentViewRefs(document, ref, components, v.cardsReceipt, validCardsViews); err != nil {
		return err
	}
	if err := bindComponentViewRefs(document, ref, components, v.tableReceipt, validTableViews); err != nil {
		return err
	}
	if err := bindComponentViewRefs(document, ref, components, v.chartReceipt, validChartViews); err != nil {
		return err
	}
	return bindComponentViewRefs(document, ref, components, v.formViewReceipt, validFormViews)
}

func decodeComponentViews[V any](document, raw string, validate func(string, contract.ComponentViews[V]) error) ([]V, error) {
	var result contract.ComponentViews[V]
	if rsiplugin.DecodeResult([]byte(raw), &result) != nil || validate(document, result) != nil {
		return nil, agent.ErrStorage
	}
	return result.Views, nil
}

func bindComponentViewRefs[V indexedView](document, ref string, components []ui.Component, receipt sql.NullString, validate func(string, contract.ComponentViews[V]) error) error {
	if !receipt.Valid {
		return nil
	}
	views, err := decodeComponentViews(document, receipt.String, validate)
	if err != nil {
		return err
	}
	for _, view := range views {
		index := view.ComponentIndex()
		if index < 0 || index >= len(components) {
			return agent.ErrStorage
		}
		components[index].ViewRef = ref + "#" + strconv.Itoa(index)
	}
	return nil
}
