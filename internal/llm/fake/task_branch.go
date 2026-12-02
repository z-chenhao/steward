package fake

import (
	"encoding/json"
	"strings"

	"github.com/z-chenhao/assistant/internal/llm"
	"github.com/z-chenhao/assistant/internal/task"
)

func taskBranchReply(r llm.GenerationRequest) llm.GenerationResult {
	root := workerMessage(r.Messages[0])
	last := r.Messages[len(r.Messages)-1]
	if root {
		for _, message := range r.Messages {
			if message.Source != nil && message.Source.Kind == "task_branch_source" {
				return llm.GenerationResult{Text: "Branch work finished."}
			}
		}
		if last.Role == "tool" {
			return llm.GenerationResult{Text: "Observed effect result: " + last.Text}
		}
		if text, ok := strings.CutPrefix(last.Text, "Task instruction: "); ok {
			var plan json.RawMessage
			if json.NewDecoder(strings.NewReader(text)).Decode(&plan) == nil {
				return llm.GenerationResult{ToolCalls: []llm.ToolCall{{ID: "effect", Name: "mcp__fixture__send", Arguments: string(plan)}}}
			}
		}
	}
	if !root && last.Role == "user" && last.Origin == "" {
		if ref, text, ok := strings.Cut(strings.TrimPrefix(last.Text, "F078 append "), "\n"); ok && task.ValidRef(ref) {
			var plan json.RawMessage
			if json.NewDecoder(strings.NewReader(text)).Decode(&plan) == nil {
				raw, _ := json.Marshal(task.ManageRequest{Operation: "append", TaskRef: ref, Instruction: string(plan)})
				return llm.GenerationResult{ToolCalls: []llm.ToolCall{{ID: "append-original", Name: task.ManageName, Arguments: string(raw)}}}
			}
		}
	}
	return approvalReply(r)
}
