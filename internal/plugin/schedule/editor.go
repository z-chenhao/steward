package schedule

import (
	"context"
	"github.com/z-chenhao/assistant/internal/automation/calendarv1"
	"github.com/z-chenhao/assistant/internal/plugin/schedule/contract"
	"github.com/z-chenhao/assistant/pkg/rsiplugin"
	"time"
	"unicode/utf8"
)

// Existing editor interpretation, owned by the same calendar version.
func editorProjection(ctx context.Context, call rsiplugin.Call) (rsiplugin.Result, error) {
	var facts contract.ProjectionFacts
	if err := rsiplugin.Decode(call.Input, &facts); err != nil {
		return rsiplugin.Result{}, err
	}
	bad := contract.ProjectionResult{ErrorCode: "INVALID_ARGUMENT"}
	if len(call.Inputs) != 0 || utf8.RuneCountInString(facts.Spec) > 256 || utf8.RuneCountInString(facts.Timezone) > 128 {
		return rsiplugin.JSONResult(ctx, bad)
	}
	if facts.Type == "at" {
		at, err := time.Parse(time.RFC3339Nano, facts.Spec)
		loc, zoneErr := calendarLocation(facts.Timezone)
		if err != nil || zoneErr != nil {
			return rsiplugin.JSONResult(ctx, bad)
		}
		return rsiplugin.JSONResult(ctx, contract.ProjectionResult{Frequency: "once", Date: at.In(loc).Format("2006-01-02"), Clock: at.In(loc).Format("15:04")})
	}
	if facts.Type != "cron" {
		return rsiplugin.JSONResult(ctx, bad)
	}
	value := contract.ProjectionResult{Frequency: "custom", Clock: "08:00"}
	display := calendarv1.DescribeCron(facts.Spec)
	if display.Clock != "" {
		value.Clock = display.Clock
	}
	if display.Frequency != "" {
		value.Frequency, value.Weekday, value.Day = display.Frequency, display.Weekday, display.Day
	}
	return rsiplugin.JSONResult(ctx, value)
}
