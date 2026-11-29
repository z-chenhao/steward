package app

import (
	"context"
	"github.com/z-chenhao/assistant/internal/delivery/ui"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
)

// Only the original accepted policy/facts are read; this path never executes a
// plugin or chooses a current version. Re-read after package I/O preserves the
// same revocation boundary used by other frozen UI contributions.
func (a *App) WebChartView(ctx context.Context, ref string) (ui.ChartView, error) {
	accepted, facts, err := readFrozenViewFacts(ctx, a, ref, contract.ChartViews, a.store.WebChartViewSource)
	if err != nil {
		return ui.ChartView{}, err
	}
	return ui.ChartView{Title: accepted.Title, Description: accepted.Description, Unit: accepted.Unit, Worker: accepted.Worker, Name: facts.Name, Props: facts.Props}, nil
}

// Recheck accepted policy and original facts after package I/O, before release.
func (a *App) WebChartExport(ctx context.Context, ref string, rows []int) (ui.ChartExport, error) {
	return exportFrozenView(ctx, a, ref, rows, a.store.WebChartExportSource, a.WebChartView)
}
