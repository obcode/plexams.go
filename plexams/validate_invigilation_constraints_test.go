package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/zpa"
)

// Database-backed tests of ValidateInvigilationConstraints: the persisted plan
// checked against the rules of the automatic invigilation planning.

func runInvigilationConstraints(t *testing.T, f *invigFixture) *model.ValidationReport {
	t.Helper()
	r, err := f.p.ValidateInvigilationConstraints(newDiscardReporter())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// constraintsFixture: a lecturer's exams on Di 26.01. 08:30 in R1 (d1 minutes) and
// Mi 27.01. 08:30 in R2 (d2 minutes), two full-time invigilators. There are four
// positions -- R1, reserve, R2, reserve -- worth d1 + 60 + d2 + 60 minutes.
func constraintsFixture(t *testing.T, d1, d2 int) *invigFixture {
	t.Helper()
	f := newStdInvigFixture(t)
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	f.exam(100, 2001, ivAt(t, "2027-01-26 08:30"), d1, ivRoom{name: "R1", duration: d1})
	f.exam(101, 2001, ivAt(t, "2027-01-27 08:30"), d2, ivRoom{name: "R2", duration: d2})
	return f
}

// assignCrosswise gives A the room on day 1 and the reserve on day 2, B the
// other two: A does d1 + 60, B d2 + 60 minutes.
func assignCrosswise(t *testing.T, f *invigFixture, d1, d2 int) {
	t.Helper()
	day1, day2 := ivAt(t, "2027-01-26 08:30"), ivAt(t, "2027-01-27 08:30")
	f.invig(1001, "R1", day1, d1)
	f.invig(1002, "", day1, d1)
	f.invig(1002, "R2", day2, d2)
	f.invig(1001, "", day2, d2)
}

func findingsOfInvigilator(fs []*model.ValidationFinding, id int) int {
	n := 0
	for _, f := range fs {
		if f.InvigilatorID != nil && *f.InvigilatorID == id {
			n++
		}
	}
	return n
}

func TestInvigilationConstraintsSkipsWithoutInvigilations(t *testing.T) {
	f := constraintsFixture(t, 90, 90)
	r := runInvigilationConstraints(t, f)
	if !r.Skipped || !r.Ok {
		t.Errorf("want a skipped, ok report, got skipped=%v ok=%v", r.Skipped, r.Ok)
	}
}

// --- minute balance -------------------------------------------------------------

// 360 minutes for two people: 180 each. A does 240, B 120 -- exactly the allowed
// 60 minutes off.
func TestInvigilationConstraintsMinutesExactlyWithinTolerance(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	assignCrosswise(t, f, 180, 60)

	wantNoFindings(t, runInvigilationConstraints(t, f))
}

// One minute more on one side: A 241, B 119 -- both are reported.
func TestInvigilationConstraintsMinutesOneBeyondTolerance(t *testing.T) {
	f := constraintsFixture(t, 181, 59)
	assignCrosswise(t, f, 181, 59)

	onlyFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelWarning, 2,
		"Prof. A hat 241 Minuten Aufsicht bei einem Soll von 180 Minuten, also 61 Minuten zu viel",
		"Prof. B hat 119 Minuten Aufsicht bei einem Soll von 180 Minuten, also 61 Minuten zu wenig")
}

// A half-time invigilator owes half as much: 360 minutes split 240 / 120.
func TestInvigilationConstraintsPartTimeFactor(t *testing.T) {
	f := constraintsFixture(t, 200, 40)
	assignCrosswise(t, f, 200, 40) // A 260, B 100

	// both full-time: 180 each, 80 off on both sides
	wantFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelWarning, 2, "80 Minuten zu viel", "80 Minuten zu wenig")

	f.requirement(&zpa.SupervisorRequirements{InvigilatorID: 1001, PartTime: 1})
	f.requirement(&zpa.SupervisorRequirements{InvigilatorID: 1002, PartTime: 0.5})
	// targets A 240, B 120: 20 off on both sides
	wantNoFindings(t, runInvigilationConstraints(t, f))
}

