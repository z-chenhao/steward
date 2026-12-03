// Package dailybrief chooses which verified source items belong in a personal brief.
package dailybrief

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/z-chenhao/assistant/internal/plugin/dailybrief/contract"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
)

func compose(input contract.Input) contract.Brief {
	out := contract.Brief{Meetings: []int{}, Decisions: []contract.Decision{}}
	for i := range input.Meetings {
		out.Meetings = append(out.Meetings, i)
	}
	slices.SortStableFunc(out.Meetings, func(a, b int) int {
		return cmp.Compare(input.Meetings[a].Time, input.Meetings[b].Time)
	})
	for i, message := range input.Mail {
		reason, topic := decision(message.Title)
		if reason != "" {
			out.Decisions = append(out.Decisions, contract.Decision{Mail: i, Reason: reason, Meeting: relatedMeeting(topic, input.Meetings)})
		}
	}
	slices.SortStableFunc(out.Decisions, func(a, b contract.Decision) int {
		return cmp.Compare(input.Mail[b.Mail].Time, input.Mail[a.Mail].Time)
	})
	return out
}

func normalize(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

func decision(title string) (reason, topic string) {
	title = normalize(title)
	for {
		prefix, rest, found := strings.Cut(title, ":")
		if !found || prefix != "re" && prefix != "fw" && prefix != "fwd" {
			break
		}
		title = strings.TrimSpace(rest)
	}
	for _, prefix := range []string{
		"decision needed", "approval needed", "action required", "response requested", "rsvp",
		"please confirm", "please approve", "please review", "please decide",
	} {
		rest, found := strings.CutPrefix(title, prefix)
		first, _ := utf8.DecodeRuneInString(rest)
		if found && (rest == "" || strings.ContainsRune(" :：!?？", first)) {
			return contract.Request, strings.Trim(rest, " :：!?？")
		}
	}
	for _, prefix := range []string{"请确认", "请审批", "请批准", "请审阅", "请决定", "待确认", "待审批", "待决定"} {
		if rest, found := strings.CutPrefix(title, prefix); found {
			return contract.Request, strings.Trim(rest, " :：!?？")
		}
	}
	if strings.HasSuffix(title, "?") || strings.HasSuffix(title, "？") {
		return contract.Question, strings.TrimRight(title, " ?？")
	}
	return "", ""
}

func relatedMeeting(topic string, meetings []contract.Source) int {
	index := -1
	if topic == "" {
		return index
	}
	for i, item := range meetings {
		if normalize(item.Title) == topic {
			if index != -1 {
				return -1
			}
			index = i
		}
	}
	return index
}

func Handlers() rsiplugin.Handlers {
	return rsiplugin.Handlers{PluginID: contract.PluginID, Version: "1.0.0", Services: map[string]func(context.Context, rsiplugin.Call) (rsiplugin.Result, error){
		contract.Compose: func(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
			var input contract.Input
			if err := rsiplugin.Decode(call.Input, &input); err != nil {
				return rsiplugin.Result{}, err
			}
			return rsiplugin.JSONResult(ctx, compose(input))
		},
	}}
}
