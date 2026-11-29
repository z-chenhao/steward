package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/webworkbench"
)

func main() {
	entrypoint.Run(webworkbench.Plugin(), nil)
}
