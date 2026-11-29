package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/terminalinterface"
)

func main() {
	entrypoint.Run(terminalinterface.Plugin(), nil)
}
