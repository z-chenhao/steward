package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/taskbranch"
)

func main() {
	entrypoint.Run(taskbranch.Plugin(), nil)
}
