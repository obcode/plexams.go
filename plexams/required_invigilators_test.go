package plexams

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/anny"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/invigplan"
	"github.com/obcode/plexams.go/plexams/planstate"
	"github.com/obcode/plexams.go/zpa"
)

func TestMatchRooms(t *testing.T) {
	cases := []struct {
		name    string
		wishes  []roomMatch
		rooms   map[int]string
		without []int
	}{
		{"front of the list", []roomMatch{{1, []string{"A", "B"}}}, map[int]string{1: "A"}, nil},
		{"second gives way", []roomMatch{{1, []string{"A", "B"}}, {2, []string{"A"}}}, map[int]string{1: "B", 2: "A"}, nil},
		{"too few rooms", []roomMatch{{1, []string{"A"}}, {2, []string{"A"}}}, map[int]string{1: "A"}, []int{2}},
		{"no room at all", []roomMatch{{1, nil}}, map[int]string{}, []int{1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rooms, without := matchRooms(c.wishes)
			if !reflect.DeepEqual(rooms, c.rooms) || !reflect.DeepEqual(without, c.without) {
				t.Errorf("got %v / %v, want %v / %v", rooms, without, c.rooms, c.without)
			}
		})
	}
}

func TestCandidateRooms(t *testing.T) {
	rooms := map[int][]*model.PlannedRoom{
		1: {
			{RoomName: "NTA", HandicapRoomAlone: true, StudentsInRoom: []string{"a"}},
			{RoomName: "R1", StudentsInRoom: []string{"b"}},
			{RoomName: "R2", StudentsInRoom: []string{"c", "d"}},
		},
		2: {{RoomName: "R1"}, {RoomName: "R3"}},
	}
	if got := candidateRooms(rooms, []int{1}); !reflect.DeepEqual(got, []string{"R2", "R1", "NTA"}) {
		t.Errorf("one exam: %v", got)
	}
	if got := candidateRooms(rooms, []int{1, 2}); !reflect.DeepEqual(got, []string{"R1"}) {
		t.Errorf("two exams share only R1: %v", got)
	}
}

// ---- invigilation generator ---------------------------------------------------

func (f *invigFixture) require(ancode int, ids ...int) {
	f.t.Helper()
	if _, err := f.pg.AddConstraints(f.ctx, ancode, &model.Constraints{Ancode: ancode, RequiredInvigilators: ids}); err != nil {
		f.t.Fatal(err)
	}
}

// requiredFixture: a lecturer's exam 100 in R1 and an NTA room on Di 26.01. 08:30.
func requiredFixture(t *testing.T) (*invigFixture, time.Time) {
	t.Helper()
	f := newStdInvigFixture(t)
	f.p.planState = planstate.New(f.pg, planningPhaseDefs, f.p.planningConditions())
	f.p.guard = &opGuard{}
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	f.teacher(1003, "Prof. C")
	start := ivAt(t, "2027-01-26 08:30")
	f.exam(100, 2001, start, 90, ivRoom{name: "N1", duration: 110, nta: true}, ivRoom{name: "R1", duration: 90})
	return f, start
}

func (f *invigFixture) assign() error {
	f.t.Helper()
	opts := invigplan.DefaultOptions()
	opts.Iterations = 500
	_, err := f.p.AssignInvigilations(f.ctx, false, opts, newDiscardReporter())
	return err
}

