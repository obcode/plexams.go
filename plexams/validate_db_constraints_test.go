package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// The GUI stores a fixed day at noon; older data holds local midnight or midnight
// UTC. All three name the same calendar day and must match an exam on that day, at
// any of its start times.
func TestValidateDBConstraintsFixedDayMatches(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF"), zpaExam(102, "C", "IF")})

	noon := f.at(2027, 1, 27, 12, 0)
	localMidnight := f.at(2027, 1, 27, 0, 0)
	utcMidnight := time.Date(2027, 1, 27, 0, 0, 0, 0, time.UTC)
	f.constraints(100, &model.Constraints{FixedDay: &noon})
	f.constraints(101, &model.Constraints{FixedDay: &localMidnight})
	f.constraints(102, &model.Constraints{FixedDay: &utcMidnight})

	f.plan(100, f.at(2027, 1, 27, 8, 30), false)  // earliest slot
	f.plan(101, f.at(2027, 1, 27, 16, 30), false) // latest slot
	f.plan(102, f.at(2027, 1, 27, 8, 30), false)

	report, err := f.p.ValidateDBConstraints(newDiscardReporter())
	expectFindings(t, report, err)
}

// An exam on a day other than its fixed day is an error -- whichever way the day
// was stored. The neighbouring days are the dangerous ones: a comparison in the
// wrong zone moves midnight to the previous day. Reported by ValidateConstraints with
// the other constraints; the database check leaves it out.
func TestValidateDBConstraintsFixedDayMismatch(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF"), zpaExam(102, "C", "IF")})

	noon := f.at(2027, 1, 27, 12, 0)
	localMidnight := f.at(2027, 1, 27, 0, 0)
	utcMidnight := time.Date(2027, 1, 27, 0, 0, 0, 0, time.UTC)
	f.constraints(100, &model.Constraints{FixedDay: &noon})
	f.constraints(101, &model.Constraints{FixedDay: &localMidnight})
	f.constraints(102, &model.Constraints{FixedDay: &utcMidnight})

	f.plan(100, f.at(2027, 1, 28, 8, 30), false)  // next day
	f.plan(101, f.at(2027, 1, 26, 16, 30), false) // previous day, evening
	f.plan(102, f.at(2027, 1, 26, 16, 30), false)

	report, err := f.p.ValidateDBConstraints(newDiscardReporter())
	expectFindings(t, report, err)

	if err := f.pg.SetPlanningCondition(f.ctx, condExamScheduleGenerated, true); err != nil {
		t.Fatal(err)
	}
	report, err = f.p.ValidateConstraints(newDiscardReporter())
	expectFindings(t, report, err,
		errAt(100, "liegt aber am Do 28.01."),
		errAt(101, "liegt aber am Di 26.01."),
		errAt(102, "liegt aber am Di 26.01."),
	)
	for _, finding := range report.Findings {
		if finding.Starttime == nil {
			t.Errorf("finding without start time: %s", finding.Message)
		}
	}
}

// After the switch to summer time local midnight is 22:00 UTC of the day before.
func TestValidateDBConstraintsFixedDayAfterDSTSwitch(t *testing.T) {
	useBerlin(t)
	f := newVFix(t, time.Date(2027, 3, 22, 0, 0, 0, 0, time.Local), time.Date(2027, 4, 2, 0, 0, 0, 0, time.Local))
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF")})

	midnight := f.at(2027, 3, 29, 0, 0) // 28.03. 22:00 UTC
	noon := f.at(2027, 3, 29, 12, 0)
	f.constraints(100, &model.Constraints{FixedDay: &midnight})
	f.constraints(101, &model.Constraints{FixedDay: &noon})
	f.plan(100, f.at(2027, 3, 29, 8, 30), false)
	f.plan(101, f.at(2027, 3, 26, 8, 30), false)

	report, err := f.p.ValidateDBConstraints(newDiscardReporter())
	expectFindings(t, report, err)

	if err := f.pg.SetPlanningCondition(f.ctx, condExamScheduleGenerated, true); err != nil {
		t.Fatal(err)
	}
	report, err = f.p.ValidateConstraints(newDiscardReporter())
	expectFindings(t, report, err, errAt(101, "auf Mo 29.03. festgelegt, liegt aber am Fr 26.03."))
}

