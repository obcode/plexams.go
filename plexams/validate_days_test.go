package plexams

import (
	"testing"
	"time"
)

// The GUI stores excluded / possible days at noon (so no time-zone shift can move them
// to the neighbouring date); older data may hold midnight UTC. The constraint validation
// must match them by calendar date, not by instant -- comparing with local midnight
// never matched, so no excluded day was ever reported.
func TestConstraintDayMatchesByDate(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data")
	}
	old := time.Local
	time.Local = berlin
	defer func() { time.Local = old }()

	slot := time.Date(2027, 1, 27, 10, 0, 0, 0, berlin)
	match := func(day time.Time) bool { return sameDate(day.In(time.Local), slot.In(time.Local)) }

	for name, day := range map[string]time.Time{
		"noon (GUI)":            time.Date(2027, 1, 27, 12, 0, 0, 0, berlin),
		"local midnight":        time.Date(2027, 1, 27, 0, 0, 0, 0, berlin),
		"midnight UTC":          time.Date(2027, 1, 27, 0, 0, 0, 0, time.UTC),
		"local midnight as UTC": time.Date(2027, 1, 26, 23, 0, 0, 0, time.UTC),
	} {
		if !match(day) {
			t.Errorf("%s: %v should match the exam on %v", name, day, slot)
		}
	}
	if match(time.Date(2027, 1, 28, 12, 0, 0, 0, berlin)) {
		t.Errorf("the next day must not match")
	}
}
