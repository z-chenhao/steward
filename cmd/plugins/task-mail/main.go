package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/taskmail"
)

func main() {
	entrypoint.Run(taskmail.Plugin(), nil)
}
