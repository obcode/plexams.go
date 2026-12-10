package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// Regression tests for bugs the database-backed validator tests found.

// An exam placed off the slot grid (set by hand, or a pre-planned EXaHM time) is still
// an exam on that day: its constraints must be checked.
func TestValidateConstraintsOffGridExam(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.exam(101, 90)
	f.exam(102, 90)
	f.commit()
	f.constrain(100, &model.Constraints{ExcludeDays: []*time.Time{ptrTime(bt(2027, 1, 27, 12, 0))}})
	f.constrain(101, &model.Constraints{FixedTime: ptrTime(bt(2027, 1, 27, 10, 30))})
	f.constrain(102, &model.Constraints{SameSlot: []int{100}})
	f.place(100, bt(2027, 1, 27, 11, 0))
	f.place(101, bt(2027, 1, 27, 11, 0))
	f.place(102, bt(2027, 1, 27, 11, 0))
	r := runConstraints(t, f)
	wantLevels(t, r, 2, 0, 0)
	wantFinding(t, r, model.ValidationLevelError, "Sperrtag")
	wantFinding(t, r, model.ValidationLevelError, "festen Termin")
}

// A fixed time one minute off is off the grid as well; it used to be skipped.
func TestValidateConstraintsFixedTimeOneMinuteOff(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.commit()
	f.constrain(100, &model.Constraints{FixedTime: ptrTime(bt(2027, 2, 2, 10, 30))})
	f.place(100, bt(2027, 2, 2, 10, 31))
	r := runConstraints(t, f)
	wantLevels(t, r, 1, 0, 0)
	wantFinding(t, r, model.ValidationLevelError, "festen Termin")
}

// A same-slot partner one minute off the grid is planned, not "without a time".
func TestValidateConstraintsSameSlotPartnerOffGrid(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.exam(101, 60)
	f.commit()
	f.constrain(100, &model.Constraints{SameSlot: []int{101}})
	f.place(100, bt(2027, 1, 26, 10, 30))
	f.place(101, bt(2027, 1, 26, 10, 31))
	r := runConstraints(t, f)
	wantLevels(t, r, 1, 0, 0)
	// not "has no time": the partner is planned, one minute off the grid
	wantFinding(t, r, model.ValidationLevelError, "die andere am Di 26.01. 10:31")
}

// A fixed time from another year (e.g. carried over from an earlier semester) is not
// met by an exam on the same day and month this year; the year was not compared.
func TestValidateConstraintsFixedTimeOtherYear(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.commit()
	f.constrain(100, &model.Constraints{FixedTime: ptrTime(bt(2026, 2, 2, 10, 30))})
	f.place(100, bt(2027, 2, 2, 10, 30))
	r := runConstraints(t, f)
	wantLevels(t, r, 1, 0, 0)
	wantFinding(t, r, model.ValidationLevelError, "festen Termin")
}
