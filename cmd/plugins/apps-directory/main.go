package main

import (
	"os"

	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/appsdirectory"
)

func main() {
	entrypoint.Run(appsdirectory.Handlers(), os.Stderr)
}
