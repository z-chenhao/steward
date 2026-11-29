package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/capabilityforms"
)

func main() {
	entrypoint.Run(capabilityforms.Plugin(), nil)
}
