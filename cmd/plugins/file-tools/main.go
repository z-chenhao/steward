package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/filetools"
)

func main() {
	entrypoint.Run(filetools.Plugin(), nil)
}
