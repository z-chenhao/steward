package web

import (
	"strings"

	"github.com/z-chenhao/assistant/internal/interaction/web/workbenchv1"
)

var workbenchStyleSlots, workbenchStyleOriginalValues = originalWorkbenchStylePermissions()

func originalWorkbenchStylePermissions() (map[string]string, map[string]map[string]bool) {
	declarations := originalStyleValues(normalizeWorkbenchStylesheet(workbenchv1.Stylesheet()), workbenchStyleCondition, workbenchStyleMaxRules)
	slots := passiveStyleSlots(declarations)
	slots[".task-table tr[data-execution-row]:hover"] += " background "
	slots[".execution-file"] += " border-bottom "

	values := make(map[string]map[string]bool)
	for key, choices := range declarations {
		_, property, _ := strings.Cut(key, " / ")
		if values[property] == nil {
			values[property] = make(map[string]bool)
		}
		for _, value := range strings.Split(choices, "|") {
			values[property][value] = true
		}
	}
	values["background"]["var(--background)"] = true
	values["scroll-margin-top"]["176px"] = true
	// The original validator handles these declarations through its separate
	// value rules. They are not permitted across all slots for the property.
	delete(values["background"], "var(--surface-workspace)")
	delete(values["margin-top"], "20px")
	delete(values["max-height"], "280px")
	delete(values["max-height"], "420px")
	delete(values["object-fit"], "contain")
	delete(values["flex-basis"], "100%")
	delete(values["padding-inline"], "0")
	return slots, values
}
