package builtin

import (
	_ "embed"
	"encoding/json"
	"errors"
	"strings"

	"github.com/z-chenhao/assistant/internal/plugin/webworkbench/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

// Owner expectation retains the captured v1 structure and the reviewed schedule timezone fields.
//
//go:embed web-workbench-owner-v1.0.7.json
var webWorkbenchOwner []byte

//go:embed web-workbench-owner-v1.0.10.json
var webWorkbenchReleaseOwner []byte

func WebWorkbenchCase(version string) (rsi.Case, error) {
	var c rsi.Case
	if version == "1.0.10" {
		err := json.Unmarshal(webWorkbenchReleaseOwner, &c)
		return c, err
	}
	if err := json.Unmarshal(webWorkbenchOwner, &c); err != nil {
		return c, err
	}
	if version != "1.0.8" {
		return c, nil
	}
	var expected contract.Presentation
	if err := json.Unmarshal(c.Expected, &expected); err != nil {
		return c, err
	}
	const option = `<option value="pr_merged">{{tr "github_pr_merged"}}</option>`
	const selectEnd = `<option value="failed_check">{{tr "github_failed_check"}}</option></select>`
	const copyBefore = `  {
    "key": "github_review",`
	const mergeCopy = `  {
    "key": "github_pr_merged",
    "en": "Pull request merged",
    "zh_cn": "PR 已合并"
  },
`
	if strings.Count(expected.View.Source, selectEnd) != 1 || strings.Count(expected.Copy.Source, copyBefore) != 1 {
		return c, errors.New("missing GitHub rule in workbench owner fixture")
	}
	expected.View.Source = strings.Replace(expected.View.Source, selectEnd, strings.TrimSuffix(selectEnd, "</select>")+option+"</select>", 1)
	expected.View.Digest = rsiplugin.FileDigest([]byte(expected.View.Source))
	expected.Copy.Source = strings.Replace(expected.Copy.Source, copyBefore, mergeCopy+copyBefore, 1)
	expected.Copy.Digest = rsiplugin.FileDigest([]byte(expected.Copy.Source))
	raw, err := json.Marshal(expected)
	c.Expected = raw
	return c, err
}
