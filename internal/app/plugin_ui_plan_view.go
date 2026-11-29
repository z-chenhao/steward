package app

import (
	"context"

	"github.com/z-chenhao/assistant/internal/delivery/ui"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
)

// WebPlanView is a read of an already accepted view under its original graph.
// It never runs a candidate or consults the current owner selection.
func (a *App) WebPlanView(ctx context.Context, ref string) (ui.PlanView, error) {
	accepted, styles, err := readStyledView(ctx, a, ref, contract.PlanViews, a.store.WebPlanViewSource, func(x, y contract.PlanView) bool { return x == y }, nil)
	if err != nil {
		return ui.PlanView{}, err
	}
	return ui.PlanView{HTML: accepted.HTML, CSS: accepted.CSS, Styles: styles, CompactMaxWidth: accepted.CompactMaxWidth}, nil
}
