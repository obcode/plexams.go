package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/zpa"
)

// Database-backed tests of ValidateInvigilatorRequirements: excluded days, two
// duties at once, and duties while the person's own exam runs.

func runInvigilatorRequirements(t *testing.T, f *invigFixture) *model.ValidationReport {
	t.Helper()
	r, err := f.p.ValidateInvigilatorRequirements(newDiscardReporter())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestInvigilatorRequirementsSkipsWithoutInvigilations(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.exam(100, 1001, ivAt(t, "2027-01-26 10:30"), 90, ivRoom{name: "R1", duration: 90})

	r := runInvigilatorRequirements(t, f)
	if !r.Skipped || !r.Ok {
		t.Errorf("want a skipped, ok report, got skipped=%v ok=%v", r.Skipped, r.Ok)
	}
}

func TestInvigilatorRequirementsCleanPlan(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-26 10:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.selfInvig(1001, "R1", s)
	f.invig(1002, "", s, 90)
	// excluded day on another date
	f.requirement(&zpa.SupervisorRequirements{InvigilatorID: 1002, PartTime: 1, ExcludedDates: []string{"27.01.27"}})
	f.constraints(&model.InvigilatorConstraints{TeacherID: 1002, ExcludedDates: []time.Time{ivAt(t, "2027-01-25 12:00")}})

	wantNoFindings(t, runInvigilatorRequirements(t, f))
}

// The ZPA sends excluded days as "02.01.06" strings.
func TestInvigilatorRequirementsExcludedDayFromZPA(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-26 08:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.invig(1002, "R1", s, 90)
	f.requirement(&zpa.SupervisorRequirements{InvigilatorID: 1002, PartTime: 1, ExcludedDates: []string{"26.01.27"}})

	got := onlyFindings(t, runInvigilatorRequirements(t, f), model.ValidationLevelError, 1, "Prof. B", "Di 26.01.", "Sperrtag")
	if len(got) == 1 && (got[0].InvigilatorID == nil || *got[0].InvigilatorID != 1002) {
		t.Errorf("finding should name invigilator 1002, got %v", got[0].InvigilatorID)
	}
}

// An excluded day is a date, not a day of the year: the same day a year earlier
// (a leftover in the ZPA or in the constraints) does not exclude anything now.
func TestInvigilatorRequirementsExcludedDayOfAnotherYear(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-26 08:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.invig(1002, "R1", s, 90)
	f.requirement(&zpa.SupervisorRequirements{InvigilatorID: 1002, PartTime: 1, ExcludedDates: []string{"26.01.26"}})
	f.constraints(&model.InvigilatorConstraints{TeacherID: 1002, ExcludedDates: []time.Time{ivAt(t, "2026-01-26 12:00")}})

	wantNoFindings(t, runInvigilatorRequirements(t, f))
	invigilators, err := f.p.InvigilatorsWithReq(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, inv := range invigilators {
		if len(inv.Requirements.ExcludedDays) != 0 {
			t.Errorf("%s: excluded days %v, want none", inv.Teacher.Fullname, inv.Requirements.ExcludedDays)
		}
	}
}

// Excluded days from the GUI are stored at noon; older data may hold local midnight
// or midnight UTC. All of them mean the same calendar day, and the day after is free.
func TestInvigilatorRequirementsExcludedDayAnyTimeOfDay(t *testing.T) {
	cases := map[string]struct {
		excluded func(t *testing.T) time.Time
		want     int
	}{
		"noon (GUI)":            {func(t *testing.T) time.Time { return ivAt(t, "2027-01-28 12:00") }, 1},
		"local midnight":        {func(t *testing.T) time.Time { return ivAt(t, "2027-01-28 00:00") }, 1},
		"midnight UTC":          {func(*testing.T) time.Time { return time.Date(2027, 1, 28, 0, 0, 0, 0, time.UTC) }, 1},
		"local midnight as UTC": {func(*testing.T) time.Time { return time.Date(2027, 1, 27, 23, 0, 0, 0, time.UTC) }, 1},
		"last minute of day":    {func(t *testing.T) time.Time { return ivAt(t, "2027-01-28 23:59") }, 1},
		"day before":            {func(t *testing.T) time.Time { return ivAt(t, "2027-01-27 12:00") }, 0},
		"day after":             {func(t *testing.T) time.Time { return ivAt(t, "2027-01-29 12:00") }, 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newStdInvigFixture(t)
			f.teacher(1001, "Prof. A")
			f.teacher(1002, "Prof. B")
			s := ivAt(t, "2027-01-28 14:30")
			f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
			f.invig(1002, "R1", s, 90)
			f.constraints(&model.InvigilatorConstraints{TeacherID: 1002, ExcludedDates: []time.Time{tc.excluded(t)}})

			r := runInvigilatorRequirements(t, f)
			if tc.want == 0 {
				wantNoFindings(t, r)
				return
			}
			onlyFindings(t, r, model.ValidationLevelError, tc.want, "Prof. B", "Do 28.01.")
		})
	}
}

// A reserve duty on an excluded day counts like a room duty.
func TestInvigilatorRequirementsExcludedDayReserve(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-02-05 12:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.invig(1002, "", s, 90)
	f.constraints(&model.InvigilatorConstraints{TeacherID: 1002, ExcludedDates: []time.Time{ivAt(t, "2027-02-05 12:00")}})

	onlyFindings(t, runInvigilatorRequirements(t, f), model.ValidationLevelError, 1, "Fr 05.02.")
}

// The days right after the switch to summer time (Sunday 28.03.2027): a day stored
// at noon or midnight UTC must still be recognised.
func TestInvigilatorRequirementsExcludedDayAcrossDST(t *testing.T) {
	for name, excluded := range map[string]func(t *testing.T) time.Time{
		"noon":         func(t *testing.T) time.Time { return ivAt(t, "2027-03-29 12:00") },
		"midnight UTC": func(*testing.T) time.Time { return time.Date(2027, 3, 29, 0, 0, 0, 0, time.UTC) },
		"local midnight as UTC": func(*testing.T) time.Time {
			return time.Date(2027, 3, 28, 22, 0, 0, 0, time.UTC) // 00:00 CEST
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newInvigFixture(t, "2027-03-24", "2027-04-02")
			f.teacher(1001, "Prof. A")
			f.teacher(1002, "Prof. B")
			before := ivAt(t, "2027-03-26 08:30")
			after := ivAt(t, "2027-03-29 08:30")
			f.exam(100, 1001, before, 90, ivRoom{name: "R1", duration: 90})
			f.exam(101, 1001, after, 90, ivRoom{name: "R2", duration: 90})
			f.invig(1002, "R1", before, 90)
			f.invig(1002, "R2", after, 90)
			f.constraints(&model.InvigilatorConstraints{TeacherID: 1002, ExcludedDates: []time.Time{excluded(t)}})

			onlyFindings(t, runInvigilatorRequirements(t, f), model.ValidationLevelError, 1, "Mo 29.03.")
		})
	}
}

