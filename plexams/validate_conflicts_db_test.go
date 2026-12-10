package plexams

import (
	"strings"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// Database-backed tests for ValidateConflicts. The fixture uses examGap 30 min,
// notTooClose 180 min (start to start, same day) and a cross-campus gap of 120 min.
// Severity: overlap = error, too close = warning, same day = info, next day = nothing.

func runConflicts(t *testing.T, f *valFixture, onlyPlannedByMe bool, ancode int) *model.ValidationReport {
	t.Helper()
	r, err := f.p.ValidateConflicts(onlyPlannedByMe, ancode, newDiscardReporter())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestValidateConflictsSkipsWithoutPlan(t *testing.T) {
	f := newValFixture(t)
	if err := f.pg.SetPlanningCondition(f.ctx, condExamScheduleGenerated, false); err != nil {
		t.Fatal(err)
	}
	if r := runConflicts(t, f, false, 0); !r.Skipped {
		t.Errorf("want a skipped report without a generated plan, got %+v", r)
	}
}

// Two 90-minute exams of one student, the second one at various times.
func TestValidateConflictsProximity(t *testing.T) {
	first := bt(2027, 1, 26, 10, 30) // 10:30-12:00
	cases := []struct {
		name               string
		second             int // minutes after the first start
		errs, warns, infos int
		substr             string
	}{
		{"same slot", 0, 1, 0, 0, "Zeitkonflikt"},
		{"overlapping", 60, 1, 0, 0, "Zeitkonflikt"},
		{"back to back, no break", 90, 1, 0, 0, "Zeitkonflikt"},
		{"break one minute short of the gap", 90 + 29, 1, 0, 0, "Zeitkonflikt"},
		{"break exactly the gap", 90 + 30, 0, 1, 0, "Zu nah"},
		{"next grid slot (12:30)", 120, 0, 1, 0, "Zu nah"},
		{"start one minute below notTooClose", 179, 0, 1, 0, "Zu nah"},
		{"start exactly notTooClose apart", 180, 0, 0, 1, "Selber Tag"},
		{"same day, 16:30", 360, 0, 0, 1, "Selber Tag"},
		{"next day, first slot", 22 * 60, 0, 0, 0, ""},
		{"next day, same time", 24 * 60, 0, 0, 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newValFixture(t)
			f.exam(100, 90)
			f.exam(101, 90)
			f.commit()
			f.place(100, first)
			f.place(101, first.Add(minutes(c.second)))
			f.students(student("00000001", 100, 101))
			r := runConflicts(t, f, false, 0)
			wantLevels(t, r, c.errs, c.warns, c.infos)
			if c.substr != "" {
				fd := wantFinding(t, r, levelOf(c.errs, c.warns), c.substr)
				if fd != nil && (fd.Ancode == nil || *fd.Ancode != 100 || len(fd.RelatedAncodes) != 1 || fd.RelatedAncodes[0] != 101) {
					t.Errorf("finding should name 100 and 101 (earlier first): %+v", fd)
				}
			}
		})
	}
}

// The second exam is the earlier one: the finding names the earlier exam first, and the
// proximity is computed from the earlier exam's end.
func TestValidateConflictsOrderByTime(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.exam(101, 120)
	f.commit()
	f.place(100, bt(2027, 1, 26, 12, 30))
	f.place(101, bt(2027, 1, 26, 10, 30)) // 10:30-12:30, no break before 12:30
	f.students(student("00000001", 100, 101))
	r := runConflicts(t, f, false, 0)
	wantLevels(t, r, 1, 0, 0)
	if fd := wantFinding(t, r, model.ValidationLevelError, "Zeitkonflikt"); fd != nil && *fd.Ancode != 101 {
		t.Errorf("want the earlier exam 101 first, got %d", *fd.Ancode)
	}
}

func TestValidateConflictsNoStudentNoConflict(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.exam(101, 90)
	f.commit()
	f.place(100, bt(2027, 1, 26, 10, 30))
	f.place(101, bt(2027, 1, 26, 10, 30))
	f.students(student("00000001", 100), student("00000002", 101))
	wantLevels(t, runConflicts(t, f, false, 0), 0, 0, 0)
}

// The affected students of one pair are grouped into one finding.
func TestValidateConflictsCountsStudentsPerPair(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.exam(101, 90)
	f.commit()
	f.place(100, bt(2027, 1, 26, 10, 30))
	f.place(101, bt(2027, 1, 26, 10, 30))
	f.students(student("00000001", 100, 101), student("00000002", 100, 101), student("00000003", 101))
	r := runConflicts(t, f, false, 0)
	wantLevels(t, r, 1, 0, 0)
	wantFinding(t, r, model.ValidationLevelError, "2 Studierende schreiben")
}

// An NTA time extension makes the student's own exam longer: 90 min + 50 % = 135 min
// leaves no break before the 12:30 exam, while it is only "too close" for the others.
func TestValidateConflictsNTAExtension(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.exam(101, 90)
	f.nta(100, "00000001", 50)
	f.commit()
	f.place(100, bt(2027, 1, 26, 10, 30))
	f.place(101, bt(2027, 1, 26, 12, 30))
	f.students(student("00000001", 100, 101))
	r := runConflicts(t, f, false, 0)
	wantLevels(t, r, 1, 0, 0)
	wantFinding(t, r, model.ValidationLevelError, "Zeitkonflikt")

	// another student's NTA must not make this student's pair an overlap
	g := newValFixture(t)
	g.exam(100, 90)
	g.exam(101, 90)
	g.nta(100, "00000009", 50)
	g.commit()
	g.place(100, bt(2027, 1, 26, 10, 30))
	g.place(101, bt(2027, 1, 26, 12, 30))
	g.students(student("00000001", 100, 101))
	wantLevels(t, runConflicts(t, g, false, 0), 0, 1, 0)
}

// Two exams at different campuses need the cross-campus gap (120 min) between them:
// 12:00 -> 12:30 is enough on one campus (too close) but an overlap across campuses.
func TestValidateConflictsCrossCampusGap(t *testing.T) {
	pasing := "Campus Pasing"
	for name, c := range map[string]struct {
		loc100, loc101 *string
		second         int
		errs, warns    int
		infos          int
	}{
		"same campus":               {nil, nil, 120, 0, 1, 0},
		"both in Pasing":            {&pasing, &pasing, 120, 0, 1, 0},
		"different campuses":        {nil, &pasing, 120, 1, 0, 0},
		"different campuses, 13:30": {&pasing, nil, 180, 1, 0, 0}, // break 90 < 120
		"different campuses, 14:30": {&pasing, nil, 240, 0, 0, 1}, // break 150 >= 120
		"different campuses, 15:00": {nil, &pasing, 270, 0, 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newValFixture(t)
			f.exam(100, 90)
			f.exam(101, 90)
			f.commit()
			if c.loc100 != nil {
				f.constrain(100, &model.Constraints{Location: c.loc100})
			}
			if c.loc101 != nil {
				f.constrain(101, &model.Constraints{Location: c.loc101})
			}
			first := bt(2027, 1, 26, 10, 30)
			f.place(100, first)
			f.place(101, first.Add(minutes(c.second)))
			f.students(student("00000001", 100, 101))
			wantLevels(t, runConflicts(t, f, false, 0), c.errs, c.warns, c.infos)
		})
	}
}

