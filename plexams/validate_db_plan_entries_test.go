package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// An exam of ours on a grid slot, an external exam at another faculty's time and a
// joint-program exam in its reserved slot: nothing to report.
func TestValidateDBPlanEntriesCleanPlan(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "Analysis", "IF"), zpaExam(101, "Algebra", "IF")})
	f.external(9001, "Fremdprüfung")
	f.external(9002, "Datenbanken MUC.DAI", model.ZPAPrimussAncodes{Program: "DE", Ancode: 12})
	f.assembled(100, 101)

	f.plan(100, f.at(2027, 1, 25, 8, 30), false)
	f.plan(101, f.at(2027, 2, 5, 16, 30), false)  // last slot of the period
	f.plan(9001, f.at(2027, 1, 26, 10, 30), true) // other faculty, off our grid
	f.plan(9002, f.at(2027, 1, 27, 11, 0), false) // joint program, reserved slot

	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err)
}

// An external exam may sit at 10:30 or 13:30 -- that is the other faculty's
// business. The same time for our own exam is an error.
func TestValidateDBPlanEntriesOffGridTime(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "Analysis", "IF"), zpaExam(101, "Algebra", "IF")})
	f.external(9001, "Fremdprüfung")
	f.assembled(100, 101)

	f.plan(9001, f.at(2027, 1, 26, 13, 30), true)
	f.plan(100, f.at(2027, 1, 26, 10, 30), false)
	f.plan(101, f.at(2027, 1, 26, 13, 30), false)

	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err,
		errAt(100, "26.01.2027 10:30"),
		errAt(101, "26.01.2027 13:30"),
	)
}

// A ZPA exam another faculty plans ("nicht von mir geplant") gets its time through
// AddExamToSlottime, which marks the entry external: an off-grid time is fine.
func TestValidateDBPlanEntriesNotPlannedByMeOffGrid(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "Analysis", "IF")})
	f.constraints(100, &model.Constraints{NotPlannedByMe: true})
	if ok, err := f.p.AddExamToSlottime(f.ctx, 100, f.at(2027, 1, 26, 13, 30)); err != nil || !ok {
		t.Fatalf("AddExamToSlottime: %v %v", ok, err)
	}

	f.assembled(100) // to plan, so the generation assembles it like any other

	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err)
}

// A start time that exists every day, but on a day outside the exam period (or on a
// weekend) is no slot of ours.
func TestValidateDBPlanEntriesOutsideThePeriod(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF"), zpaExam(102, "C", "IF")})
	f.assembled(100, 101, 102)

	f.plan(100, f.at(2027, 1, 22, 8, 30), false) // Friday before the period
	f.plan(101, f.at(2027, 2, 8, 8, 30), false)  // Monday after the period
	f.plan(102, f.at(2027, 1, 30, 8, 30), false) // Saturday inside the period

	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err,
		errAt(100, "22.01.2027 08:30"),
		errAt(101, "08.02.2027 08:30"),
		errAt(102, "30.01.2027 08:30"),
	)
}

// A reserved time of a joint program is a valid start for the exams of that
// program, even though it is on the grid anyway; one that is off the grid is not
// derived into a slot at all.
func TestValidateDBPlanEntriesJointReservedTimeOffGrid(t *testing.T) {
	f := newWinterVFix(t)
	f.external(9002, "Datenbanken MUC.DAI", model.ZPAPrimussAncodes{Program: "DE", Ancode: 12})
	f.plan(9002, f.at(2027, 1, 27, 10, 30), false)

	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err, errAt(9002, "27.01.2027 10:30"))
}

// Plan entries of exams that are no (longer) exams to plan: deselected exams and
// exams the ZPA withdrew. The foreign key keeps the ancode in `exam`, so only the
// validator can tell.
func TestValidateDBPlanEntriesUnknownExam(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF")}, zpaExam(102, "C", "IF"))
	f.assembled(100, 101)
	f.plan(100, f.at(2027, 1, 25, 8, 30), false)
	f.plan(101, f.at(2027, 1, 25, 11, 0), false)
	f.plan(102, f.at(2027, 1, 25, 14, 0), false)

	// the next ZPA import no longer delivers 101
	if err := f.pg.CacheZPAExams([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(102, "C", "IF")}); err != nil {
		t.Fatal(err)
	}

	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err,
		errAt(101, "keine Prüfung mehr"),
		errAt(102, "keine Prüfung mehr"),
	)
}

