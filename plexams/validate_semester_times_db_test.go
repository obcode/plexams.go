package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// Database-backed tests for ValidateSemesterTimes: the start-time window (winter: not
// before slotTimeWinterEarliest, default 10:00; summer: not after slotTimeSummerLatest,
// default 14:00), graded by the enforcement, with EXaHM/SEB exempt (info).

func runSemesterTimes(t *testing.T, f *valFixture) *model.ValidationReport {
	t.Helper()
	r, err := f.p.ValidateSemesterTimes(newDiscardReporter())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// generationConfig stores the generation config with the given window settings.
func (f *valFixture) generationConfig(mode model.SlotTimeConstraintMode, enforcement model.SlotTimeConstraintEnforcement, earliest, latest string) {
	f.t.Helper()
	cfg, err := f.p.GenerationConfig(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	cfg.SlotTimeMode = mode
	cfg.SlotTimeEnforcement = enforcement
	cfg.SlotTimeWinterEarliest = earliest
	cfg.SlotTimeSummerLatest = latest
	if err := f.pg.SetGenerationConfig(f.ctx, cfg); err != nil {
		f.t.Fatal(err)
	}
}

func TestValidateSemesterTimesSkips(t *testing.T) {
	t.Run("no plan", func(t *testing.T) {
		f := newValFixture(t)
		if err := f.pg.SetPlanningCondition(f.ctx, condExamScheduleGenerated, false); err != nil {
			t.Fatal(err)
		}
		if r := runSemesterTimes(t, f); !r.Skipped {
			t.Errorf("want skipped, got %+v", r)
		}
	})
	t.Run("window off", func(t *testing.T) {
		f := newValFixture(t)
		f.generationConfig(model.SlotTimeConstraintModeOff, model.SlotTimeConstraintEnforcementHard, "10:00", "14:00")
		f.exam(100, 90)
		f.commit()
		f.place(100, bt(2027, 1, 26, 8, 30))
		if r := runSemesterTimes(t, f); !r.Skipped {
			t.Errorf("want skipped, got %+v", r)
		}
	})
}

func TestValidateSemesterTimesWinter(t *testing.T) {
	cases := []struct {
		name               string
		start              time.Time
		enforcement        model.SlotTimeConstraintEnforcement
		errs, warns, infos int
	}{
		{"08:30 hard", bt(2027, 1, 26, 8, 30), model.SlotTimeConstraintEnforcementHard, 1, 0, 0},
		{"08:30 soft", bt(2027, 1, 26, 8, 30), model.SlotTimeConstraintEnforcementSoft, 0, 1, 0},
		{"09:59 one minute early", bt(2027, 1, 26, 9, 59), model.SlotTimeConstraintEnforcementHard, 1, 0, 0},
		{"10:00 exactly at the limit", bt(2027, 1, 26, 10, 0), model.SlotTimeConstraintEnforcementHard, 0, 0, 0},
		{"16:30 late is fine in winter", bt(2027, 1, 26, 16, 30), model.SlotTimeConstraintEnforcementHard, 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newValFixture(t) // semester 2026-WS, AUTO -> winter
			f.generationConfig(model.SlotTimeConstraintModeAuto, c.enforcement, "10:00", "14:00")
			f.exam(100, 90)
			f.commit()
			f.place(100, c.start)
			r := runSemesterTimes(t, f)
			wantLevels(t, r, c.errs, c.warns, c.infos)
			if c.errs+c.warns > 0 {
				wantFinding(t, r, levelOf(c.errs, c.warns), "im Winter Beginn frühestens 10:00")
			}
		})
	}
}

func TestValidateSemesterTimesSummer(t *testing.T) {
	cases := []struct {
		name               string
		start              time.Time
		enforcement        model.SlotTimeConstraintEnforcement
		errs, warns, infos int
	}{
		{"16:30 hard", bt(2027, 7, 13, 16, 30), model.SlotTimeConstraintEnforcementHard, 1, 0, 0},
		{"16:30 soft", bt(2027, 7, 13, 16, 30), model.SlotTimeConstraintEnforcementSoft, 0, 1, 0},
		{"14:00 exactly at the limit", bt(2027, 7, 13, 14, 0), model.SlotTimeConstraintEnforcementHard, 0, 0, 0},
		{"14:01 one minute late", bt(2027, 7, 13, 14, 1), model.SlotTimeConstraintEnforcementHard, 1, 0, 0},
		{"08:30 early is fine in summer", bt(2027, 7, 13, 8, 30), model.SlotTimeConstraintEnforcementHard, 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newValFixture(t)
			f.p.semester = "2027-SS" // AUTO -> summer
			f.generationConfig(model.SlotTimeConstraintModeAuto, c.enforcement, "10:00", "14:00")
			f.exam(100, 90)
			f.commit()
			f.place(100, c.start)
			r := runSemesterTimes(t, f)
			wantLevels(t, r, c.errs, c.warns, c.infos)
			if c.errs+c.warns > 0 {
				wantFinding(t, r, levelOf(c.errs, c.warns), "im Sommer Beginn spätestens 14:00")
			}
		})
	}
}

