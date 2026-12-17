package plexams

import (
	"context"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/internal/pgtest"
	"github.com/obcode/plexams.go/plexams/anny"
	"github.com/obcode/plexams.go/plexams/apierr"
)

func TestFollowerRoomsCopyTheOrdinaryRoomsOnce(t *testing.T) {
	start := time.Date(2027, 1, 25, 10, 30, 0, 0, time.Local)
	nta := "x"
	host := []*model.PlannedRoom{
		{Starttime: &start, RoomName: "R1.006", Ancode: 100, Duration: 90, StudentsInRoom: []string{"a", "b"}},
		// NTA student with extended time in the same room: a second row, same room
		{Starttime: &start, RoomName: "R1.006", Ancode: 100, Duration: 110, StudentsInRoom: []string{"c"}},
		{Starttime: &start, RoomName: "R1.007", Ancode: 100, Duration: 90, Reserve: true, StudentsInRoom: []string{}},
		// NTA student alone: that room belongs to the student, not to the follower
		{Starttime: &start, RoomName: "R0.011", Ancode: 100, Duration: 120, HandicapRoomAlone: true, NtaMtknr: &nta, StudentsInRoom: []string{"x"}},
	}

	got := followerRooms(host, 101, 60)

	if len(got) != 2 {
		t.Fatalf("got %d rooms, want 2: %+v", len(got), got)
	}
	want := map[string]bool{"R1.006": false, "R1.007": true} // room → reserve
	for _, r := range got {
		reserve, ok := want[r.RoomName]
		if !ok {
			t.Errorf("unexpected room %s", r.RoomName)
			continue
		}
		if r.Ancode != 101 || r.Duration != 60 || r.Reserve != reserve || len(r.StudentsInRoom) != 0 ||
			r.NtaMtknr != nil || r.HandicapRoomAlone || !r.Starttime.Equal(start) {
			t.Errorf("room %s copied as %+v", r.RoomName, r)
		}
	}
}

// seedFollowerExams creates two exams: 100 with registrations (the host) and 101
// without (the forgotten second exam).
func seedFollowerExams(t *testing.T) (*Plexams, context.Context) {
	t.Helper()
	ctx := context.Background()
	pg := pgtest.NewDBWithSemester(t)
	p := &Plexams{dbClient: pg}
	p.anny = anny.New(pg, anny.Config{})
	exam := func(ancode int) *model.ZPAExam {
		return &model.ZPAExam{
			AnCode: ancode, Module: "Software-Architektur", MainExamer: "Test", MainExamerID: 1,
			ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Groups: []string{},
		}
	}
	e100, e101, e102 := exam(100), exam(101), exam(102)
	if err := pg.CacheZPAExams([]*model.ZPAExam{e100, e101, e102}); err != nil {
		t.Fatal(err)
	}
	if err := pg.CacheAssembledExams(ctx, []*model.AssembledExam{
		{Ancode: 100, ZpaExam: e100, MaxDuration: 90, StudentRegsCount: 40},
		{Ancode: 101, ZpaExam: e101, MaxDuration: 90},
		{Ancode: 102, ZpaExam: e102, MaxDuration: 60},
	}); err != nil {
		t.Fatal(err)
	}
	return p, ctx
}

func TestFollowerTakesOverTheTimeOfItsHost(t *testing.T) {
	p, ctx := seedFollowerExams(t)
	first := time.Date(2027, 1, 25, 10, 30, 0, 0, time.Local)
	if _, err := p.SetExamTime(ctx, 100, first); err != nil {
		t.Fatal(err)
	}

	host := 100
	if _, err := p.AddConstraints(ctx, 101, model.ConstraintsInput{SameTimeAndRoomAs: &host}); err != nil {
		t.Fatal(err)
	}
	assertEntry := func(when string, want *time.Time, locked bool) {
		t.Helper()
		entry, err := p.dbClient.PlanEntry(ctx, 101)
		if err != nil {
			t.Fatal(err)
		}
		if want == nil {
			if entry != nil {
				t.Errorf("%s: follower has entry %+v, want none", when, entry)
			}
			return
		}
		if entry == nil || entry.Starttime == nil || !entry.Starttime.Equal(*want) || entry.Locked != locked {
			t.Errorf("%s: follower entry %+v, want %v locked=%v", when, entry, *want, locked)
		}
	}
	assertEntry("after setting the constraint", &first, false)

	if _, err := p.SetExamTime(ctx, 101, first.Add(time.Hour)); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("moving the follower by hand: err = %v, want INVALID_INPUT", err)
	}

	second := first.Add(2 * time.Hour)
	if _, err := p.SetExamTime(ctx, 100, second); err != nil {
		t.Fatal(err)
	}
	assertEntry("after moving the host", &second, false)

	if _, err := p.SetExamLocked(ctx, 100, true); err != nil {
		t.Fatal(err)
	}
	assertEntry("after locking the host", &second, true)

	if err := p.dbClient.RemovePlanEntry(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := p.syncFollowerPlanEntries(ctx); err != nil {
		t.Fatal(err)
	}
	assertEntry("after removing the host", nil, false)
}

