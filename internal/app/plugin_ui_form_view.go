package app

import (
	"context"
	"github.com/z-chenhao/assistant/internal/delivery/ui"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
)

// Only the original accepted policy/facts are read; this path never executes a
// plugin or chooses a current version. Re-read after package I/O preserves the
// same revocation boundary used by other frozen UI contributions.
func (a *App) WebFormView(ctx context.Context, ref string) (ui.FormView, error) {
	accepted, _, err := readFrozenViewFacts(ctx, a, ref, contract.FormViews, a.store.WebFormViewSource, contract.FormContract)
	if err != nil {
		return ui.FormView{}, err
	}
	return ui.FormDisplay(accepted), nil
}
