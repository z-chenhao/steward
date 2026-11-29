package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/audiotranscript"
)

func main() {
	entrypoint.Run(audiotranscript.Handlers(), nil)
}
