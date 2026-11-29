package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/recallpolicy"
)

func main() {
	entrypoint.Run(recallpolicy.Plugin(), nil)
}