// Accepted student decisions downgrade a conflict to info -- only for the students
// accepted; a veto does not.
func TestValidateConflictsAcceptedDecisions(t *testing.T) {
	setup := func(t *testing.T) *valFixture {
		f := newValFixture(t)
		f.exam(100, 90)
		f.exam(101, 90)
		f.exam(102, 90) // not planned, only for a decision on another pair
		f.commit()
		f.place(100, bt(2027, 1, 26, 10, 30))
		f.place(101, bt(2027, 1, 26, 10, 30))
		f.students(student("00000001", 100, 101), student("00000002", 100, 101))
		return f
	}
	decide := func(t *testing.T, f *valFixture, a, b int, mtknr string, d model.ConflictDecision) {
		t.Helper()
		if _, err := f.p.SetStudentConflictDecision(f.ctx, a, b, mtknr, d); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("none accepted", func(t *testing.T) {
		f := setup(t)
		wantLevels(t, runConflicts(t, f, false, 0), 1, 0, 0)
	})
	t.Run("one of two accepted", func(t *testing.T) {
		f := setup(t)
		decide(t, f, 101, 100, "00000001", model.ConflictDecisionAccept) // reversed order
		r := runConflicts(t, f, false, 0)
		wantLevels(t, r, 1, 0, 0)
		wantFinding(t, r, model.ValidationLevelError, "1 Studierende schreiben")
		wantFinding(t, r, model.ValidationLevelError, "Weitere 1 sind akzeptiert")
	})
	t.Run("all accepted", func(t *testing.T) {
		f := setup(t)
		decide(t, f, 100, 101, "00000001", model.ConflictDecisionAccept)
		decide(t, f, 100, 101, "00000002", model.ConflictDecisionAccept)
		r := runConflicts(t, f, false, 0)
		wantLevels(t, r, 0, 0, 1)
		wantFinding(t, r, model.ValidationLevelInfo, "Akzeptiert")
	})
	t.Run("veto is not an acceptance", func(t *testing.T) {
		f := setup(t)
		decide(t, f, 100, 101, "00000001", model.ConflictDecisionVeto)
		decide(t, f, 100, 101, "00000002", model.ConflictDecisionVeto)
		wantLevels(t, runConflicts(t, f, false, 0), 1, 0, 0)
	})
	t.Run("acceptance of another pair does not count", func(t *testing.T) {
		f := setup(t)
		decide(t, f, 100, 102, "00000001", model.ConflictDecisionAccept)
		decide(t, f, 100, 102, "00000002", model.ConflictDecisionAccept)
		wantLevels(t, runConflicts(t, f, false, 0), 1, 0, 0)
	})
}

// sameSlot constraints and canShareSlot pairs allow the pair to share a slot: info.
func TestValidateConflictsAllowedPairs(t *testing.T) {
	setup := func(t *testing.T) *valFixture {
		f := newValFixture(t)
		f.exam(100, 90)
		f.exam(101, 90)
		f.commit()
		f.place(100, bt(2027, 1, 26, 10, 30))
		f.place(101, bt(2027, 1, 26, 10, 30))
		f.students(student("00000001", 100, 101))
		return f
	}
	t.Run("sameSlot constraint", func(t *testing.T) {
		f := setup(t)
		f.constrain(101, &model.Constraints{SameSlot: []int{100}})
		r := runConflicts(t, f, false, 0)
		wantLevels(t, r, 0, 0, 1)
		wantFinding(t, r, model.ValidationLevelInfo, "Erlaubt")
	})
	t.Run("canShareSlot", func(t *testing.T) {
		f := setup(t)
		if err := f.pg.UpsertCanShareSlot(f.ctx, 101, 100); err != nil {
			t.Fatal(err)
		}
		wantLevels(t, runConflicts(t, f, false, 0), 0, 0, 1)
	})
}

// Conflicts of repeaters are graded lower, as the generator accepts them automatically:
// "too close" becomes info, unless someone vetoed it; an overlap stays an error, because
// nobody can write two exams at once. Repeat means: the exam is a repeat exam, or the
// student is in a higher semester than the exam's groups.
func TestValidateConflictsRepeatExam(t *testing.T) {
	type stud struct {
		mtknr, group string
	}
	run := func(name string, repeater bool, groups []string, second time.Time, studs []stud, veto string, errs, warns, infos int, text string) {
		t.Run(name, func(t *testing.T) {
			f := newValFixture(t)
			e := f.exam(100, 90)
			e.IsRepeaterExam = repeater
			if groups != nil {
				e.Groups = groups
			}
			f.exam(101, 90)
			f.commit()
			f.place(100, bt(2027, 1, 26, 10, 30))
			f.place(101, second)
			all := make([]*model.Student, 0, len(studs))
			for _, s := range studs {
				st := student(s.mtknr, 100, 101)
				st.Group = s.group
				all = append(all, st)
			}
			f.students(all...)
			if veto != "" {
				if _, err := f.p.SetStudentConflictDecision(f.ctx, 100, 101, veto, model.ConflictDecisionVeto); err != nil {
					t.Fatal(err)
				}
			}
			r := runConflicts(t, f, false, 0)
			wantLevels(t, r, errs, warns, infos)
			if text != "" {
				if len(r.Findings) == 0 || !strings.Contains(r.Findings[0].Message, text) {
					t.Errorf("want a finding containing %q:%s", text, dumpFindings(r))
				}
			}
		})
	}
	tooClose := bt(2027, 1, 26, 12, 30)
	overlap := bt(2027, 1, 26, 11, 0)
	one := []stud{{"00000001", "IF1A"}}
	run("repeat exam, too close -> info", true, nil, tooClose, one, "", 0, 0, 1, "nur bei Wiederholung: 1 Studierende")
	run("repeat exam, overlap stays an error", true, nil, overlap, one, "", 1, 0, 0, "")
	run("repeat exam, vetoed -> warning again", true, nil, tooClose, one, "00000001", 0, 1, 0, "")
	run("higher semester than the exam -> info", false, []string{"IF1A"}, tooClose, []stud{{"00000001", "IF3A"}}, "", 0, 0, 1, "Wiederholungsprüfung")
	run("same semester -> warning", false, []string{"IF1A"}, tooClose, one, "", 0, 1, 0, "")
	run("repeater and regular student -> warning, repeater counted apart", false, []string{"IF1A"}, tooClose,
		[]stud{{"00000001", "IF1A"}, {"00000002", "IF3A"}}, "", 0, 1, 0, "Weitere 1 schreiben eine davon als Wiederholungsprüfung")
}

// A conflict with an exam planned by another faculty (not planned by me) is ours to
// fix: it is always reported, also with onlyPlannedByMe.
func TestValidateConflictsOneSideForeign(t *testing.T) {
	for _, only := range []bool{false, true} {
		f := newValFixture(t)
		f.exam(100, 90)
		f.exam(101, 90)
		f.commit()
		f.constrain(101, &model.Constraints{NotPlannedByMe: true})
		f.place(100, bt(2027, 1, 26, 10, 30))
		f.placeExternal(101, bt(2027, 1, 26, 10, 30))
		f.students(student("00000001", 100, 101))
		wantLevels(t, runConflicts(t, f, only, 0), 1, 0, 0)
	}
}

// A conflict between two foreign exams is not ours: dropped only with onlyPlannedByMe.
func TestValidateConflictsBothForeign(t *testing.T) {
	for only, errs := range map[bool]int{false: 1, true: 0} {
		f := newValFixture(t)
		f.exam(100, 90)
		f.external(90001, 90)
		f.commit()
		f.constrain(100, &model.Constraints{NotPlannedByMe: true})
		f.placeExternal(100, bt(2027, 1, 26, 10, 30))
		f.placeExternal(90001, bt(2027, 1, 26, 11, 0))
		f.students(student("00000001", 100, 90001))
		wantLevels(t, runConflicts(t, f, only, 0), errs, 0, 0)
	}
}

// An exam of another faculty at an off-grid time on the same day as ours.
func TestValidateConflictsForeignOffGrid(t *testing.T) {
	cases := []struct {
		name               string
		foreign            [2]int // hour, minute on 2027-01-26
		errs, warns, infos int
	}{
		{"13:30 after our 10:00", [2]int{13, 30}, 0, 0, 1},
		{"12:00 right after our 10:00-11:30", [2]int{12, 0}, 0, 1, 0},
		{"11:00 overlapping", [2]int{11, 0}, 1, 0, 0},
		{"next day 07:45", [2]int{24 + 7, 45}, 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newValFixture(t)
			f.exam(100, 90)
			f.external(90001, 60)
			f.commit()
			f.place(100, bt(2027, 1, 26, 10, 0))
			f.placeExternal(90001, bt(2027, 1, 26, 0, 0).Add(minutes(c.foreign[0]*60+c.foreign[1])))
			f.students(student("00000001", 100, 90001))
			for _, only := range []bool{false, true} {
				wantLevels(t, runConflicts(t, f, only, 0), c.errs, c.warns, c.infos)
			}
		})
	}
}

