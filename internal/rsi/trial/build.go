package trial

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

const recipeFile = "trial-recipe.json"

type Build struct {
	Template Source `json:"template"`
	Digest   string `json:"digest"`
}

type BuildReceipt struct {
	Template string `json:"template_digest"`
	Package  string `json:"package_digest"`
	Recipe   string `json:"recipe_digest"`
}

// The isolated generator supplies data for a fixed executable. Host copies
// only that executable and seals the one bounded recipe into a private package.
func buildCandidate(ctx context.Context, catalog rsi.Catalog, approved Build, recipe json.RawMessage) (Source, BuildReceipt, error) {
	if len(recipe) == 0 || len(recipe) > 64<<10 {
		return Source{}, BuildReceipt{}, rsi.ErrInvalid
	}
	data, err := rsiplugin.Canonical(recipe)
	if err != nil || len(data) > 64<<10 {
		return Source{}, BuildReceipt{}, rsi.ErrInvalid
	}
	template, err := catalog.Install(ctx, approved.Template.Directory)
	if err != nil {
		return Source{}, BuildReceipt{}, err
	}
	manifest := template.Manifest
	if template.Digest != approved.Template.Digest || manifest.Runtime.Entry != "plugin" || len(manifest.Files) != 1 || len(manifest.Resources) != 0 {
		return Source{}, BuildReceipt{}, rsi.ErrInvalid
	}
	code, err := catalog.ReadDeclaredFile(template, manifest.Runtime.Entry, manifest.Files[0].Digest, 32<<20)
	if err != nil {
		return Source{}, BuildReceipt{}, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(catalog.Root), "trial-build-")
	if err != nil {
		return Source{}, BuildReceipt{}, err
	}
	if err = os.WriteFile(filepath.Join(stage, manifest.Runtime.Entry), code, 0700); err != nil {
		return Source{}, BuildReceipt{}, err
	}
	if err = os.WriteFile(filepath.Join(stage, recipeFile), data, 0600); err != nil {
		return Source{}, BuildReceipt{}, err
	}
	manifest, err = rsi.Seal(stage, manifest)
	if err != nil {
		return Source{}, BuildReceipt{}, err
	}
	digest, err := rsiplugin.Digest("steward.rsi.package/1", manifest)
	if err != nil || digest != approved.Digest {
		return Source{}, BuildReceipt{}, rsi.ErrConflict
	}
	metadata, err := json.Marshal(manifest)
	if err != nil {
		return Source{}, BuildReceipt{}, err
	}
	if err = os.WriteFile(filepath.Join(stage, "steward.plugin.json"), metadata, 0600); err != nil {
		return Source{}, BuildReceipt{}, err
	}
	return Source{Directory: stage, Digest: digest}, BuildReceipt{
		Template: template.Digest, Package: digest, Recipe: rsiplugin.FileDigest(data),
	}, nil
}
