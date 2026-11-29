package appsinterface

import (
	"github.com/z-chenhao/assistant/internal/plugin/appsinterface/contract"
	"github.com/z-chenhao/assistant/internal/plugin/appsinterface/legacyv1"
)

func composition() contract.Composition { return legacyv1.Composition() }
