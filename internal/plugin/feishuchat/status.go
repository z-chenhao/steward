package feishuchat

import (
	"context"
	"github.com/z-chenhao/assistant/internal/plugin/feishuchat/contract"
	"github.com/z-chenhao/assistant/internal/plugin/feishuchat/legacyv1"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func ProjectStatus(f contract.StatusFacts) contract.StatusProjection {
	return legacyv1.ProjectStatus(f)
}

func Plugin() rsiplugin.Handlers {
	return rsiplugin.Handlers{PluginID: contract.PluginID, Version: "1.0.0", Services: map[string]func(context.Context, rsiplugin.Call) (rsiplugin.Result, error){contract.Card: func(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
		var facts contract.CardFacts
		if err := rsiplugin.Decode(call.Input, &facts); err != nil {
			return rsiplugin.Result{}, err
		}
		return rsiplugin.JSONResult(ctx, legacyv1.ProjectCard(facts))
	}, contract.Status: func(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
		var facts contract.StatusFacts
		if err := rsiplugin.Decode(call.Input, &facts); err != nil {
			return rsiplugin.Result{}, err
		}
		return rsiplugin.JSONResult(ctx, ProjectStatus(facts))
	}}}
}
