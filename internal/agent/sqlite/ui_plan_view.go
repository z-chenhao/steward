package sqlite

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
)

func validPlanViews(document string, result contract.PlanViewsResult) error {
	w, err := managedUIDocument(document)
	if err != nil || result.ErrorCode != "" || result.Views == nil || len(result.Views) > 16 {
		return rsi.ErrInvalid
	}
	expected := map[int]bool{}
	for i, c := range w.Components {
		if c.Name == "plan_visualization" {
			expected[i] = true
		}
	}
	return validPlanViewSlots(expected, result)
}

func validPlanViewSlots(expected map[int]bool, result contract.PlanViewsResult) error {
	if result.ErrorCode != "" || result.Views == nil || len(result.Views) > 16 {
		return rsi.ErrInvalid
	}
	if len(result.Views) != len(expected) {
		return rsi.ErrInvalid
	}
	for _, v := range result.Views {
		if v.CompactMaxWidth < 1 || v.CompactMaxWidth > 4096 || !expected[v.Component] || v.HTML == "" || v.CSS == "" || len(v.HTML) > 512<<10 || len(v.CSS) > 16<<10 || !utf8.ValidString(v.HTML) || !utf8.ValidString(v.CSS) || strings.ContainsRune(v.HTML, 0) || strings.ContainsRune(v.CSS, 0) {
			return rsi.ErrInvalid
		}
		delete(expected, v.Component)
	}
	return nil
}

// WebPlanViewSource reads a delivered, account-owned component's accepted pure
// output. No candidate, active selection, credential or arbitrary path is read.
func (s *Store) WebPlanViewSource(ctx context.Context, ref string) (contract.PlanView, string, error) {
	snapshot, err := s.loadComponentViewSnapshot(ctx, ref, "plan", contract.PlanViews)
	if err != nil {
		return contract.PlanView{}, "", err
	}
	views, err := decodeComponentViews(snapshot.document, snapshot.result, validPlanViews)
	if err != nil {
		return contract.PlanView{}, "", agent.ErrStorage
	}
	for _, view := range views {
		if view.Component == snapshot.index {
			return view, snapshot.graph, nil
		}
	}
	return contract.PlanView{}, "", agent.ErrNotFound
}

// NULL is an explicit historical boundary. Empty managed receipts are corrupt,
// not a reason to render the current native implementation.
const uiPlanColumn = `CASE WHEN EXISTS(SELECT 1 FROM rsi_run r,json_each(r.managed_services_json) s WHERE r.run_id=w.run_id AND s.value='steward.ui-plan-view/1') THEN coalesce((SELECT p.result_json FROM ui_plan_view_snapshot p JOIN rsi_run b ON b.run_id=w.run_id WHERE p.invocation_id=w.invocation_id AND p.graph_revision=b.graph_revision),'') ELSE NULL END`