// An explicit mode overrides the semester; a configured limit overrides the default.
func TestValidateSemesterTimesExplicitModeAndLimit(t *testing.T) {
	f := newValFixture(t) // a winter semester ...
	f.generationConfig(model.SlotTimeConstraintModeSummer, model.SlotTimeConstraintEnforcementHard, "10:00", "12:30")
	f.exam(100, 90)
	f.exam(101, 90)
	f.commit()
	f.place(100, bt(2027, 1, 26, 8, 30))  // ... checked as summer: early is fine
	f.place(101, bt(2027, 1, 26, 14, 30)) // after 12:30
	r := runSemesterTimes(t, f)
	wantLevels(t, r, 1, 0, 0)
	wantFinding(t, r, model.ValidationLevelError, "spätestens 12:30")
}

// EXaHM/SEB exams are exempt (info), foreign and external exams are not ours (nothing),
// unplanned exams have no time (nothing).
func TestValidateSemesterTimesExemptAndForeign(t *testing.T) {
	f := newValFixture(t)
	f.generationConfig(model.SlotTimeConstraintModeWinter, model.SlotTimeConstraintEnforcementHard, "10:00", "14:00")
	f.exam(100, 90)
	f.exam(101, 90)
	f.exam(102, 90)
	f.exam(103, 90)
	f.exam(104, 90)
	f.external(90001, 90)
	f.commit()
	f.constrain(100, &model.Constraints{RoomConstraints: &model.RoomConstraints{Exahm: true}})
	f.constrain(101, &model.Constraints{RoomConstraints: &model.RoomConstraints{Seb: true}})
	f.constrain(102, &model.Constraints{NotPlannedByMe: true})
	early := bt(2027, 1, 26, 8, 30)
	f.place(100, early)
	f.place(101, early)
	f.place(102, early)
	f.placeExternal(90001, early)
	f.place(104, early) // our own exam: the only error
	r := runSemesterTimes(t, f)
	wantLevels(t, r, 1, 0, 2)
	wantFinding(t, r, model.ValidationLevelInfo, "Rechnerprüfung")
	if len(findingsFor(r, 104)) != 1 || len(findingsFor(r, 102)) != 0 || len(findingsFor(r, 90001)) != 0 || len(findingsFor(r, 103)) != 0 {
		t.Errorf("unexpected findings%s", dumpFindings(r))
	}
}

// The window is local wall-clock time, also after the switch to summer time: 08:30
// CEST is 06:30 UTC and 10:00 CEST is 08:00 UTC.
func TestValidateSemesterTimesAcrossDSTSwitch(t *testing.T) {
	f := newValFixture(t)
	f.generationConfig(model.SlotTimeConstraintModeWinter, model.SlotTimeConstraintEnforcementHard, "10:00", "14:00")
	f.exam(100, 90)
	f.exam(101, 90)
	f.exam(102, 90)
	f.commit()
	f.place(100, bt(2027, 3, 26, 10, 0)) // CET, fine
	f.place(101, bt(2027, 3, 29, 10, 0)) // CEST, fine
	f.place(102, bt(2027, 3, 29, 9, 30)) // CEST, too early
	r := runSemesterTimes(t, f)
	wantLevels(t, r, 1, 0, 0)
	if len(findingsFor(r, 102)) != 1 {
		t.Errorf("want 102 reported%s", dumpFindings(r))
	}
}
