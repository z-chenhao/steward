package builtin

import (
	"encoding/json"

	"github.com/z-chenhao/assistant/internal/plugin/dailybrief/contract"
	"github.com/z-chenhao/assistant/internal/rsi"
)

func dailyBriefCases() []rsi.Case {
	return []rsi.Case{
		{InstanceID: "daily-brief", Contract: contract.Compose,
			Input:    json.RawMessage(`{"meetings":[{"title":"Release review","time":20},{"title":"Standup","time":10}],"mail":[{"title":"FYI digest","time":12},{"title":"Re: Decision needed: Release review","time":9},{"title":"Who can attend?","time":11}]}`),
			Expected: json.RawMessage(`{"meetings":[1,0],"decisions":[{"mail":2,"reason":"question","meeting":-1},{"mail":1,"reason":"request","meeting":0}]}`)},
		{InstanceID: "daily-brief", Contract: contract.Compose,
			Input: json.RawMessage(`{"meetings":[],"mail":[]}`), Expected: json.RawMessage(`{"meetings":[],"decisions":[]}`)},
	}
}