// A person in a free semester owes nothing; every minute is too much beyond the
// tolerance.
func TestInvigilationConstraintsFreeSemester(t *testing.T) {
	f := constraintsFixture(t, 120, 120)
	f.requirement(&zpa.SupervisorRequirements{InvigilatorID: 1002, PartTime: 1, FreeSemester: 1})
	assignCrosswise(t, f, 120, 120) // A 180, B 180; A owes 360

	got := wantFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelWarning, 2,
		"Prof. B hat 180 Minuten Aufsicht bei einem Soll von 0 Minuten",
		"Prof. A hat 180 Minuten Aufsicht bei einem Soll von 360 Minuten")
	if findingsOfInvigilator(got, 1002) != 1 {
		t.Errorf("want one finding for B:%s", dumpFindings(runInvigilationConstraints(t, f)))
	}
}

// --- excluded days ----------------------------------------------------------------

func TestInvigilationConstraintsExcludedDay(t *testing.T) {
	for name, tc := range map[string]struct {
		excluded time.Time
		want     int
	}{
		"noon (GUI)":            {time.Date(2027, 1, 26, 12, 0, 0, 0, time.Local), 1},
		"local midnight":        {time.Date(2027, 1, 26, 0, 0, 0, 0, time.Local), 1},
		"midnight UTC":          {time.Date(2027, 1, 26, 0, 0, 0, 0, time.UTC), 1},
		"local midnight as UTC": {time.Date(2027, 1, 25, 23, 0, 0, 0, time.UTC), 1},
		"day before":            {time.Date(2027, 1, 25, 12, 0, 0, 0, time.Local), 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := constraintsFixture(t, 180, 60)
			assignCrosswise(t, f, 180, 60)
			// time.Local is Berlin only once the fixture exists: rebuild the local dates
			excluded := tc.excluded
			if tc.excluded.Location() != time.UTC {
				excluded = time.Date(tc.excluded.Year(), tc.excluded.Month(), tc.excluded.Day(), tc.excluded.Hour(), 0, 0, 0, time.Local)
			}
			f.constraints(&model.InvigilatorConstraints{TeacherID: 1001, ExcludedDates: []time.Time{excluded}})

			r := runInvigilationConstraints(t, f)
			if tc.want == 0 {
				wantNoFindings(t, r)
				return
			}
			onlyFindings(t, r, model.ValidationLevelError, 1, "Prof. A ist am Di 26.01. 08:30 für Raum R1 eingeteilt, hat diesen Tag bzw. diesen Termin aber gesperrt")
		})
	}
}

func TestInvigilationConstraintsExcludedDayFromZPA(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	assignCrosswise(t, f, 180, 60)
	f.requirement(&zpa.SupervisorRequirements{InvigilatorID: 1002, PartTime: 1, ExcludedDates: []string{"27.01.27"}})

	onlyFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelError, 1, "Prof. B ist am Mi 27.01. 08:30 für Raum R2")
}

// --- time windows -----------------------------------------------------------------

// A takes R1 on Di 26.01. from 08:30 to 11:30.
func TestInvigilationConstraintsTimeWindow(t *testing.T) {
	window := func(t *testing.T, date, from, until string) *model.InvigilationTimeWindow {
		w := &model.InvigilationTimeWindow{Date: ivAt(t, date+" 12:00")}
		if from != "" {
			w.From = ptr(ivAt(t, date+" "+from))
		}
		if until != "" {
			w.Until = ptr(ivAt(t, date+" "+until))
		}
		return w
	}
	cases := []struct {
		name              string
		date, from, until string
		wantErr           bool
	}{
		{"exactly the duty", "2027-01-26", "08:30", "11:30", false},
		{"ends one minute too early", "2027-01-26", "08:30", "11:29", true},
		{"begins one minute too late", "2027-01-26", "08:31", "11:30", true},
		{"only from, fits", "2027-01-26", "08:30", "", false},
		{"only from, too late", "2027-01-26", "09:00", "", true},
		{"only until, fits", "2027-01-26", "", "11:30", false},
		{"only until, too early", "2027-01-26", "", "11:00", true},
		{"window on another day", "2027-01-28", "14:00", "16:00", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := constraintsFixture(t, 180, 60)
			assignCrosswise(t, f, 180, 60)
			f.constraints(&model.InvigilatorConstraints{TeacherID: 1001,
				TimeWindows: []*model.InvigilationTimeWindow{window(t, tc.date, tc.from, tc.until)}})

			r := runInvigilationConstraints(t, f)
			if !tc.wantErr {
				wantNoFindings(t, r)
				return
			}
			onlyFindings(t, r, model.ValidationLevelError, 1, "Prof. A ist am Di 26.01. für Raum R1 eingeteilt (08:30–11:30 Uhr)", "außerhalb der Zeiten")
		})
	}
}

