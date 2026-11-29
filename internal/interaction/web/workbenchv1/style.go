package workbenchv1

import _ "embed"

//go:embed workbench.css
var stylesheet string

// Stylesheet returns the original passive Workbench stylesheet bytes.
func Stylesheet() string { return stylesheet }
