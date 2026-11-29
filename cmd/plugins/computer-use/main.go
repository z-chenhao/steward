package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/computeruse"
)

func main() {
	entrypoint.Run(computeruse.Plugin(), nil)
}
