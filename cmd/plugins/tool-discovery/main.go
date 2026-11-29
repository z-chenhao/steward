package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/tooldiscovery"
)

func main() {
	entrypoint.Run(tooldiscovery.Plugin(), nil)
}
