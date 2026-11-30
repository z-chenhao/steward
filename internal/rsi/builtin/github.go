package builtin

import (
	"bytes"
	_ "embed"
	"encoding/json"

	"github.com/z-chenhao/assistant/internal/rsi"
)

// Original HTTP/preview captures and independent literal workflow expectations
// belong to the owner. They never read or execute a candidate to build answers.
//
//go:embed github-cases.json
var githubAcceptance []byte

//go:embed github-issue-comment-cases.json
var githubIssueCommentsAcceptance []byte

//go:embed github-pr-merge-cases.json
var githubPRMergeAcceptance []byte

func githubCases(version string) ([]rsi.Case, error) {
	var cases []rsi.Case
	err := json.Unmarshal(githubAcceptance, &cases)
	if err != nil || version != "1.0.2" && version != "1.0.3" && version != "1.0.4" {
		return cases, err
	}
	var comments []rsi.Case
	if err := json.Unmarshal(githubIssueCommentsAcceptance, &comments); err != nil {
		return nil, err
	}
	cases = append(cases, comments...)
	if version == "1.0.3" || version == "1.0.4" {
		for i := range cases {
			cases[i].Expected = bytes.Replace(cases[i].Expected, []byte(`"followup": {`), []byte(`"followup": {"report":"task_action",`), 1)
		}
	}
	if version == "1.0.4" {
		var merge []rsi.Case
		if err := json.Unmarshal(githubPRMergeAcceptance, &merge); err != nil {
			return nil, err
		}
		cases = append(cases, merge...)
	}
	return cases, nil
}