// The reserve lasts as long as the longest exam at its time, so a window that
// fits a short room does not fit the reserve.
func TestInvigilationConstraintsTimeWindowReserve(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	assignCrosswise(t, f, 180, 60) // B has the reserve on day 1, 08:30-11:30
	f.constraints(&model.InvigilatorConstraints{TeacherID: 1002, TimeWindows: []*model.InvigilationTimeWindow{{
		Date: ivAt(t, "2027-01-26 12:00"), Until: ptr(ivAt(t, "2027-01-26 10:00")),
	}}})

	onlyFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelError, 1, "Prof. B", "die Reserveaufsicht eingeteilt (08:30–11:30 Uhr)")
}

// The days after the switch to summer time: the window is wall-clock time.
func TestInvigilationConstraintsTimeWindowAcrossDST(t *testing.T) {
	f := newInvigFixture(t, "2027-03-24", "2027-04-02")
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-03-29 08:30")
	f.exam(100, 2001, s, 90, ivRoom{name: "R1", duration: 90})
	f.invig(1001, "R1", s, 90)
	f.invig(1002, "", s, 90)
	set := func(until string) {
		f.constraints(&model.InvigilatorConstraints{TeacherID: 1001, TimeWindows: []*model.InvigilationTimeWindow{{
			Date: ivAt(t, "2027-03-29 12:00"), From: ptr(ivAt(t, "2027-03-29 08:30")), Until: ptr(ivAt(t, "2027-03-29 "+until)),
		}}})
	}

	set("10:00")
	wantNoFindings(t, runInvigilationConstraints(t, f))
	set("09:59")
	onlyFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelError, 1, "Mo 29.03.", "(08:30–10:00 Uhr)")
}

// --- own exam ---------------------------------------------------------------------

// A has an own exam in R3 at the time of the R1 duty (and no self-invigilation).
func TestInvigilationConstraintsOwnExam(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	f.teacher(1003, "Prof. C")
	f.exam(102, 1001, ivAt(t, "2027-01-26 08:30"), 60, ivRoom{name: "R3", duration: 60})
	assignCrosswise(t, f, 180, 60)
	f.invig(1003, "R3", ivAt(t, "2027-01-26 08:30"), 60)

	// (the minutes are unbalanced now, which only gives warnings)
	onlyErrors := wantFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelError, 1,
		"Prof. A ist am Di 26.01. 08:30 für Raum R1 eingeteilt, hat zu dieser Zeit aber eine eigene Prüfung")
	if findingsOfInvigilator(onlyErrors, 1001) != 1 {
		t.Errorf("the own-exam finding should name A")
	}
}

// Supervising one's own exam is the normal self-invigilation.
func TestInvigilationConstraintsSelfInvigilationIsFine(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-26 08:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.selfInvig(1001, "R1", s)
	f.invig(1002, "", s, 90)

	// the reserve (60 minutes) is the only work: B 60 of 30, A 0 of 30
	wantNoFindings(t, runInvigilationConstraints(t, f))
}

// An exam running into the next start time (an NTA extension) blocks that start
// time too; the start time after it is free again.
func TestInvigilationConstraintsOwnExamOverrunsIntoNextSlot(t *testing.T) {
	f := newStdInvigFixture(t)
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	f.exam(100, 1001, ivAt(t, "2027-01-26 08:30"), 90,
		ivRoom{name: "R1", duration: 90}, ivRoom{name: "R9", duration: 150}) // R9 until 11:00
	f.exam(101, 2001, ivAt(t, "2027-01-26 10:30"), 60, ivRoom{name: "R2", duration: 60})
	f.exam(102, 2001, ivAt(t, "2027-01-26 12:30"), 60, ivRoom{name: "R3", duration: 60})
	f.invig(1002, "R1", ivAt(t, "2027-01-26 08:30"), 90)
	f.invig(1001, "R2", ivAt(t, "2027-01-26 10:30"), 60)
	f.invig(1001, "R3", ivAt(t, "2027-01-26 12:30"), 60)

	r := runInvigilationConstraints(t, f)
	got := findingsAt(r, model.ValidationLevelError)
	own := 0
	for _, g := range got {
		if g.InvigilatorID != nil && *g.InvigilatorID == 1001 {
			own++
		}
	}
	if own != 1 {
		t.Errorf("want exactly one finding for A (the 10:30 duty during the overrun):%s", dumpFindings(r))
	}
	wantFindings(t, r, model.ValidationLevelError, 1, "Prof. A ist am Di 26.01. 10:30 für Raum R2 eingeteilt, hat zu dieser Zeit aber eine eigene Prüfung")
}

