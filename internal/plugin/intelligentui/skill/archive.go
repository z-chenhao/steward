// Package skillfiles embeds the original Intelligent UI Skill resources.
package skillfiles

import (
	"embed"
	"io/fs"
)

//go:embed intelligent_ui
var archive embed.FS

// LegacyV1 serves the original resources to historical Host readers.
func LegacyV1() fs.FS { return archive }