func TestInvigilatorRequirementsTwoDutiesAtOnce(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-26 10:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90}, ivRoom{name: "R2", duration: 90})
	f.invig(1002, "R1", s, 90)
	f.invig(1002, "", s, 90)

	got := onlyFindings(t, runInvigilatorRequirements(t, f), model.ValidationLevelError, 1, "Prof. B", "mehr als eine Aufsicht gleichzeitig")
	if len(got) == 1 && (got[0].Starttime == nil || !got[0].Starttime.Equal(s)) {
		t.Errorf("finding should carry the start time %v, got %v", s, got[0].Starttime)
	}
}

// Duties one after the other are fine (the gap is another validator's business),
// and three at once are reported twice -- once per extra duty.
func TestInvigilatorRequirementsDutiesAtDifferentTimes(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s1 := ivAt(t, "2027-01-26 08:30")
	s2 := ivAt(t, "2027-01-26 10:30")
	f.exam(100, 1001, s1, 90, ivRoom{name: "R1", duration: 90})
	f.exam(101, 1001, s2, 90, ivRoom{name: "R1", duration: 90})
	f.invig(1002, "R1", s1, 90)
	f.invig(1002, "R1", s2, 90)
	wantNoFindings(t, runInvigilatorRequirements(t, f))

	f.exam(102, 1001, s2, 90, ivRoom{name: "R2", duration: 90}, ivRoom{name: "R3", duration: 90})
	f.invig(1002, "R2", s2, 90)
	f.invig(1002, "R3", s2, 90)
	onlyFindings(t, runInvigilatorRequirements(t, f), model.ValidationLevelError, 2, "mehr als eine Aufsicht gleichzeitig")
}

// Invigilating the room of one's own exam is the normal self-invigilation.
func TestInvigilatorRequirementsSelfInvigilationIsFine(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-26 10:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.selfInvig(1001, "R1", s)
	f.invig(1002, "", s, 90)

	wantNoFindings(t, runInvigilatorRequirements(t, f))
}