// --- one place at a time, break --------------------------------------------------

// CURRENT BEHAVIOUR, questionable: two duties at once are reported twice -- as
// "mehrfach gleichzeitig" and as a missing break, the latter with the times in
// a confusing order ("R1 endet um 11:30, die Reserveaufsicht beginnt um 08:30").
func TestInvigilationConstraintsTwoDutiesAtOnce(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	day1, day2 := ivAt(t, "2027-01-26 08:30"), ivAt(t, "2027-01-27 08:30")
	f.invig(1001, "R1", day1, 180)
	f.invig(1001, "", day1, 180)
	f.invig(1002, "R2", day2, 60)
	f.invig(1001, "", day2, 60)

	r := runInvigilationConstraints(t, f)
	got := wantFindings(t, r, model.ValidationLevelError, 2,
		"Prof. A ist am Di 26.01. 08:30 mehrfach gleichzeitig eingeteilt",
		"Prof. A hat am Di 26.01. zwei Aufsichten zu dicht hintereinander")
	if findingsOfInvigilator(got, 1001) != 2 {
		t.Errorf("both findings should name A:%s", dumpFindings(r))
	}
}

func TestInvigilationConstraintsBreak(t *testing.T) {
	f := newStdInvigFixture(t)
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	f.exam(100, 2001, ivAt(t, "2027-01-26 08:30"), 90, ivRoom{name: "R1", duration: 90}) // ends 10:00
	f.exam(101, 2001, ivAt(t, "2027-01-26 10:30"), 90, ivRoom{name: "R2", duration: 90})
	f.invig(1001, "R1", ivAt(t, "2027-01-26 08:30"), 90)
	f.invig(1001, "R2", ivAt(t, "2027-01-26 10:30"), 90)
	f.invig(1002, "", ivAt(t, "2027-01-26 08:30"), 90)
	f.invig(1002, "", ivAt(t, "2027-01-26 10:30"), 90) // reserve 08:30 ends 10:00 too

	f.p.semesterConfig.TimelagMin = 30
	wantNoFindings(t, runInvigilationConstraints(t, f))
	f.p.semesterConfig.TimelagMin = 31
	onlyFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelError, 2,
		"Prof. A hat am Di 26.01. zwei Aufsichten zu dicht hintereinander: die Aufsicht in Raum R1 endet um 10:00, die Aufsicht in Raum R2 beginnt um 10:30. Nötig sind mindestens 31 Minuten",
		"Prof. B hat am Di 26.01. zwei Aufsichten zu dicht hintereinander")
}

// --- coverage and stale invigilations ---------------------------------------------

func TestInvigilationConstraintsOpenPosition(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	day1, day2 := ivAt(t, "2027-01-26 08:30"), ivAt(t, "2027-01-27 08:30")
	f.invig(1001, "R1", day1, 180)
	f.invig(1002, "", day1, 180)
	f.invig(1002, "R2", day2, 60)
	// reserve on day 2 open: A 180 of 180, B 120 of 180

	onlyFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelWarning, 1, "Für die Reserveaufsicht am Mi 27.01. 08:30 ist niemand eingeteilt")
}

// An invigilation for a room in which no exam is planned any more.
func TestInvigilationConstraintsStaleInvigilation(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	assignCrosswise(t, f, 180, 60)
	f.invig(1002, "R7", ivAt(t, "2027-01-28 10:30"), 60)

	onlyFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelWarning, 1,
		"Prof. B ist am Do 28.01. 10:30 für Raum R7 eingeteilt, dort ist zu dieser Zeit aber keine Prüfung mehr geplant")
}

