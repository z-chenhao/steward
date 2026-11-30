package task

import (
	"encoding/hex"
	"strings"
)

type Branch struct {
	Source *BranchSource
}

type BranchSource struct {
	TaskRef  string `json:"task_ref"`
	Sequence int64  `json:"sequence"`
}

func (s BranchSource) Valid() bool { return ValidRef(s.TaskRef) && s.Sequence > 0 }

func ValidBranchRequestKey(key string) bool {
	if len(key) != 32 {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

const BranchInstructionLimit = 16384

func ValidBranchInstruction(text string) bool {
	return len(text) <= BranchInstructionLimit && strings.TrimSpace(text) != "" && !strings.ContainsRune(text, 0)
}