func TestFollowerConstraintRules(t *testing.T) {
	p, ctx := seedFollowerExams(t)
	a100, a101, a102, unknown := 100, 101, 102, 999

	if _, err := p.AddConstraints(ctx, 101, model.ConstraintsInput{SameTimeAndRoomAs: &a101}); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("following itself: err = %v, want INVALID_INPUT", err)
	}
	if _, err := p.AddConstraints(ctx, 101, model.ConstraintsInput{SameTimeAndRoomAs: &unknown}); apierr.Code(err) != apierr.CodeNotFound {
		t.Errorf("following an unknown exam: err = %v, want NOT_FOUND", err)
	}
	if _, err := p.AddConstraints(ctx, 101, model.ConstraintsInput{SameTimeAndRoomAs: &a100}); err != nil {
		t.Fatal(err)
	}
	// no chains: 102 cannot follow a follower ...
	if _, err := p.AddConstraints(ctx, 102, model.ConstraintsInput{SameTimeAndRoomAs: &a101}); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("following a follower: err = %v, want INVALID_INPUT", err)
	}
	// ... and a host cannot follow another exam
	if _, err := p.AddConstraints(ctx, 100, model.ConstraintsInput{SameTimeAndRoomAs: &a102}); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("a host following another exam: err = %v, want INVALID_INPUT", err)
	}
	// two followers of one host are fine
	if _, err := p.AddConstraints(ctx, 102, model.ConstraintsInput{SameTimeAndRoomAs: &a100}); err != nil {
		t.Errorf("second follower of the same host: %v", err)
	}

	c, err := p.ConstraintForAncode(ctx, 101)
	if err != nil {
		t.Fatal(err)
	}
	if c == nil || c.SameTimeAndRoomAs == nil || *c.SameTimeAndRoomAs != 100 {
		t.Errorf("stored constraint = %+v, want sameTimeAndRoomAs 100", c)
	}
}

func TestGeneratorSkipsFollowersAndPlansExamsWithoutRegsOnRequest(t *testing.T) {
	p, ctx := seedFollowerExams(t)
	start := time.Date(2027, 1, 25, 10, 30, 0, 0, time.Local)
	p.semesterConfig = &model.SemesterConfig{
		Slots: []*model.Slot{{Starttime: start}, {Starttime: start.Add(2 * time.Hour)}},
	}
	host := 100
	if _, err := p.AddConstraints(ctx, 101, model.ConstraintsInput{SameTimeAndRoomAs: &host}); err != nil {
		t.Fatal(err)
	}

	units := func() map[int]bool {
		t.Helper()
		prob, info, err := p.buildExamPlanProblem(ctx, false, false)
		if err != nil {
			t.Fatal(err)
		}
		in := make(map[int]bool)
		for _, u := range prob.Units {
			for _, a := range u.Ancodes {
				in[a] = true
			}
		}
		for _, a := range info.noRegsSkipped {
			if in[a] {
				t.Errorf("ancode %d is both a unit and skipped", a)
			}
		}
		return in
	}

	in := units()
	if !in[100] || in[101] || in[102] {
		t.Errorf("units = %v, want only 100 (101 follows, 102 has no registrations)", in)
	}

	yes := true
	if _, err := p.AddConstraints(ctx, 102, model.ConstraintsInput{PlanWithoutRegs: &yes}); err != nil {
		t.Fatal(err)
	}
	if in := units(); !in[102] {
		t.Errorf("units = %v, want 102 with planWithoutRegs", in)
	}
}

// A student registered at both the follower and its host writes once, with the host, and
// has the seat there; only a student registered at the follower alone gets no seat.
func TestSplitFollowerRegs(t *testing.T) {
	section := func(mtknrs ...string) []*model.EnhancedPrimussExam {
		regs := make([]*model.EnhancedStudentReg, 0, len(mtknrs))
		for _, m := range mtknrs {
			regs = append(regs, &model.EnhancedStudentReg{Mtknr: m})
		}
		return []*model.EnhancedPrimussExam{{StudentRegs: regs}}
	}
	host := section("01", "02", "03")

	atHost, own := splitFollowerRegs(section("03", "01"), host)
	if len(own) != 0 || len(atHost) != 2 || atHost[0] != "01" || atHost[1] != "03" {
		t.Errorf("all at host: atHost=%v own=%v, want [01 03] []", atHost, own)
	}

	atHost, own = splitFollowerRegs(section("02", "09"), host)
	if len(atHost) != 1 || atHost[0] != "02" || len(own) != 1 || own[0] != "09" {
		t.Errorf("mixed: atHost=%v own=%v, want [02] [09]", atHost, own)
	}

	atHost, own = splitFollowerRegs(nil, host)
	if len(atHost) != 0 || len(own) != 0 {
		t.Errorf("no registrations: atHost=%v own=%v, want both empty", atHost, own)
	}
}
