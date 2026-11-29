package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/referencepricing"
)

func main() {
	entrypoint.Run(referencepricing.Plugin(), nil)
}
