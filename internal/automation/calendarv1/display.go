package calendarv1

import (
	"strconv"
	"strings"
	"time"
)

type CronDisplay struct {
	Clock, Frequency, Weekday, Day string
}

// DescribeCron interprets the original simple editor presets. Other valid
// hour/minute pairs retain their clock display with a custom cadence.
func DescribeCron(spec string) CronDisplay {
	fields := strings.Fields(spec)
	if len(fields) != 5 {
		return CronDisplay{}
	}
	minute, minuteErr := strconv.Atoi(fields[0])
	hour, hourErr := strconv.Atoi(fields[1])
	if minuteErr != nil || hourErr != nil || minute < 0 || minute > 59 || hour < 0 || hour > 23 {
		return CronDisplay{}
	}
	out := CronDisplay{Clock: time.Date(2000, 1, 1, hour, minute, 0, 0, time.UTC).Format("15:04")}
	switch {
	case fields[2] == "*" && fields[3] == "*" && fields[4] == "*":
		out.Frequency = "daily"
	case fields[2] == "*" && fields[3] == "*" && fields[4] == "1-5":
		out.Frequency = "weekdays"
	case fields[2] == "*" && fields[3] == "*" && len(fields[4]) == 1 && fields[4] >= "0" && fields[4] <= "6":
		out.Frequency, out.Weekday = "weekly", fields[4]
	case fields[3] == "*" && fields[4] == "*":
		if day, err := strconv.Atoi(fields[2]); err == nil && day >= 1 && day <= 31 {
			out.Frequency, out.Day = "monthly", fields[2]
		}
	}
	return out
}

func FrequencyLabel(kind, spec string) string {
	if kind == "at" {
		return "Scheduled once"
	}
	switch DescribeCron(spec).Frequency {
	case "daily":
		return "Every day"
	case "weekdays":
		return "Weekdays"
	case "weekly":
		return "Weekly"
	case "monthly":
		return "Monthly"
	default:
		return "Custom cron"
	}
}
