package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/githubfollowup"
)

func main() {
	entrypoint.Run(githubfollowup.Plugin(), nil)
}
