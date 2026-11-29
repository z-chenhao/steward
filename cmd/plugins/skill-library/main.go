package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/skilllibrary"
)

func main() {
	entrypoint.Run(skilllibrary.Plugin(), nil)
}
