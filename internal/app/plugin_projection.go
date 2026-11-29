package app

import (
	"context"
	"encoding/json"

	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

// Read and decode a passive projection under the caller's frozen graph.
func readPluginProjection[T any](ctx context.Context, host rsi.Host, revision, service string, input json.RawMessage, inputs []rsi.InputData) (T, error) {
	return decodePluginProjection[T](host.ReadService(ctx, revision, service, input, inputs))
}

func decodePluginProjection[T any](raw json.RawMessage, err error) (T, error) {
	var zero T
	if err != nil {
		return zero, err
	}
	var out T
	if err = rsiplugin.DecodeResult(raw, &out); err != nil {
		return zero, err
	}
	return out, nil
}
