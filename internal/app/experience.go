package app

import (
	"context"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/skill"
)

func (a *App) ReviewExperience(ctx context.Context, q skill.ReviewRequest) (map[string]any, error) {
	var cfg skill.Config
	if a.skillConfig != nil {
		cfg = *a.skillConfig
	} else {
		switch q.Operation {
		case "list", "view", "reject", "verify", "start_verification":
		default:
			return nil, agent.ErrNotFound
		}
	}
	if q.Operation == "start_verification" {
		return a.runtimeRuns().ReviewExperience(ctx, cfg, q)
	}
	runs := a.store.Runs(a.history, nil)
	runs.ConfigurePlugins(a.Plugins().Catalog)
	return runs.ReviewExperience(ctx, cfg, q)
}
