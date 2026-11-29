package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/contextcompact"
)

func main() {
	entrypoint.Run(contextcompact.Plugin(), nil)
}
