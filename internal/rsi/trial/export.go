package trial

import (
	"context"
	"os"
	"path/filepath"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func exportCandidate(ctx context.Context, parent string, source rsi.Catalog, observed rsi.ResolvedGraph) (string, error) {
	parent, err := filepath.Abs(parent)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parent, "steward-trial-")
	if err != nil {
		return "", err
	}
	published := false
	defer func() {
		if !published {
			os.RemoveAll(dir)
		}
	}()
	stage := rsi.Catalog{Root: filepath.Join(dir, ".candidate")}
	digest := observed.Graph.Bindings[0].PackageDigest
	pkg, err := stage.Install(ctx, source.Path(digest))
	if err != nil {
		return "", err
	}
	if pkg.Digest != digest {
		return "", rsi.ErrConflict
	}
	resolved, err := stage.Resolve(observed.Graph)
	if err != nil {
		return "", err
	}
	if resolved.Revision != observed.Revision {
		return "", rsi.ErrConflict
	}
	graph, err := rsiplugin.Canonical(observed.Graph)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(stage.Root, "graph.json"), graph, 0600); err != nil {
		return "", err
	}
	if err := os.Rename(stage.Path(digest), filepath.Join(stage.Root, "package")); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	output := filepath.Join(dir, "candidate")
	if err := os.Rename(stage.Root, output); err != nil {
		return "", err
	}
	published = true
	return output, nil
}
