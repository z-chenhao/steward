package main

import (
	"os"

	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/appsmethods"
)

func main() {
	entrypoint.Run(appsmethods.Handlers(), os.Stderr)
}
