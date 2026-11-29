package sqlite

import (
	"context"
	"database/sql"
	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/delivery/ui"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
	"strconv"
	"strings"
	"unicode/utf8"
)

func isChartComponent(name string) bool {
	switch name {
	case "barChart", "pieChart", "steward.lineChart", "steward.scatterChart":
		return true
	}
	return false
}

// Host accepts only a complete contribution for the original chart slots.
// No chart policy, ref, model context or execution authority is supplied here.
func validChartViews(document string, result contract.ChartViewsResult) error {
	w, err := managedUIDocument(document)
	if err != nil || result.ErrorCode != "" || result.Views == nil || len(result.Views) > 16 {
		return rsi.ErrInvalid
	}
	expected := map[int]bool{}
	for i, c := range w.Components {
		if isChartComponent(c.Name) {
			expected[i] = true
		}
	}
	if len(expected) != len(result.Views) {
		return rsi.ErrInvalid
	}
	for _, view := range result.Views {
		if !expected[view.Component] || view.Worker == "" || len(view.Worker) > 16<<10 || !utf8.ValidString(view.Worker) || strings.ContainsRune(view.Worker, 0) {
			return rsi.ErrInvalid
		}
		for _, text := range []struct {
			value string
			limit int
		}{{view.Title, 300}, {view.Description, 2000}, {view.Unit, 64}} {
			if !utf8.ValidString(text.value) || utf8.RuneCountInString(text.value) > text.limit {
				return rsi.ErrInvalid
			}
		}
		for _, column := range view.Columns {
			if !utf8.ValidString(column.Header) || utf8.RuneCountInString(column.Header) > 300 {
				return rsi.ErrInvalid
			}
		}
		if _, err := chartExportFacts(w.Components[view.Component], view, []int{}); err != nil {
			return rsi.ErrInvalid
		}
		delete(expected, view.Component)
	}
	return nil
}

func (s *Store) WebChartViewSource(ctx context.Context, ref string) (contract.ChartView, ui.Component, string, error) {
	snapshot, err := s.loadComponentViewSnapshot(ctx, ref, "chart", contract.ChartViews)
	if err != nil {
		return contract.ChartView{}, ui.Component{}, "", err
	}
	var result contract.ChartViewsResult
	if err = rsiplugin.DecodeResult([]byte(snapshot.result), &result); err != nil {
		return contract.ChartView{}, ui.Component{}, "", agent.ErrStorage
	}
	if err = validChartViews(snapshot.document, result); err != nil {
		return contract.ChartView{}, ui.Component{}, "", agent.ErrStorage
	}
	for _, view := range result.Views {
		if view.Component == snapshot.index {
			w, err := managedUIDocument(snapshot.document)
			if err != nil {
				return contract.ChartView{}, ui.Component{}, "", agent.ErrStorage
			}
			return view, w.Components[snapshot.index], snapshot.graph, nil
		}
	}
	return contract.ChartView{}, ui.Component{}, "", agent.ErrNotFound
}

const uiChartColumn = `CASE WHEN EXISTS(SELECT 1 FROM rsi_run r,json_each(r.managed_services_json) s WHERE r.run_id=w.run_id AND s.value='steward.ui-chart-view/1') THEN coalesce((SELECT p.result_json FROM ui_chart_view_snapshot p JOIN rsi_run b ON b.run_id=w.run_id WHERE p.invocation_id=w.invocation_id AND p.graph_revision=b.graph_revision),'') ELSE NULL END`

func bindChartViewRefs(document, ref string, components []ui.Component, receipt sql.NullString) error {
	if !receipt.Valid {
		return nil
	}
	var result contract.ChartViewsResult
	if rsiplugin.DecodeResult([]byte(receipt.String), &result) != nil || validChartViews(document, result) != nil {
		return agent.ErrStorage
	}
	for _, view := range result.Views {
		if view.Component >= len(components) {
			return agent.ErrStorage
		}
		components[view.Component].ViewRef = ref + "#" + strconv.Itoa(view.Component)
	}
	return nil
}
