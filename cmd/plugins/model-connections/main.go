package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/modelconnections"
)

func main() {
	entrypoint.Run(modelconnections.Plugin(), nil)
}
