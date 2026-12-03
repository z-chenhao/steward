package task

import "github.com/z-chenhao/assistant/internal/conversation"

type ExecutionAttention string

const (
	ExecutionApproval ExecutionAttention = "approval"
	ExecutionInput    ExecutionAttention = "input"
	ExecutionReview   ExecutionAttention = "review"
	ExecutionUnknown  ExecutionAttention = "unknown"
	ExecutionFailed   ExecutionAttention = "failed"
)

// Execution is one dispatched Root, including historical epochs. It is a
// read-only owner view, separate from Task state and saved Automation intent.
type Execution struct {
	ID, TaskRef, Title, CompletionPolicy, Status, CreatedAt, UpdatedAt string
	Epoch                                                              int64
	NeedsAttention                                                     bool
	AttentionReason                                                    ExecutionAttention
}
type ExecutionList struct {
	Items []Execution
	Next  string
}
type ExecutionDetail struct {
	Execution
	Branch            *Branch
	ForkableSequences map[int64]bool
	Description       string
	ProgressSummary   string
	RecentRuns        []Execution
	Instructions      []Instruction
	Messages          []conversation.Message
}