// Exams without a time (unplanned, or an external entry without time) never conflict.
func TestValidateConflictsUnplannedExam(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.exam(101, 90)
	f.exam(102, 90)
	f.commit()
	f.place(100, bt(2027, 1, 26, 10, 30))
	if _, err := f.pg.AddExamToSlot(f.ctx, &model.PlanEntry{Ancode: 102}); err != nil {
		t.Fatal(err)
	}
	f.students(student("00000001", 100, 101, 102))
	wantLevels(t, runConflicts(t, f, false, 0), 0, 0, 0)
}

// The ancode parameter restricts the report to the pairs containing that exam.
func TestValidateConflictsAncodeFilter(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.exam(101, 90)
	f.exam(102, 90)
	f.exam(103, 90)
	f.commit()
	f.place(100, bt(2027, 1, 26, 10, 30))
	f.place(101, bt(2027, 1, 26, 10, 30))
	f.place(102, bt(2027, 1, 27, 10, 30))
	f.place(103, bt(2027, 1, 27, 10, 30))
	f.students(student("00000001", 100, 101), student("00000002", 102, 103))

	wantLevels(t, runConflicts(t, f, false, 0), 2, 0, 0)
	r := runConflicts(t, f, false, 101)
	wantLevels(t, r, 1, 0, 0)
	if len(findingsFor(r, 101)) != 1 {
		t.Errorf("want the 100/101 pair%s", dumpFindings(r))
	}
	wantLevels(t, runConflicts(t, f, false, 999), 0, 0, 0)
}

