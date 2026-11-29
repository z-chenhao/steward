package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/taskcontrol"
)

func main() {
	entrypoint.Run(taskcontrol.Plugin(), nil)
}
