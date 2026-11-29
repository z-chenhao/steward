package modelconnections

import (
	_ "embed"
	"github.com/z-chenhao/assistant/internal/plugin/modelconnections/contract"
	"github.com/z-chenhao/assistant/internal/plugin/modelconnections/legacyv1"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

//go:embed view/models.html
var modelViewSource string

//go:embed view/copy.json
var modelCopySource string

func ProjectSettings(f contract.SettingsFacts) contract.SettingsProjection {
	out := legacyv1.Settings(f)
	if f.WithView {
		out.Copy = &contract.View{Resource: contract.CopyResource, Digest: rsiplugin.FileDigest([]byte(modelCopySource)), Source: modelCopySource}
		out.View = &contract.View{Resource: contract.ViewResource, Digest: rsiplugin.FileDigest([]byte(modelViewSource)), Source: modelViewSource}
	}
	return out
}
