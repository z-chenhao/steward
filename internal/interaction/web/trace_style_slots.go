package web

import "strings"

var traceStyleValues = originalTraceStyleValues()
var traceStyleSlots = passiveStyleSlots(traceStyleValues)

func originalTraceStyleValues() map[string]string {
	values := originalStyleValues(traceStyleNormalization.Replace(originalTraceStylesheet), traceStyleCondition, 256)
	for key := range values {
		selector, _, _ := strings.Cut(key, " / ")
		switch selector {
		case ".obs-activity-bucket>span:first-child",
			".obs-activity-bucket:hover>span:first-child,.obs-activity-bucket:focus-visible>span:first-child":
			// The original span bars are absent from the managed SVG slots.
			delete(values, key)
		}
	}
	values[".obs-tree-guides>span / width"] += "|16px"
	values[".obs-tree-pane / --timeline-width"] += "|48%"
	return values
}
