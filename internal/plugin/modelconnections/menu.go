package modelconnections

import (
	"context"

	"github.com/z-chenhao/assistant/internal/plugin/modelconnections/contract"
	"github.com/z-chenhao/assistant/internal/plugin/modelconnections/legacyv1"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func Plugin() rsiplugin.Handlers {
	return rsiplugin.Handlers{PluginID: contract.PluginID, Version: "1.1.0", Services: map[string]func(context.Context, rsiplugin.Call) (rsiplugin.Result, error){
		contract.Picker: func(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
			var in struct{}
			if err := rsiplugin.Decode(call.Input, &in); err != nil {
				return rsiplugin.Result{}, err
			}
			return rsiplugin.JSONResult(ctx, ProjectPicker())
		},
		contract.ConnectionPolicy: func(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
			var facts contract.ConnectionFacts
			if err := rsiplugin.Decode(call.Input, &facts); err != nil {
				return rsiplugin.Result{}, err
			}
			return rsiplugin.JSONResult(ctx, legacyv1.Connection(facts))
		},
		contract.Settings: func(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
			var facts contract.SettingsFacts
			if err := rsiplugin.Decode(call.Input, &facts); err != nil {
				return rsiplugin.Result{}, err
			}
			return rsiplugin.JSONResult(ctx, ProjectSettings(facts))
		},
		contract.Menu: func(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
			var facts contract.Facts
			if err := rsiplugin.Decode(call.Input, &facts); err != nil {
				return rsiplugin.Result{}, err
			}
			return rsiplugin.JSONResult(ctx, ProjectMenu(facts))
		},
	}}
}

// ProjectMenu owns the existing menu policy. It receives no credentials, URLs,
// provider operations, configuration versions or activation authority.
func ProjectMenu(f contract.Facts) contract.Projection {
	if f.Browser != nil {
		order := projectBrowserMenu(*f.Browser)
		return contract.Projection{Choices: []contract.Choice{}, Order: &order}
	}
	return legacyv1.Menu(f)
}
