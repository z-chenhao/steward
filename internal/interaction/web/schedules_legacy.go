package web

import (
	"github.com/z-chenhao/assistant/internal/automation/calendarv1"
	"github.com/z-chenhao/assistant/internal/task"
	"time"
)

// Only NULL editor facts from graphs without schedule-editor/1 use this decoder.
// The authoritative reader rejects missing facts from graphs declaring it.
// New managed owner/CLI/Main writes freeze the owning plugin's projection.
// Retire this decoder when no such historical configuration remains.
func loadLegacyScheduleEditor(e *scheduleEditor, v task.ScheduledWork) error {
	if v.Type == "at" {
		at, err := time.Parse(time.RFC3339Nano, v.Spec)
		if err != nil {
			return err
		}
		loc, err := time.LoadLocation(v.Timezone)
		if err != nil {
			return err
		}
		e.Date, e.Time = at.In(loc).Format("2006-01-02"), at.In(loc).Format("15:04")
	} else {
		display := calendarv1.DescribeCron(v.Spec)
		if display.Clock != "" {
			e.Time = display.Clock
		}
		if display.Frequency != "" {
			e.Frequency = display.Frequency
		}
		if display.Weekday != "" {
			e.Weekday = display.Weekday
		}
		if display.Day != "" {
			e.Day = display.Day
		}
	}
	return nil
}

func legacyLocalScheduleTime(language, raw, zone string) string {
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return raw
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return raw
	}
	format := "Jan 2, 2006 · 15:04"
	if language == "zh-CN" {
		format = "2006年1月2日 · 15:04"
	}
	return at.In(loc).Format(format) + " " + zone
}