func (f *invigFixture) roomOf(id int, start time.Time) string {
	f.t.Helper()
	all, err := f.pg.GetAllInvigilations(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, inv := range all {
		if inv.InvigilatorID == id && inv.Starttime.Equal(start) {
			if inv.PrePlanned {
				f.t.Errorf("the required duty of %d is stored as pre-planned", id)
			}
			if inv.RoomName == nil {
				return "reserve"
			}
			return *inv.RoomName
		}
	}
	return ""
}

func TestRequiredInvigilatorFollowsTheExam(t *testing.T) {
	f, start := requiredFixture(t)
	f.require(100, 1002)
	if err := f.assign(); err != nil {
		t.Fatal(err)
	}
	if got := f.roomOf(1002, start); got != "R1" {
		t.Errorf("Prof. B is in %q, want R1 (not the NTA room)", got)
	}

	// The exam moves to another time and room; the next run follows without any change.
	moved := ivAt(t, "2027-01-28 10:30")
	if _, err := f.pg.AddExamToSlot(f.ctx, &model.PlanEntry{Ancode: 100, Starttime: &moved}); err != nil {
		t.Fatal(err)
	}
	f.room("R9")
	if err := f.pg.ReplacePlannedRooms(f.ctx, []*model.PlannedRoom{{Ancode: 100, RoomName: "R9", Duration: 90, StudentsInRoom: []string{}}}); err != nil {
		t.Fatal(err)
	}
	r := runInvigilationConstraints(t, f)
	wantFinding(t, r, model.ValidationLevelError, "Prof. B ist feste Aufsicht")
	if err := f.assign(); err != nil {
		t.Fatal(err)
	}
	if got := f.roomOf(1002, moved); got != "R9" {
		t.Errorf("after the move Prof. B is in %q, want R9", got)
	}
	for _, fd := range runInvigilationConstraints(t, f).Findings {
		if strings.Contains(fd.Message, "feste Aufsicht") {
			t.Errorf("unexpected finding: %s", fd.Message)
		}
	}

	slot, err := f.p.RoomsWithInvigilationsForSlot(f.ctx, moved)
	if err != nil {
		t.Fatal(err)
	}
	if room := slot.RoomsWithInvigilators[0]; !room.Required || room.PrePlanned {
		t.Errorf("R9: required=%v prePlanned=%v, want required only", room.Required, room.PrePlanned)
	}
}

func TestTwoRequiredInvigilatorsGetARoomEach(t *testing.T) {
	f, start := requiredFixture(t)
	f.require(100, 1001, 1002)
	if err := f.assign(); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{f.roomOf(1001, start): true, f.roomOf(1002, start): true}
	if !got["R1"] || !got["N1"] {
		t.Errorf("rooms = %v, want R1 and N1", got)
	}
}

func TestSharedRoomMeetsBothRequirements(t *testing.T) {
	f, start := requiredFixture(t)
	f.exam(101, 2001, start, 90, ivRoom{name: "R1", duration: 90}, ivRoom{name: "R2", duration: 90})
	f.require(100, 1001)
	f.require(101, 1001)
	if err := f.assign(); err != nil {
		t.Fatal(err)
	}
	if got := f.roomOf(1001, start); got != "R1" {
		t.Errorf("Prof. A is in %q, want the shared room R1", got)
	}
}

// Someone who has done their share already is still taken for the exam that requires
// them, but gets nothing else.
func TestRequiredInvigilatorWhoOwesNothing(t *testing.T) {
	f, start := requiredFixture(t)
	f.exam(101, 2001, ivAt(t, "2027-01-27 08:30"), 90, ivRoom{name: "R2", duration: 90})
	f.constraints(&model.InvigilatorConstraints{TeacherID: 1003})
	f.requirement(freeSemesterOf(1002, "Prof. B"))
	f.require(100, 1002)
	if err := f.assign(); err != nil {
		t.Fatal(err)
	}
	if got := f.roomOf(1002, start); got != "R1" {
		t.Errorf("Prof. B is in %q, want R1", got)
	}
	if got := f.roomOf(1002, ivAt(t, "2027-01-27 08:30")); got != "" {
		t.Errorf("Prof. B got a further duty: %q", got)
	}
}

func TestRequiredInvigilatorThatCannotBeMet(t *testing.T) {
	cases := map[string]struct {
		setup func(f *invigFixture, start time.Time)
		want  string
	}{
		"excluded day": {func(f *invigFixture, start time.Time) {
			f.constraints(&model.InvigilatorConstraints{TeacherID: 1001, ExcludedDates: []time.Time{start}})
		}, "gesperrt"},
		"own exam": {func(f *invigFixture, start time.Time) {
			f.exam(102, 1001, start, 90, ivRoom{name: "R5", duration: 90}, ivRoom{name: "R6", duration: 90})
		}, "eigene Prüfung"},
		"no invigilator": {func(f *invigFixture, _ time.Time) {
			f.constraints(&model.InvigilatorConstraints{TeacherID: 1001, IsNotInvigilator: true})
		}, "keine Aufsichten"},
		"rooms pre-planned": {func(f *invigFixture, start time.Time) {
			f.prePlan(1002, "R1", start)
			f.prePlan(1003, "N1", start)
		}, "kein Raum frei"},
		"pre-planned elsewhere": {func(f *invigFixture, start time.Time) {
			f.prePlan(1001, "", start)
		}, "vorgeplant"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f, start := requiredFixture(t)
			c.setup(f, start)
			f.require(100, 1001)
			err := f.assign()
			if apierr.Code(err) != apierr.CodeInvalidInput || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "Prof. A") {
				t.Errorf("err = %v, want INVALID_INPUT with %q", err, c.want)
			}
		})
	}
}