// A fixed day without a plan entry is a reminder, not an error.
func TestValidateDBConstraintsFixedDayNotPlannedYet(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF")})
	day := f.at(2027, 1, 27, 12, 0)
	f.constraints(100, &model.Constraints{FixedDay: &day})

	report, err := f.p.ValidateDBConstraints(newDiscardReporter())
	expectFindings(t, report, err, warnAt(100, "noch keinen Termin"))
}

// A fixed time implies its fixed day; the validator only checks the day.
func TestValidateDBConstraintsFixedTimeWithDay(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF")})
	day := f.at(2027, 1, 27, 12, 0)
	at := f.at(2027, 1, 27, 8, 30)
	f.constraints(100, &model.Constraints{FixedDay: &day, FixedTime: &at})
	f.plan(100, at, false)

	report, err := f.p.ValidateDBConstraints(newDiscardReporter())
	expectFindings(t, report, err)
}

// Constraints of exams that are no exams to plan (deselected or withdrawn) do not
// act; that is reported as a warning. Constraints of external exams are fine.
func TestValidateDBConstraintsForUnknownExams(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF")}, zpaExam(102, "C", "IF"))
	f.external(9001, "Fremd")
	f.constraints(100, &model.Constraints{Online: true})
	f.constraints(101, &model.Constraints{Online: true})
	f.constraints(102, &model.Constraints{Online: true})
	f.constraints(9001, &model.Constraints{NotPlannedByMe: true})

	// ZPA withdraws 101
	if err := f.pg.CacheZPAExams([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(102, "C", "IF")}); err != nil {
		t.Fatal(err)
	}

	report, err := f.p.ValidateDBConstraints(newDiscardReporter())
	expectFindings(t, report, err,
		warnAt(101, "keine Prüfung mehr"),
		warnAt(102, "keine Prüfung mehr"),
	)
}

// sameSlot / sameTimeAndRoomAs pointing at an exam we do not plan: the foreign key
// only guarantees the exam exists, not that it is planned.
//
// CURRENT BEHAVIOUR, questionable: neither validator reports it. The sameSlot
// partner is never generated, so the constraint silently does nothing; a follower
// whose host is deselected never gets a time. Whether that deserves a warning here
// (or in ValidateConstraints) is a product decision.
func TestValidateDBConstraintsSameSlotToDeselectedExam(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF")}, zpaExam(102, "C", "IF"))
	host := 102
	f.constraints(100, &model.Constraints{SameSlot: []int{102}})
	f.constraints(101, &model.Constraints{SameTimeAndRoomAs: &host})

	report, err := f.p.ValidateDBConstraints(newDiscardReporter())
	expectFindings(t, report, err)
}

// A computer exam without a T-building booking in Anny: EXaHM can only run there (error),
// SEB alone also in the own SEB rooms of the R-building (warning).
func TestValidateConstraintsSebWithoutTbauBookingWarns(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF"), zpaExam(102, "C", "IF")})
	f.constraints(100, &model.Constraints{RoomConstraints: &model.RoomConstraints{Exahm: true}})
	f.constraints(101, &model.Constraints{RoomConstraints: &model.RoomConstraints{Seb: true}})
	f.constraints(102, &model.Constraints{RoomConstraints: &model.RoomConstraints{Exahm: true, Seb: true}})
	for _, a := range []int{100, 101, 102} {
		f.plan(a, f.at(2027, 1, 22, 10, 0), false)
	}
	if err := f.pg.SetPlanningCondition(f.ctx, condExamScheduleGenerated, true); err != nil {
		t.Fatal(err)
	}
	report, err := f.p.ValidateConstraints(newDiscardReporter())
	expectFindings(t, report, err,
		errAt(100, "ist eine Rechnerprüfung (EXaHM/SEB)"),
		warnAt(101, "ist eine SEB-Prüfung"),
		errAt(102, "ist eine Rechnerprüfung (EXaHM/SEB)"),
	)
}
