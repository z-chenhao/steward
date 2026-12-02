package builtin

import (
	"encoding/json"

	"github.com/z-chenhao/assistant/internal/plugin/taskbranch/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
)

func taskBranchCases() []rsi.Case {
	return []rsi.Case{
		{InstanceID: "task-branch", Contract: contract.Service, Input: json.RawMessage(`{"text_bytes":12}`), Expected: json.RawMessage(`{"title":"Branched task","seed_bytes":12}`)},
		{InstanceID: "task-branch", Contract: contract.Service, Input: json.RawMessage(`{"text_bytes":8192}`), Expected: json.RawMessage(`{"title":"Branched task","seed_bytes":4096}`)},
	}
}
