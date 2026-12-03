package app

import (
	"context"

	"github.com/z-chenhao/assistant/internal/agent"
	"github.com/z-chenhao/assistant/internal/task"
)

func (a *App) TaskBranchAvailable(ctx context.Context) bool {
	return a.store.TaskBranchAvailable(ctx)
}

func (a *App) BranchTask(ctx context.Context, source task.BranchSource, key string) (string, error) {
	return a.runtimeRuns().BranchTask(ctx, source, key)
}

func (a *App) ContinueTaskBranch(ctx context.Context, ref, key, text string) error {
	if !a.Actor(nil).Ready(ctx) {
		return agent.ErrSetup
	}
	return a.runtimeRuns().ContinueTaskBranch(ctx, ref, key, text)
}
