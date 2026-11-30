package main

import (
	"os"

	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/dailybrief"
)

func main() {
	entrypoint.Run(dailybrief.Handlers(), os.Stderr)
}
