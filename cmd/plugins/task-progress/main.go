package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/taskprogress"
)

func main() {
	entrypoint.Run(taskprogress.Plugin(), nil)
}
