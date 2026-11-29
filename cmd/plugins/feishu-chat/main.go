package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/feishuchat"
)

func main() {
	entrypoint.Run(feishuchat.Plugin(), nil)
}
