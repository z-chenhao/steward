package legacyv1

import _ "embed"

//go:embed memory.css
var memoryStylesheetSource string

// Stylesheet returns the original bytes for historical reads and package versions that adopt them.
func Stylesheet() string { return memoryStylesheetSource }