// ---- self-invigilations -------------------------------------------------------

// selfFixture: Prof. A examines 200 in a single room on Di 26.01. 08:30.
func selfFixture(t *testing.T) (*invigFixture, time.Time) {
	t.Helper()
	f, start := requiredFixture(t)
	f.exam(200, 1001, start, 90, ivRoom{name: "S1", duration: 90})
	return f, start
}

func (f *invigFixture) selfRooms() map[int]string {
	f.t.Helper()
	self, err := f.pg.GetSelfInvigilations(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	rooms := make(map[int]string)
	for _, inv := range self {
		rooms[inv.InvigilatorID] = *inv.RoomName
	}
	return rooms
}

func TestRequiredInvigilatorReplacesTheExaminer(t *testing.T) {
	f, start := selfFixture(t)
	if err := f.assign(); err != nil {
		t.Fatal(err)
	}
	if got := f.selfRooms(); got[1001] != "S1" {
		t.Fatalf("self-invigilations = %v, want Prof. A in S1", got)
	}
	f.require(200, 1002)
	if err := f.assign(); err != nil {
		t.Fatal(err)
	}
	if got := f.selfRooms(); len(got) != 0 {
		t.Errorf("self-invigilations = %v, want none", got)
	}
	if got := f.roomOf(1002, start); got != "S1" {
		t.Errorf("Prof. B is in %q, want S1", got)
	}
	if got := f.roomOf(1001, start); got != "" {
		t.Errorf("Prof. A is in %q during the own exam", got)
	}
}

// The examiner of another exam in a shared room only gives way if the required person has
// no other room.
func TestExaminerStaysIfAnotherRoomIsLeft(t *testing.T) {
	f, start := selfFixture(t)
	f.exam(201, 2001, start, 90, ivRoom{name: "S1", duration: 90}, ivRoom{name: "S2", duration: 90})
	f.require(201, 1002)
	if err := f.assign(); err != nil {
		t.Fatal(err)
	}
	if got := f.selfRooms(); got[1001] != "S1" {
		t.Errorf("self-invigilations = %v, want Prof. A in S1", got)
	}
	if got := f.roomOf(1002, start); got != "S2" {
		t.Errorf("Prof. B is in %q, want S2", got)
	}
}

func TestPrePlannedInvigilatorReplacesTheExaminer(t *testing.T) {
	f, start := selfFixture(t)
	f.prePlan(1002, "S1", start)
	if err := f.assign(); err != nil {
		t.Fatal(err)
	}
	if got := f.selfRooms(); len(got) != 0 {
		t.Errorf("self-invigilations = %v, want none", got)
	}
	all, err := f.pg.GetAllInvigilations(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, inv := range all {
		if inv.InvigilatorID == 1002 && inv.RoomName != nil && *inv.RoomName == "S1" && inv.PrePlanned {
			return
		}
	}
	t.Error("the pre-planned invigilation of Prof. B in S1 was not saved")
}

func TestNoSelfInvigilationWhenUnavailable(t *testing.T) {
	day := ivDay(t, "2027-01-26")
	window := func(from, until string) *model.InvigilatorConstraints {
		return &model.InvigilatorConstraints{TeacherID: 1001, TimeWindows: []*model.InvigilationTimeWindow{{
			Date: day, From: ptrTime(ivAt(t, "2027-01-26 "+from)), Until: ptrTime(ivAt(t, "2027-01-26 "+until)),
		}}}
	}
	cases := map[string]struct {
		constraints *model.InvigilatorConstraints
		self        bool
	}{
		"excluded day":     {&model.InvigilatorConstraints{TeacherID: 1001, ExcludedDates: []time.Time{day}}, false},
		"window later":     {window("12:00", "18:00"), false},
		"window too short": {window("08:00", "09:30"), false},
		"window fits":      {window("08:00", "10:00"), true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f, _ := selfFixture(t)
			f.constraints(c.constraints)
			if err := f.p.PrepareSelfInvigilation(); err != nil {
				t.Fatal(err)
			}
			if got := f.selfRooms()[1001] == "S1"; got != c.self {
				t.Errorf("self-invigilation = %v, want %v", got, c.self)
			}
		})
	}
}

func TestCheckRequiredInvigilators(t *testing.T) {
	f, _ := requiredFixture(t)
	add := func(input model.ConstraintsInput) (*model.Constraints, error) {
		return f.p.AddConstraints(f.ctx, 100, input)
	}
	got, err := add(model.ConstraintsInput{RequiredInvigilators: []int{1002, 1001, 1002}})
	if err != nil || !reflect.DeepEqual(got.RequiredInvigilators, []int{1001, 1002}) {
		t.Fatalf("got %+v, %v; want [1001 1002]", got, err)
	}
	if _, err := add(model.ConstraintsInput{RequiredInvigilators: []int{2001}}); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("the main examiner was accepted: %v", err)
	}
	f.constraints(&model.InvigilatorConstraints{TeacherID: 1003, IsNotInvigilator: true})
	if _, err := add(model.ConstraintsInput{RequiredInvigilators: []int{1003}}); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("someone without invigilations was accepted: %v", err)
	}
}

