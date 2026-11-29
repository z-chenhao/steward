package main

import (
	"os"

	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/appsaccounts"
)

func main() {
	entrypoint.Run(appsaccounts.Handlers(), os.Stderr)
}
