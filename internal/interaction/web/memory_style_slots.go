package web

import memoryarch "github.com/z-chenhao/assistant/internal/plugin/memoryinspector/legacyv1"

var memoryStyleSlots = originalMemoryStyleSlots()

func originalMemoryStyleSlots() map[string]string {
	slots := passiveStyleSlots(originalStyleValues(memoryarch.Stylesheet(), memoryStyleCondition, 256))
	const source = ".memory-source>a.memory-select"
	// The original property contract also permits the grouped selectors alone.
	slots[".memory-source-label"] = slots[source+",.memory-source-label"]
	slots[source] += slots[".memory-source-label"]
	const tree = ".memory-workbench .obs-tree-pane"
	const detail = ".memory-workbench .obs-detail-pane"
	slots[tree] = slots[tree+","+detail]
	slots[detail] = slots[tree]
	return slots
}
