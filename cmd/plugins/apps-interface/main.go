package main

import (
	"os"

	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/appsinterface"
)

func main() {
	entrypoint.Run(appsinterface.Handlers(), os.Stderr)
}
