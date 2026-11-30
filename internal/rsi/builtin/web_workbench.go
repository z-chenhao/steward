package builtin

import (
	_ "embed"
	"encoding/json"

	"github.com/z-chenhao/assistant/internal/rsi"
)

// Owner expectation retains the captured v1 structure and the reviewed schedule timezone fields.
//
//go:embed web-workbench-owner-v1.0.7.json
var webWorkbenchOwner []byte

// Owner expectation for the Task-context preview links, preserving prior artifacts.
//
//go:embed web-workbench-owner-v1.0.8.json
var webWorkbenchRevisionOwner []byte

func webWorkbenchCases(version string) ([]rsi.Case, error) {
	raw := webWorkbenchOwner
	if version == "1.0.8" {
		raw = webWorkbenchRevisionOwner
	}
	var c rsi.Case
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	return []rsi.Case{c}, nil
}
