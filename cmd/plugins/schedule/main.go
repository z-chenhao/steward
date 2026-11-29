package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/schedule"
)

func main() {
	entrypoint.Run(schedule.Plugin(), nil)
}
