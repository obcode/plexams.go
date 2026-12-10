package plexams

import (
	"reflect"
	"testing"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/anny"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/planstate"
)

// pinFixture: GS is a joint program, IF is ours. 100 has GS and IF students, 101 only IF
// students, 102 only GS students but no time yet, 90001 is another faculty's exam GS
// students write.
func pinFixture(t *testing.T) *valFixture {
	t.Helper()
	f := newValFixture(t)
	f.p.anny = anny.New(f.pg, anny.Config{}) // the generator reads the Anny bookings
	f.p.planState = planstate.New(f.pg, planningPhaseDefs, f.p.planningConditions())
	mucdai := "MUC.DAI"
	for _, sp := range []*model.StudyProgram{
		{Shortname: "GS", Name: "Geodata Science", Category: "joint", JointFaculty: &mucdai},
		{Shortname: "IF", Name: "Informatik", Category: "fk07"},
	} {
		if err := f.pg.UpsertStudyProgram(f.ctx, sp); err != nil {
			t.Fatal(err)
		}
	}
	f.exam(100, 90)
	f.exam(101, 90)
	f.exam(102, 90)
	f.external(90001, 90)
	f.commit()
	// the fixture's assembled exams carry no registration count; without this the
	// generator would leave them out as exams without registrations
	for _, a := range []int{100, 101, 102} {
		f.constrain(a, &model.Constraints{PlanWithoutRegs: true})
	}
	f.place(100, bt(2027, 1, 26, 10, 30))
	f.place(101, bt(2027, 1, 27, 10, 30))
	f.placeExternal(90001, bt(2027, 1, 28, 13, 30))
	gs := func(mtknr string, ancodes ...int) *model.Student {
		s := student(mtknr, ancodes...)
		s.Program, s.Group = "GS", "GS1"
		return s
	}
	f.students(gs("00000001", 100, 90001), gs("00000002", 102), student("00000003", 100, 101))
	return f
}

func TestProgramPinsListJointProgramsWithOurExams(t *testing.T) {
	f := pinFixture(t)
	pins, err := f.p.ProgramPins(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(pins) != 1 || pins[0].Program != "GS" {
		t.Fatalf("want only the joint program GS, got %+v", pins)
	}
	gs := pins[0]
	if !reflect.DeepEqual(gs.Ancodes, []int{100, 102}) {
		t.Errorf("ancodes = %v, want [100 102] (not 101: no GS students; not 90001: another faculty's)", gs.Ancodes)
	}
	if gs.WithTime != 1 || gs.Pinned || gs.JointFaculty == nil || *gs.JointFaculty != "MUC.DAI" {
		t.Errorf("got %+v, want withTime 1, not pinned, MUC.DAI", gs)
	}
}

func TestSetProgramPinnedRefusesAProgramOfOurOwn(t *testing.T) {
	f := pinFixture(t)
	if _, err := f.p.SetProgramPinned(f.ctx, "IF", true); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Fatalf("pinning IF: err = %v, want INVALID_INPUT", err)
	}
}

// While GS is held, the generator keeps the exams GS students write; releasing GS
// frees them again but never touches an exam locked by hand.
func TestHeldProgramKeepsItsExamsInTheGenerator(t *testing.T) {
	f := pinFixture(t)
	fixedUnits := func() map[int]bool {
		t.Helper()
		prob, _, err := f.p.buildExamPlanProblem(f.ctx, false, false)
		if err != nil {
			t.Fatal(err)
		}
		fixed := make(map[int]bool)
		for _, u := range prob.Units {
			for _, a := range u.Ancodes {
				fixed[a] = u.Fixed
			}
		}
		return fixed
	}

	if fixed := fixedUnits(); fixed[100] {
		t.Fatalf("before pinning 100 must be movable")
	}
	pins, err := f.p.SetProgramPinned(f.ctx, "GS", true)
	if err != nil || len(pins) != 1 || !pins[0].Pinned {
		t.Fatalf("pin GS: %+v, %v", pins, err)
	}
	fixed := fixedUnits()
	if !fixed[100] {
		t.Errorf("GS held: 100 (GS students) must be fixed")
	}
	if fixed[101] {
		t.Errorf("GS held: 101 (no GS students) must stay movable")
	}

	if _, err := f.p.SetExamLocked(f.ctx, 100, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.SetProgramPinned(f.ctx, "GS", false); err != nil {
		t.Fatal(err)
	}
	if entry, err := f.pg.PlanEntry(f.ctx, 100); err != nil || !entry.Locked {
		t.Errorf("releasing GS must keep the hand lock of 100: %+v, %v", entry, err)
	}
}

// Resetting the generated plan keeps the exams of a held program.
func TestResetKeepsExamsOfAHeldProgram(t *testing.T) {
	f := pinFixture(t)
	if _, err := f.p.SetProgramPinned(f.ctx, "GS", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.ResetExamSchedule(f.ctx); err != nil {
		t.Fatal(err)
	}
	for ancode, want := range map[int]bool{100: true, 101: false, 90001: true} {
		entry, err := f.pg.PlanEntry(f.ctx, ancode)
		if err != nil {
			t.Fatal(err)
		}
		if got := entry != nil && entry.Starttime != nil; got != want {
			t.Errorf("after reset: %d has a time = %v, want %v", ancode, got, want)
		}
	}
}