// Across the switch to summer time (Sun 2027-03-28): Friday 16:30 and Monday 08:30 are
// days apart, Sunday 23:00 local and Monday 08:30 are on different days, and the gap
// is computed in real minutes.
func TestValidateConflictsAcrossDSTSwitch(t *testing.T) {
	cases := []struct {
		name               string
		first, second      [3]int // day, hour, minute in March 2027
		errs, warns, infos int
	}{
		{"Friday and Monday", [3]int{26, 16, 30}, [3]int{29, 8, 30}, 0, 0, 0},
		{"Sunday of the switch, same day", [3]int{28, 8, 30}, [3]int{28, 14, 30}, 0, 0, 1},
		// 01:00 CET + 90 min ends at 03:30 CEST: by the wall clock 2.5 h apart, really 1.5 h
		{"night of the switch, real minutes", [3]int{28, 1, 0}, [3]int{28, 3, 30}, 1, 0, 0},
		{"Monday after the switch", [3]int{29, 8, 30}, [3]int{29, 10, 30}, 0, 1, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newValFixture(t)
			f.exam(100, 90)
			f.exam(101, 90)
			f.commit()
			f.place(100, bt(2027, 3, c.first[0], c.first[1], c.first[2]))
			f.place(101, bt(2027, 3, c.second[0], c.second[1], c.second[2]))
			f.students(student("00000001", 100, 101))
			wantLevels(t, runConflicts(t, f, false, 0), c.errs, c.warns, c.infos)
		})
	}
}

// CURRENT BEHAVIOUR, questionable: the exam durations come from the assembled exams
// only. An exam of another faculty that has a plan entry but no assembled exam (not
// connected, e.g. imported only for its time) counts as zero minutes long: our exam
// 30 minutes after its start is no overlap but only "too close".
func TestValidateConflictsForeignExamWithoutAssembledExam(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.commit()
	if err := f.pg.AddExternalExam(f.ctx, &model.ZPAExam{
		AnCode: 90001, Module: "Fremdmodul", MainExamer: "FK99", Duration: 90,
		ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Groups: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	f.placeExternal(90001, bt(2027, 1, 26, 10, 0))
	f.place(100, bt(2027, 1, 26, 10, 30))
	f.students(student("00000001", 100, 90001))
	wantLevels(t, runConflicts(t, f, false, 0), 0, 1, 0)
}
