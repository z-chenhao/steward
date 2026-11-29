package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/z-chenhao/assistant/internal/delivery/ui"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

type uiViewContribution struct {
	table, service, input, field, component string
	validate                                func(string, []byte) error
}

const (
	uiPlanContribution = iota
	uiCardsContribution
	uiTableContribution
	uiChartContribution
	uiFormContribution
)

var uiViewContributions = [...]uiViewContribution{
	uiPlanContribution:  {"ui_plan_view_snapshot", contract.PlanViews, contract.PlanInput, "plans", "plan_visualization", validateUIView(validPlanViews)},
	uiCardsContribution: {"ui_cards_view_snapshot", contract.CardsViews, contract.CardsInput, "cards", "steward.cards", validateUIView(validCardsViews)},
	uiTableContribution: {"ui_table_view_snapshot", contract.TableViews, contract.TableInput, "tables", "Table", validateUIView(validTableViews)},
	uiChartContribution: {"ui_chart_view_snapshot", contract.ChartViews, contract.ChartInput, "charts", "", validateUIView(validChartViews)},
	uiFormContribution:  {"ui_form_view_snapshot", contract.FormViews, contract.FormViewInput, "forms", "steward.form", validateUIView(validFormViews)},
}

func validateUIView[R any](validate func(string, R) error) func(string, []byte) error {
	return func(document string, raw []byte) error {
		var result R
		if err := rsiplugin.DecodeResult(raw, &result); err != nil {
			return err
		}
		return validate(document, result)
	}
}

func (v uiViewContribution) read(ctx context.Context, h rsi.Host, graph string, owner rsiplugin.Binding, document string, components []ui.Component) (json.RawMessage, error) {
	binding, err := h.ServiceInstance(ctx, graph, v.service)
	if err != nil {
		return nil, err
	}
	if binding.InstanceID != owner.InstanceID || binding.PackageDigest != owner.PackageDigest {
		return nil, rsi.ErrInvalid
	}

	raw, err := v.readFacts(ctx, h, graph, v.facts(components))
	if err != nil {
		return nil, err
	}
	if err = v.validate(document, raw); err != nil {
		return nil, err
	}
	return raw, nil
}

type uiViewFact struct {
	Component int             `json:"component"`
	Name      string          `json:"name,omitempty"`
	Props     json.RawMessage `json:"props"`
}

func (v uiViewContribution) facts(components []ui.Component) []uiViewFact {
	facts := []uiViewFact{}
	chart := v.service == contract.ChartViews
	for i, c := range components {
		if chart && !isChartComponent(c.Name) || !chart && c.Name != v.component {
			continue
		}
		entry := uiViewFact{Component: i, Props: c.Props}
		if chart || v.service == contract.FormViews {
			entry.Name = c.Name
		}
		facts = append(facts, entry)
	}
	return facts
}

// Draft and accepted views send the same projection facts over the read service.
func (v uiViewContribution) readFacts(ctx context.Context, h rsi.Host, graph string, facts []uiViewFact) (json.RawMessage, error) {
	input, err := json.Marshal(map[string][]uiViewFact{v.field: facts})
	if err != nil {
		return nil, err
	}
	return h.ReadService(ctx, graph, v.service, []byte(`{}`), []rsi.InputData{{ID: v.input, Data: input}})
}

func (v uiViewContribution) recover(ctx context.Context, tx *sql.Tx, invocation, runID, document string) error {
	var receipt string
	err := tx.QueryRowContext(ctx, `SELECT p.result_json FROM `+v.table+` p
		JOIN ui_widget w USING(invocation_id) JOIN rsi_run b USING(run_id)
		WHERE p.invocation_id=? AND w.run_id=? AND p.graph_revision=b.graph_revision`, invocation, runID).Scan(&receipt)
	if err != nil {
		return err
	}
	return v.validate(document, []byte(receipt))
}
