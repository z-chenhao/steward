package taskbranch

import (
	"context"

	"github.com/z-chenhao/assistant/internal/plugin/taskbranch/contract"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func Plugin() rsiplugin.Handlers {
	return rsiplugin.Handlers{
		PluginID: contract.PluginID,
		Version:  "1.0.0",
		Services: map[string]func(context.Context, rsiplugin.Call) (rsiplugin.Result, error){
			contract.Service: func(ctx context.Context, c rsiplugin.Call) (rsiplugin.Result, error) {
				var facts contract.Facts
				if err := rsiplugin.DecodeInput(c.Input, &facts); err != nil {
					return rsiplugin.Result{}, err
				}
				return rsiplugin.JSONResult(ctx, contract.Plan{Title: "Branched task", SeedBytes: min(facts.TextBytes, 4096)})
			},
		},
	}
}
