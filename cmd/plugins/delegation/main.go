package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/delegation"
)

func main() {
	entrypoint.Run(delegation.Plugin(), nil)
}
