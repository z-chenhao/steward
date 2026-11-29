package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/experiencelearning"
)

func main() {
	entrypoint.Run(experiencelearning.Plugin(), nil)
}
