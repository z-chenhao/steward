package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/traceinspector"
)

func main() {
	entrypoint.Run(traceinspector.Plugin(), nil)
}
