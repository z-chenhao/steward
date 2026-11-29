package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/servicewatchdog"
)

func main() {
	entrypoint.Run(servicewatchdog.Plugin(), nil)
}
