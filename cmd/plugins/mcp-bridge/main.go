package main

import (
	"os"

	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/mcpbridge"
)

func main() {
	entrypoint.Run(mcpbridge.Handlers(), os.Stderr)
}
