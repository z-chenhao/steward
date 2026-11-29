package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/codingworkspace"
)

func main() {
	entrypoint.Run(codingworkspace.Plugin(), nil)
}
