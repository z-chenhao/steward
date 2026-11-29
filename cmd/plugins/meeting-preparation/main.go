package main

import (
	"os"

	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/meetingprep"
)

func main() {
	entrypoint.Run(meetingprep.Handlers(), os.Stderr)
}
