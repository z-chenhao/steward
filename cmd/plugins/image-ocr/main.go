package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/imageocr"
)

func main() {
	entrypoint.Run(imageocr.Plugin(), nil)
}