// A ZPA exam with a time but no assembled exam is invisible in the plan; an
// external exam is never assembled and must not be reported.
func TestValidateDBPlanEntriesNotAssembled(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF")})
	f.external(9001, "Fremd")
	f.assembled(100)
	f.plan(100, f.at(2027, 1, 25, 8, 30), false)
	f.plan(101, f.at(2027, 1, 25, 11, 0), false)
	f.plan(9001, f.at(2027, 1, 25, 11, 0), true)

	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err, warnAt(101, "noch nicht aufbereitet"))
	if c := report.Findings[0].Code; c == nil || *c != FindingPlanEntryNotAssembled {
		t.Errorf("code = %v, want %s", c, FindingPlanEntryNotAssembled)
	}
}

// A plan entry without a start time ("to be planned") is reported.
func TestValidateDBPlanEntriesWithoutStarttime(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF")})
	f.assembled(100)
	if _, err := f.pg.AddExamToSlot(f.ctx, &model.PlanEntry{Ancode: 100}); err != nil {
		t.Fatal(err)
	}

	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err, errAt(100, "keinen Termin"))
}

// The same instant, written in another zone (as a client sending UTC would), is the
// same slot: the validator must compare instants, not wall clocks of whatever zone
// the value happens to carry.
func TestValidateDBPlanEntriesStarttimeWrittenInUTC(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF")})
	f.assembled(100)
	f.plan(100, time.Date(2027, 1, 25, 7, 30, 0, 0, time.UTC), false) // 08:30 CET

	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err)
}

// An exam period across the switch to summer time (Sunday 28.03.2027). The slots
// after the switch are at 08:30 CEST, not 08:30 CET (= 09:30 CEST).
func TestValidateDBPlanEntriesAcrossDSTSwitch(t *testing.T) {
	useBerlin(t)
	f := newVFix(t, time.Date(2027, 3, 22, 0, 0, 0, 0, time.Local), time.Date(2027, 4, 2, 0, 0, 0, 0, time.Local))
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF"), zpaExam(102, "C", "IF"), zpaExam(103, "D", "IF")})
	f.assembled(100, 101, 102, 103)

	f.plan(100, f.at(2027, 3, 26, 8, 30), false) // Friday before, CET
	f.plan(101, f.at(2027, 3, 29, 8, 30), false) // Monday after, CEST
	f.plan(102, f.at(2027, 4, 2, 16, 30), false) // last slot
	// 08:30 CET carried over a day by adding 24h -- what a naive "day + n*24h"
	// would produce: 09:30 CEST, off the grid.
	f.plan(103, f.at(2027, 3, 26, 8, 30).Add(3*24*time.Hour), false)

	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err, errAt(103, "29.03.2027 09:30"))

	// and the derived config itself has every weekday of both weeks at the local
	// start times
	if got := len(f.p.semesterConfig.Slots); got != 10*len(fixtureStartTimes) {
		t.Errorf("slots = %d, want %d", got, 10*len(fixtureStartTimes))
	}
	for _, s := range f.p.semesterConfig.Slots {
		if hm := s.Starttime.Format("15:04"); hm != "08:30" && hm != "11:00" && hm != "14:00" && hm != "16:30" {
			t.Errorf("slot %v is not at a configured start time", s.Starttime)
		}
	}
}

// An exam of ours on a day the semester config forbids (a day made forbidden after
// planning, or a time fixed by hand).
//
// CURRENT BEHAVIOUR, questionable: no validator reports it. The forbidden day's
// slots are still valid start times for ValidateDBPlanEntries; only the generator
// (plan.go) avoids them. Whether it should be an error or a warning here is a
// product decision.
func TestValidateDBPlanEntriesOnForbiddenDay(t *testing.T) {
	f := newWinterVFix(t)
	f.p.deriveSemesterConfig(&model.SemesterConfigInput{
		From:          f.at(2027, 1, 25, 0, 0),
		Until:         f.at(2027, 2, 5, 0, 0),
		StartTimes:    fixtureStartTimes,
		ForbiddenDays: []time.Time{f.at(2027, 1, 28, 12, 0)},
	})
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF")})
	f.assembled(100)
	f.plan(100, f.at(2027, 1, 28, 8, 30), false)

	if len(f.p.semesterConfig.ForbiddenSlots) != len(fixtureStartTimes) {
		t.Fatalf("forbidden slots = %d, want one day", len(f.p.semesterConfig.ForbiddenSlots))
	}
	report, err := f.p.ValidateDBPlanEntries(newDiscardReporter())
	expectFindings(t, report, err)
}
