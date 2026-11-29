package main

import (
	"os"

	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/webaccess"
)

func main() {
	entrypoint.Run(webaccess.Handlers(), os.Stderr)
}
