package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/artifactworkbench"
)

func main() {
	entrypoint.Run(artifactworkbench.Plugin(), nil)
}
