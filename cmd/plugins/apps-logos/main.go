package main

import (
	"os"

	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/appslogos"
)

func main() {
	entrypoint.Run(appslogos.Handlers(), os.Stderr)
}
