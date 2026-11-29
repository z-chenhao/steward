package automation

import (
	"strconv"
	"time"
	_ "time/tzdata"

	"github.com/z-chenhao/assistant/internal/automation/calendarv1"
)

// Retained only for pre-activation owner requests, original NULL-method plans,
// and immutable Runs whose managed-service snapshot predates schedule-next.
// Remove when none of those historical consumers remain; the managed path resolves its own pinned timezone data.
func HistoricalNext(kind, spec, zone string, after time.Time) (time.Time, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" || zone == "Local" {
		return time.Time{}, ErrInvalid
	}
	next, err := calendarv1.Next(kind, spec, loc, after)
	if err != nil {
		return time.Time{}, ErrInvalid
	}
	return next, nil
}

// HistoricalLocalTime serves only owner requests before schedule activation.
func HistoricalLocalTime(date, clock, zone string) (string, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" || zone == "Local" {
		return "", ErrInvalid
	}
	wall, err := time.Parse("2006-01-02T15:04", date+"T"+clock)
	if err != nil {
		return "", ErrInvalid
	}
	offsets := map[int]bool{}
	for h := -36; h <= 36; h++ {
		_, offset := wall.Add(time.Duration(h) * time.Hour).In(loc).Zone()
		offsets[offset] = true
	}
	var matches []time.Time
	for offset := range offsets {
		candidate := wall.Add(-time.Duration(offset) * time.Second)
		if candidate.In(loc).Format("2006-01-02T15:04") == date+"T"+clock {
			matches = append(matches, candidate)
		}
	}
	if len(matches) != 1 {
		return "", ErrInvalid
	}
	return matches[0].UTC().Format(time.RFC3339), nil
}

// HistoricalFrequency serves pre-frequency inputs, old receipt authentication,
// and unchanged stops of plans with no accepted raw frequency facts.
func HistoricalFrequency(frequency, clock, weekday, day string) (string, error) {
	at, err := time.Parse("15:04", clock)
	if err != nil {
		return "", ErrInvalid
	}
	dom, dow := "*", "*"
	switch frequency {
	case "daily":
	case "weekdays":
		dow = "1-5"
	case "weekly":
		n, err := strconv.Atoi(weekday)
		if err != nil || n < 0 || n > 6 {
			return "", ErrInvalid
		}
		dow = strconv.Itoa(n)
	case "monthly":
		n, err := strconv.Atoi(day)
		if err != nil || n < 1 || n > 31 {
			return "", ErrInvalid
		}
		dom = strconv.Itoa(n)
	default:
		return "", ErrInvalid
	}
	return strconv.Itoa(at.Minute()) + " " + strconv.Itoa(at.Hour()) + " " + dom + " * " + dow, nil
}

// HistoricalLocalMatch is restricted to old NULL-local-input configurations
// and old receipt authentication; managed conversion uses the owning method.
func HistoricalLocalMatch(spec, zone, date, clock string) bool {
	at, err := time.Parse(time.RFC3339Nano, spec)
	loc, zoneErr := time.LoadLocation(zone)
	return err == nil && zoneErr == nil && at.In(loc).Format("2006-01-02") == date && at.In(loc).Format("15:04") == clock
}
