package schedule

import (
	"errors"
	"time"

	"github.com/z-chenhao/assistant/internal/automation/calendarv1"
)

var errInvalid = errors.New("invalid schedule")

func next(kind, spec, zone string, after time.Time) (time.Time, error) {
	loc, err := calendarLocation(zone)
	if err != nil || zone == "" || zone == "Local" {
		return time.Time{}, errInvalid
	}
	next, err := calendarv1.Next(kind, spec, loc, after)
	if err != nil {
		return time.Time{}, errInvalid
	}
	return next, nil
}