// ---- schedule -----------------------------------------------------------------

// requiredScheduleFixture: 100 requires Prof. A (1001), who examines 101 and is required
// at 102 as well.
func requiredScheduleFixture(t *testing.T) *valFixture {
	t.Helper()
	f := newValFixture(t)
	f.p.anny = anny.New(f.pg, anny.Config{})
	f.p.planState = planstate.New(f.pg, planningPhaseDefs, f.p.planningConditions())
	f.p.guard = &opGuard{}
	for d := f.p.semesterConfig.From; !d.After(f.p.semesterConfig.Until); d = d.AddDate(0, 0, 1) {
		f.p.semesterConfig.Days = append(f.p.semesterConfig.Days, &model.ExamDay{Date: d})
	}
	if err := f.pg.CacheTeachers([]*model.Teacher{
		{ID: 1001, Shortname: "A", Fullname: "Prof. A", IsProf: true, IsActive: true, FK: "FK07"},
	}, "test"); err != nil {
		t.Fatal(err)
	}
	f.exam(100, 90)
	f.exam(101, 90).MainExamerID = 1001
	f.exam(102, 90)
	f.commit()
	f.constrain(100, &model.Constraints{PlanWithoutRegs: true, RequiredInvigilators: []int{1001}})
	f.constrain(101, &model.Constraints{PlanWithoutRegs: true})
	f.constrain(102, &model.Constraints{PlanWithoutRegs: true, RequiredInvigilators: []int{1001}})
	return f
}

