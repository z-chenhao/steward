package codemodepolicy

import "github.com/z-chenhao/assistant/internal/tool/codemode/schemav1"

func inputType(value any) string { return schemav1.InputType(value) }
