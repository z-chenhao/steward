package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/memorycurator"
)

func main() {
	entrypoint.Run(memorycurator.Plugin(), nil)
}
