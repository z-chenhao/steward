package modelconnections

import (
	"github.com/z-chenhao/assistant/internal/plugin/modelconnections/contract"
	"github.com/z-chenhao/assistant/internal/plugin/modelconnections/legacyv1"
)

func projectBrowserMenu(f contract.BrowserFacts) []contract.ChoiceRef {
	return legacyv1.BrowserOrder(f)
}
