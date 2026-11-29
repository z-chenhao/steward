package web

import appsarch "github.com/z-chenhao/assistant/internal/plugin/appsinterface/legacyv1"

var appStyleSlots = passiveStyleSlots(originalStyleValues(appsarch.Stylesheet(), appStyleCondition, 256))