func TestScheduleRespectsRequiredInvigilators(t *testing.T) {
	f := requiredScheduleFixture(t)
	// Prof. A only has Tue 26.01. from 10:30 on and Wed 27.01.: every other day is excluded.
	c := &model.InvigilatorConstraints{TeacherID: 1001, TimeWindows: []*model.InvigilationTimeWindow{
		{Date: bt(2027, 1, 26, 0, 0), From: ptrTime(bt(2027, 1, 26, 10, 0))},
	}}
	for _, d := range f.p.semesterConfig.Days {
		if d.Date.Day() != 26 && d.Date.Day() != 27 {
			c.ExcludedDates = append(c.ExcludedDates, d.Date)
		}
	}
	if err := f.pg.UpsertInvigilatorConstraints(f.ctx, c); err != nil {
		t.Fatal(err)
	}
	for seed := int64(1); seed <= 3; seed++ {
		if _, err := f.p.GenerateExamSchedule(f.ctx, false, seed, 2000, false, false, newDiscardReporter()); err != nil {
			t.Fatal(err)
		}
		starts := map[int]time.Time{}
		for _, a := range []int{100, 101, 102} {
			e, err := f.pg.PlanEntry(f.ctx, a)
			if err != nil || e == nil || e.Starttime == nil {
				t.Fatalf("seed %d: %d has no time (%v)", seed, a, err)
			}
			starts[a] = *e.Starttime
		}
		for _, a := range []int{100, 102} {
			s := starts[a]
			if (s.Day() != 26 && s.Day() != 27) || (s.Day() == 26 && s.Hour() < 10) {
				t.Errorf("seed %d: %d at %s, Prof. A cannot then", seed, a, s)
			}
		}
		if starts[100].Equal(starts[101]) || starts[100].Equal(starts[102]) || starts[101].Equal(starts[102]) {
			t.Errorf("seed %d: Prof. A is needed twice at once: %v", seed, starts)
		}
		wantLevels(t, runConstraints(t, f), 0, 0, 0)
	}
}

func TestScheduleReportsAnUnavailableRequiredInvigilator(t *testing.T) {
	f := requiredScheduleFixture(t)
	c := &model.InvigilatorConstraints{TeacherID: 1001}
	for _, d := range f.p.semesterConfig.Days {
		c.ExcludedDates = append(c.ExcludedDates, d.Date)
	}
	if err := f.pg.UpsertInvigilatorConstraints(f.ctx, c); err != nil {
		t.Fatal(err)
	}
	_, info, err := f.p.buildExamPlanProblem(f.ctx, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(info.unplaceableReason[100], "Prof. A") {
		t.Errorf("reason for 100 = %q, want it to name Prof. A", info.unplaceableReason[100])
	}
	if info.unplaceableReason[101] != "" {
		t.Errorf("101 requires nobody but got %q", info.unplaceableReason[101])
	}
}

func TestValidateConstraintsRequiredInvigilators(t *testing.T) {
	f := requiredScheduleFixture(t)
	at := bt(2027, 1, 27, 10, 30)
	f.place(100, at)
	f.place(101, at)
	f.place(102, at)
	r := runConstraints(t, f)
	// 100 and 102 against the own exam 101, and 100 against 102
	wantLevels(t, r, 3, 0, 0)
	wantFinding(t, r, model.ValidationLevelError, "eigene Prüfung")
	wantFinding(t, r, model.ValidationLevelError, "zwei Prüfungen")

	f.place(101, bt(2027, 1, 28, 10, 30))
	f.place(102, bt(2027, 1, 29, 10, 30))
	wantLevels(t, runConstraints(t, f), 0, 0, 0)

	if err := f.pg.UpsertInvigilatorConstraints(f.ctx, &model.InvigilatorConstraints{TeacherID: 1001, ExcludedDates: []time.Time{at}}); err != nil {
		t.Fatal(err)
	}
	r = runConstraints(t, f)
	wantLevels(t, r, 1, 0, 0)
	wantFinding(t, r, model.ValidationLevelError, "gesperrt")
}

func freeSemesterOf(id int, name string) *zpa.SupervisorRequirements {
	return &zpa.SupervisorRequirements{InvigilatorID: id, Invigilator: name, PartTime: 1, FreeSemester: 1}
}