// CURRENT BEHAVIOUR, questionable: an exam at a start time off the grid (e.g. fixed
// at 11:00) has no position in the invigilation problem, so its invigilation is
// reported as if the exam were gone ("keine Prüfung mehr geplant"), and nothing
// reports the room as uncovered.
func TestInvigilationConstraintsOffGridExam(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	assignCrosswise(t, f, 180, 60)
	offGrid := ivAt(t, "2027-01-28 11:00")
	f.exam(102, 2001, offGrid, 60, ivRoom{name: "R3", duration: 60})
	f.invig(1002, "R3", offGrid, 60)

	onlyFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelWarning, 1,
		"Prof. B ist am Do 28.01. 11:00 für Raum R3 eingeteilt, dort ist zu dieser Zeit aber keine Prüfung mehr geplant")
}

// CURRENT BEHAVIOUR, questionable: a person outside the invigilator pool (here:
// marked "macht keine Aufsicht") who is assigned anyway is reported as an
// "Unbekannte Aufsichtsperson" with the excluded-day message ("hat diesen Tag bzw.
// diesen Termin aber gesperrt"), although the teacher is known by name -- which
// sends the planner looking for an excluded day that does not exist.
func TestInvigilationConstraintsPersonOutsideThePool(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	f.teacher(1003, "Prof. C")
	f.constraints(&model.InvigilatorConstraints{TeacherID: 1003, IsNotInvigilator: true})
	day1, day2 := ivAt(t, "2027-01-26 08:30"), ivAt(t, "2027-01-27 08:30")
	f.invig(1001, "R1", day1, 180)
	f.invig(1002, "", day1, 180)
	f.invig(1002, "R2", day2, 60)
	f.invig(1003, "", day2, 60)

	r := runInvigilationConstraints(t, f)
	wantFindings(t, r, model.ValidationLevelError, 1, "Unbekannte Aufsichtsperson (ZPA-Nr. 1003) ist am Mi 27.01. 08:30 für die Reserveaufsicht eingeteilt, hat diesen Tag bzw. diesen Termin aber gesperrt")
}

// --- pre-planned invigilations ----------------------------------------------------

func TestInvigilationConstraintsPrePlannedHonoured(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	assignCrosswise(t, f, 180, 60)
	f.prePlan(1001, "R1", ivAt(t, "2027-01-26 08:30"))
	f.prePlan(1001, "", ivAt(t, "2027-01-27 08:30"))

	wantNoFindings(t, runInvigilationConstraints(t, f))
}

func TestInvigilationConstraintsPrePlannedOverridden(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	assignCrosswise(t, f, 180, 60)
	f.prePlan(1002, "R1", ivAt(t, "2027-01-26 08:30"))

	onlyFindings(t, runInvigilationConstraints(t, f), model.ValidationLevelError, 1,
		"Prof. B ist am Di 26.01. 08:30 für Raum R1 vorgeplant, eingeteilt ist dort aber Prof. A")
}

func TestInvigilationConstraintsPrePlannedButEmpty(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	day1, day2 := ivAt(t, "2027-01-26 08:30"), ivAt(t, "2027-01-27 08:30")
	f.invig(1001, "R1", day1, 180)
	f.invig(1002, "", day1, 180)
	f.invig(1002, "R2", day2, 60)
	f.prePlan(1001, "", day2)

	r := runInvigilationConstraints(t, f)
	wantFindings(t, r, model.ValidationLevelError, 1, "Prof. A ist am Mi 27.01. 08:30 für die Reserveaufsicht vorgeplant, im Aufsichtsplan ist dort aber niemand eingeteilt")
	wantFindings(t, r, model.ValidationLevelWarning, 1, "niemand eingeteilt")
}

// A pre-planned invigilation whose room is no longer planned at that time is a
// finding of its own; the rest of the plan is still checked.
func TestInvigilationConstraintsPrePlannedWithoutExam(t *testing.T) {
	f := constraintsFixture(t, 180, 60)
	assignCrosswise(t, f, 180, 60)
	f.constraints(&model.InvigilatorConstraints{TeacherID: 1001, ExcludedDates: []time.Time{ivAt(t, "2027-01-26 12:00")}})
	f.prePlan(1002, "R7", ivAt(t, "2027-01-28 10:30"))

	r := runInvigilationConstraints(t, f)
	onlyFindings(t, r, model.ValidationLevelError, 2,
		"Prof. B ist am Do 28.01. 10:30 für Raum R7 vorgeplant, dort ist zu dieser Zeit aber keine Prüfung geplant",
		"Prof. A ist am Di 26.01. 08:30 für Raum R1 eingeteilt, hat diesen Tag bzw. diesen Termin aber gesperrt")
}
