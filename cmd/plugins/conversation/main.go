package main

import (
	"github.com/z-chenhao/assistant/cmd/plugins/internal/entrypoint"
	"github.com/z-chenhao/assistant/internal/plugin/conversation"
)

func main() {
	entrypoint.Run(conversation.Plugin(), nil)
}
