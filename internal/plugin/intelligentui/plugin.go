package intelligentui

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/z-chenhao/assistant/internal/delivery/uidocv1"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui/contract"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func Plugin() rsiplugin.Handlers {
	return rsiplugin.Handlers{PluginID: contract.PluginID, Version: "1.27.0", Services: map[string]func(context.Context, rsiplugin.Call) (rsiplugin.Result, error){contract.Normalize: normalize, contract.PreviewContract: preview, contract.FormContract: form, contract.PlanViews: planViews, contract.CardsViews: cardsViews, contract.TableViews: tableViews, contract.ChartViews: chartViews, contract.FormViews: formViews, contract.DefinitionContract: definition}}
}

// Normalize executes the actual catalog and normalization policy in the plugin.
// Reference identities, Main authorization and durable publication stay in Host.
func Normalize(raw string) contract.Result {
	widget, ok := ParseWidget(raw)
	if !ok {
		return contract.Result{ErrorCode: "INVALID_ARGUMENT"}
	}
	data, err := json.Marshal(widget)
	if err != nil {
		return contract.Result{ErrorCode: "INVALID_ARGUMENT"}
	}
	text := make([]string, len(widget.Components))
	for i, c := range widget.Components {
		if c.Name == "generateSandboxedUi" {
			text[i] = widget.Fallback
		} else {
			text[i] = uidocv1.ComponentSummary(c.Name, c.Props)
		}
	}
	return contract.Result{DocumentJSON: string(data), Readable: widget.Readable(), ComponentText: text, MeetingViews: meetingViews(widget.Components), ActionViews: actionViews(widget.Components)}
}

func readUIEmptyRequest(ctx context.Context, call rsiplugin.Call, id string, limit int64, diagnostic string) ([]byte, error) {
	var request struct{}
	if err := rsiplugin.Decode(call.Input, &request); err != nil {
		return nil, err
	}
	return readBoundedUIFacts(ctx, call.Inputs, id, limit, diagnostic)
}

func readBoundedUIFacts(ctx context.Context, inputs []rsiplugin.Input, id string, limit int64, diagnostic string) ([]byte, error) {
	if len(inputs) != 1 || inputs[0].ID != id || inputs[0].Size < 0 || inputs[0].Size > limit {
		return nil, errors.New(diagnostic)
	}
	return rsiplugin.ReadInput(ctx, inputs[0])
}

func normalize(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
	data, err := readUIEmptyRequest(ctx, call, contract.DocumentInput, 128<<10, "invalid UI document input")
	if err != nil {
		return rsiplugin.Result{}, err
	}
	return rsiplugin.JSONResult(ctx, Normalize(string(data)))
}

func preview(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
	data, err := readUIEmptyRequest(ctx, call, contract.DocumentInput, 128<<10, "invalid UI preview input")
	if err != nil {
		return rsiplugin.Result{}, err
	}
	value, ok := ParsePreview(string(data))
	out := contract.PreviewResult{Valid: ok}
	if ok {
		encoded, err := json.Marshal(value)
		if err != nil {
			return rsiplugin.Result{}, err
		}
		out.PreviewJSON = string(encoded)
	}
	return rsiplugin.JSONResult(ctx, out)
}

func form(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
	var request struct {
		InputID string `json:"input_id"`
	}
	if err := rsiplugin.Decode(call.Input, &request); err != nil {
		return rsiplugin.Result{}, err
	}
	const diagnostic = "invalid UI form input"
	if request.InputID != contract.FormInput {
		return rsiplugin.Result{}, errors.New(diagnostic)
	}
	data, err := readBoundedUIFacts(ctx, call.Inputs, contract.FormInput, 128<<10, diagnostic)
	if err != nil {
		return rsiplugin.Result{}, err
	}
	var facts contract.FormFacts
	if err = rsiplugin.DecodeResult(data, &facts); err != nil {
		return rsiplugin.Result{}, err
	}
	return rsiplugin.JSONResult(ctx, FormAnswer(facts))
}
