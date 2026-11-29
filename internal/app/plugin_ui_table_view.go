package app

import (
	"context"
	"slices"

	"github.com/z-chenhao/assistant/internal/delivery/ui"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
)

// WebTableView reads accepted output and original resources. No candidate runs,
// and active selection never reinterprets a published historical component.
func (a *App) WebTableView(ctx context.Context, ref string) (ui.TableView, error) {
	accepted, styles, err := readStyledView(ctx, a, ref, contract.TableViews, a.store.WebTableViewSource, sameTableView, nil)
	if err != nil {
		return ui.TableView{}, err
	}
	contexts := make([]ui.TableSortContext, len(accepted.Contexts))
	for i, c := range accepted.Contexts {
		contexts[i] = ui.TableSortContext{Sort: c.Sort, Direction: c.Direction, Description: ui.TableDescription{Title: c.Description.Title, Sort: c.Description.Sort, Direction: c.Description.Direction}}
	}
	return ui.TableView{HTML: accepted.HTML, CSS: accepted.CSS, Worker: accepted.Worker, Styles: styles, CompactMaxWidth: accepted.CompactMaxWidth, Contexts: contexts}, nil
}

func sameTableView(accepted, current contract.TableView) bool {
	sameContexts := slices.EqualFunc(accepted.Contexts, current.Contexts, func(x, y contract.TableSortContext) bool {
		sameLabel := x.Description.Sort == nil && y.Description.Sort == nil || x.Description.Sort != nil && y.Description.Sort != nil && *x.Description.Sort == *y.Description.Sort
		return x.Sort == y.Sort && x.Direction == y.Direction && x.Description.Title == y.Description.Title && x.Description.Direction == y.Description.Direction && sameLabel
	})
	return accepted.Component == current.Component && accepted.HTML == current.HTML &&
		accepted.CSS == current.CSS && accepted.Worker == current.Worker &&
		accepted.CompactMaxWidth == current.CompactMaxWidth && sameContexts
}

// WebTableExport rechecks original facts after package/resource authorization.
// Selection changes cannot redirect a historical download to another version.
func (a *App) WebTableExport(ctx context.Context, ref string, rows []int) (ui.TableExport, error) {
	return exportFrozenView(ctx, a, ref, rows, a.store.WebTableExportSource, a.WebTableView)
}
