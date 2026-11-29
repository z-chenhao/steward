package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/intelligentui"
)

func main() {
	entrypoint.Run(intelligentui.Plugin(), nil)
}
