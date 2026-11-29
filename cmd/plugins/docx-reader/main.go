package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/docxreader"
)

func main() {
	entrypoint.Run(docxreader.Plugin(), nil)
}
