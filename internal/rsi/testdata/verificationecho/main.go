package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func echo(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
	var input struct {
		Text string `json:"text"`
	}
	if err := rsiplugin.Decode(call.Input, &input); err != nil {
		return rsiplugin.Result{}, err
	}
	return rsiplugin.JSONResult(ctx, map[string]string{"text": strings.TrimSpace(input.Text)})
}

func main() {
	handlers := rsiplugin.Handlers{
		PluginID: "steward.test",
		Version:  "1.0.0",
		Services: map[string]func(context.Context, rsiplugin.Call) (rsiplugin.Result, error){"steward.echo/1": echo},
	}
	if err := rsiplugin.Serve(context.Background(), os.Stdin, os.Stdout, handlers); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
