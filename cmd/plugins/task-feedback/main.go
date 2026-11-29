package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/taskfeedback"
)

func main() {
	entrypoint.Run(taskfeedback.Plugin(), nil)
}