// Reserve while one's own exam runs: the examiner is bound to their exam. Exams
// without constraints (the normal case) have nil Constraints.
func TestInvigilatorRequirementsReserveDuringOwnExam(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	s := ivAt(t, "2027-01-26 10:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.selfInvig(1001, "R1", s)
	f.invig(1001, "", s, 90)

	r := runInvigilatorRequirements(t, f)
	got := wantFindings(t, r, model.ValidationLevelError, 2, "als Reserveaufsicht eingeteilt", "Modul 100", "mehr als eine Aufsicht gleichzeitig")
	for _, g := range got {
		if g.Ancode != nil && *g.Ancode != 100 {
			t.Errorf("finding names ancode %d, want 100", *g.Ancode)
		}
	}
}

// The own exam runs in several rooms: the examiner takes no duty at all then.
func TestInvigilatorRequirementsDutyDuringOwnMultiRoomExam(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-26 10:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90}, ivRoom{name: "R2", duration: 90})
	f.exam(101, 1002, s, 60, ivRoom{name: "R3", duration: 60})
	f.invig(1001, "R3", s, 60)

	onlyFindings(t, runInvigilatorRequirements(t, f), model.ValidationLevelError, 1, "Prof. A", "in mehreren Räumen", "R1, R2")
}

// An own exam at another time of the same day is no conflict for this validator.
func TestInvigilatorRequirementsOwnExamAtAnotherTime(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	f.exam(100, 1001, ivAt(t, "2027-01-26 08:30"), 90, ivRoom{name: "R1", duration: 90}, ivRoom{name: "R2", duration: 90})
	s := ivAt(t, "2027-01-26 12:30")
	f.exam(101, 1002, s, 60, ivRoom{name: "R3", duration: 60})
	f.invig(1001, "", s, 60)

	wantNoFindings(t, runInvigilatorRequirements(t, f))
}

// CURRENT BEHAVIOUR, questionable: an examiner whose own exam runs in ONE room but
// who is assigned to a DIFFERENT room at the same time (and has no stored
// self-invigilation, e.g. because the self-invigilations were not prepared again)
// is not reported here -- only a reserve duty or an own exam in several rooms is.
// ValidateInvigilationConstraints reports it ("eigene Prüfung"), see
// TestInvigilationConstraintsOwnExam.
func TestInvigilatorRequirementsOtherRoomDuringOwnSingleRoomExam(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-26 10:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.exam(101, 1002, s, 90, ivRoom{name: "R2", duration: 90})
	f.invig(1001, "R2", s, 90)

	wantNoFindings(t, runInvigilatorRequirements(t, f))
}

// A person without any duty, and a person with an excluded day but no duty on it,
// raise nothing.
func TestInvigilatorRequirementsPeopleWithoutDuty(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	f.teacher(1003, "Prof. C")
	s := ivAt(t, "2027-01-26 10:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.invig(1002, "R1", s, 90)
	f.requirement(&zpa.SupervisorRequirements{InvigilatorID: 1003, PartTime: 1, ExcludedDates: []string{"26.01.27"}})
	f.constraints(&model.InvigilatorConstraints{TeacherID: 1003, ExcludedDates: []time.Time{ivAt(t, "2027-01-26 12:00")}})

	wantNoFindings(t, runInvigilatorRequirements(t, f))
}

// The requirements of an invigilator list the times and days of their own exams
// (the planning page shows them, and InvigilatorsForDay prefers those days).
// The examer is looked up inside the cached assembled exam.
func TestInvigilatorKnowsOwnExamTimes(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-27 10:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})

	invigilators, err := f.p.InvigilatorsWithReq(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(invigilators) != 2 {
		t.Fatalf("want 2 invigilators, got %d", len(invigilators))
	}
	for _, inv := range invigilators {
		reqs := inv.Requirements
		switch inv.Teacher.ID {
		case 1001:
			if len(reqs.ExamTimes) != 1 || !reqs.ExamTimes[0].From.Equal(s) || !reqs.ExamTimes[0].Until.Equal(s.Add(90*time.Minute)) {
				t.Errorf("examer: exam times = %+v, want one from %v for 90 min", reqs.ExamTimes, s)
			}
			if len(reqs.ExamDays) != 1 || reqs.ExamDays[0] != 3 {
				t.Errorf("examer: exam days = %v, want [3] (Mi 27.01.)", reqs.ExamDays)
			}
		case 1002:
			if len(reqs.ExamTimes) != 0 || len(reqs.ExamDays) != 0 {
				t.Errorf("non-examer: exam times %v, days %v; want none", reqs.ExamTimes, reqs.ExamDays)
			}
		}
	}
}
