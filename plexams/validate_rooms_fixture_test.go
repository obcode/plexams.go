package plexams

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/internal/pgtest"
	"github.com/obcode/plexams.go/plexams/anny"
)

// roomFixture seeds a throwaway database with rooms, exams, plan entries and planned
// rooms for the room validators (validate_rooms.go). All data is anonymous.
type roomFixture struct {
	t     *testing.T
	ctx   context.Context
	pg    *db.PG
	p     *Plexams
	zpa   []*model.ZPAExam
	exams []*model.AssembledExam
	rooms []*model.PlannedRoom
}

// useBerlin pins time.Local to Europe/Berlin for the test, as main.go does in
// production; pgx decodes timestamptz into time.Local, and slot keys depend on it.
// Times used as map keys compare the *time.Location pointer, so every call hands out
// the same location -- a second LoadLocation would be a different key. Call it at
// the top of a test, before computing any time with lt.
func useBerlin(t *testing.T) {
	t.Helper()
	berlinOnce.Do(func() { berlinLoc, berlinErr = time.LoadLocation("Europe/Berlin") })
	if berlinErr != nil {
		t.Skip("no time zone data")
	}
	if time.Local == berlinLoc {
		return
	}
	old := time.Local
	time.Local = berlinLoc
	t.Cleanup(func() { time.Local = old })
}

var (
	berlinOnce sync.Once
	berlinLoc  *time.Location
	berlinErr  error
)

// lt returns a local (Berlin, after useBerlin) time on the given day of 2027.
func lt(month time.Month, day, hour, minute int) time.Time {
	return time.Date(2027, month, day, hour, minute, 0, 0, time.Local)
}

// newRoomFixture creates the fixture. slots are the semester's exam slots (the grid
// the rooms-for-slots computation works on); the starttimes are the usual FK07 grid.
func newRoomFixture(t *testing.T, slots ...time.Time) *roomFixture {
	t.Helper()
	useBerlin(t)
	pg := pgtest.NewDBWithSemester(t)
	cfgSlots := make([]*model.Slot, 0, len(slots))
	for _, s := range slots {
		cfgSlots = append(cfgSlots, &model.Slot{Starttime: s})
	}
	p := &Plexams{
		dbClient: pg,
		semesterConfig: &model.SemesterConfig{
			Starttimes: []*model.Starttime{{Start: "08:30"}, {Start: "10:30"}, {Start: "12:30"}, {Start: "14:30"}},
			Slots:      cfgSlots,
		},
		roomInfo: make(map[string]*model.Room),
	}
	p.anny = anny.New(pg, anny.Config{})
	return &roomFixture{t: t, ctx: context.Background(), pg: pg, p: p}
}

// room adds a room to the master data.
func (f *roomFixture) room(name string, seats int, mods ...func(*model.Room)) *model.Room {
	f.t.Helper()
	r := &model.Room{Name: name, Seats: seats, RequestWith: model.RoomRequestTypeNone}
	for _, m := range mods {
		m(r)
	}
	r.NeedsRequest = r.RequestWith != model.RoomRequestTypeNone
	if _, err := f.pg.AddRoom(f.ctx, r); err != nil {
		f.t.Fatalf("AddRoom(%s): %v", name, err)
	}
	return r
}

func viaManagement(r *model.Room) { r.RequestWith = model.RoomRequestTypeManagement }
func viaAnny(r *model.Room)       { r.RequestWith = model.RoomRequestTypeAnny }
func exahmRoom(r *model.Room)     { r.Exahm = true }
func sebRoom(r *model.Room)       { r.Seb = true }
func handicapRoom(r *model.Room)  { r.Handicap = true }
func labRoom(r *model.Room)       { r.Lab = true }

// exam caches a ZPA exam + assembled exam with the given registrations and places it
// at start (nil start: assembled but not planned).
func (f *roomFixture) exam(ancode int, start *time.Time, duration int, mtknrs ...string) *model.AssembledExam {
	f.t.Helper()
	zpa := &model.ZPAExam{
		AnCode: ancode, Module: fmt.Sprintf("Modul %d", ancode), MainExamer: "Prüferin Test", MainExamerID: 1,
		ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Groups: []string{}, Duration: duration,
	}
	regs := make([]*model.EnhancedStudentReg, 0, len(mtknrs))
	for _, m := range mtknrs {
		regs = append(regs, &model.EnhancedStudentReg{Mtknr: m, PrimussAncode: ancode, Program: "IF", Name: "Student " + m})
	}
	exam := &model.AssembledExam{
		Ancode: ancode, ZpaExam: zpa, MaxDuration: duration, StudentRegsCount: len(mtknrs),
		PrimussExams: []*model.EnhancedPrimussExam{{
			Exam:        &model.PrimussExam{AnCode: ancode, Program: "IF"},
			StudentRegs: regs,
		}},
		Ntas: []*model.NTA{},
	}
	f.zpa = append(f.zpa, zpa)
	f.exams = append(f.exams, exam)
	f.cache()
	if start != nil {
		s := *start
		if _, err := f.pg.AddExamToSlot(f.ctx, &model.PlanEntry{Ancode: ancode, Starttime: &s}); err != nil {
			f.t.Fatalf("AddExamToSlot(%d): %v", ancode, err)
		}
	}
	return exam
}

// cache (re)writes the ZPA exams and the assembled exams.
func (f *roomFixture) cache() {
	f.t.Helper()
	if err := f.pg.CacheZPAExams(f.zpa); err != nil {
		f.t.Fatalf("CacheZPAExams: %v", err)
	}
	if err := f.pg.CacheAssembledExams(f.ctx, f.exams); err != nil {
		f.t.Fatalf("CacheAssembledExams: %v", err)
	}
}

// nta registers an NTA in the master data and attaches it to the given exams.
func (f *roomFixture) nta(mtknr string, roomAlone bool, ancodes ...int) *model.NTA {
	f.t.Helper()
	n := &model.NTA{Mtknr: mtknr, Name: "NTA " + mtknr, Compensation: "Zeitverlängerung", DeltaDurationPercent: 25, NeedsRoomAlone: roomAlone, Program: "IF"}
	if _, err := f.pg.AddNta(f.ctx, n); err != nil {
		f.t.Fatalf("AddNta(%s): %v", mtknr, err)
	}
	for _, e := range f.exams {
		for _, a := range ancodes {
			if e.Ancode == a {
				e.Ntas = append(e.Ntas, n)
			}
		}
	}
	f.cache()
	return n
}

// constraints sets an exam's constraints both in the constraints table (ConstraintsMap)
// and on the assembled exam (PlannedExams), as the assembly does.
func (f *roomFixture) constraints(ancode int, c *model.Constraints) {
	f.t.Helper()
	c.Ancode = ancode
	if _, err := f.pg.AddConstraints(f.ctx, ancode, c); err != nil {
		f.t.Fatalf("AddConstraints(%d): %v", ancode, err)
	}
	for _, e := range f.exams {
		if e.Ancode == ancode {
			e.Constraints = c
		}
	}
	f.cache()
}

// plan adds planned rooms (the room plan is replaced as a whole each time).
func (f *roomFixture) plan(rooms ...*model.PlannedRoom) {
	f.t.Helper()
	f.rooms = append(f.rooms, rooms...)
	if err := f.pg.ReplacePlannedRooms(f.ctx, f.rooms); err != nil {
		f.t.Fatalf("ReplacePlannedRooms: %v", err)
	}
}

// pr is a normal planned room of an exam with the given students.
func pr(ancode int, room string, duration int, mtknrs ...string) *model.PlannedRoom {
	if mtknrs == nil {
		mtknrs = []string{}
	}
	return &model.PlannedRoom{Ancode: ancode, RoomName: room, Duration: duration, StudentsInRoom: mtknrs}
}

// ntaRoom is a planned room-alone row for an NTA.
func ntaRoom(ancode int, room string, duration int, mtknr string, others ...string) *model.PlannedRoom {
	return &model.PlannedRoom{
		Ancode: ancode, RoomName: room, Duration: duration, Handicap: true, HandicapRoomAlone: true,
		NtaMtknr: &mtknr, StudentsInRoom: append([]string{mtknr}, others...),
	}
}

// reserve is an (empty) reserve room of an exam.
func reserve(ancode int, room string, duration int) *model.PlannedRoom {
	return &model.PlannedRoom{Ancode: ancode, RoomName: room, Duration: duration, Reserve: true, StudentsInRoom: []string{}}
}

// mtknrs returns n fake Matrikelnummern starting at from ("00000001", ...).
func mtknrs(from, n int) []string {
	out := make([]string, 0, n)
	for i := from; i < from+n; i++ {
		out = append(out, fmt.Sprintf("%08d", i))
	}
	return out
}

func tp(t time.Time) *time.Time { return &t }

// run executes a validator and fails the test on an error.
func run(t *testing.T, validate func(Reporter) (*model.ValidationReport, error)) *model.ValidationReport {
	t.Helper()
	r, err := validate(newDiscardReporter())
	if err != nil {
		t.Fatalf("validator returned error: %v", err)
	}
	if r == nil {
		t.Fatal("validator returned no report")
	}
	return r
}

// matching returns the findings of the given level whose message contains all parts.
func matching(r *model.ValidationReport, level model.ValidationLevel, parts ...string) []*model.ValidationFinding {
	out := make([]*model.ValidationFinding, 0)
FINDING:
	for _, f := range r.Findings {
		if f.Level != level {
			continue
		}
		for _, part := range parts {
			if !strings.Contains(f.Message, part) {
				continue FINDING
			}
		}
		out = append(out, f)
	}
	return out
}

// wantN asserts exactly n findings of level whose message contains all parts.
func wantN(t *testing.T, r *model.ValidationReport, n int, level model.ValidationLevel, parts ...string) []*model.ValidationFinding {
	t.Helper()
	got := matching(r, level, parts...)
	if len(got) != n {
		t.Errorf("%s findings containing %q: got %d, want %d; all findings:\n%s", level, parts, len(got), n, dumpFindings(r))
	}
	return got
}

// wantClean asserts that the validator ran and found neither errors nor warnings.
func wantClean(t *testing.T, r *model.ValidationReport) {
	t.Helper()
	if r.Skipped {
		t.Fatalf("validator was skipped (%v), want it to run", r.SkipReason)
	}
	if r.ErrorCount != 0 || r.WarningCount != 0 || !r.Ok {
		t.Errorf("want no errors/warnings, got %d errors, %d warnings:\n%s", r.ErrorCount, r.WarningCount, dumpFindings(r))
	}
}

// wantCounts asserts the error and warning counts.
func wantCounts(t *testing.T, r *model.ValidationReport, errs, warns int) {
	t.Helper()
	if r.Skipped {
		t.Fatalf("validator was skipped (%v), want it to run", r.SkipReason)
	}
	if r.ErrorCount != errs || r.WarningCount != warns {
		t.Errorf("got %d errors / %d warnings, want %d / %d:\n%s", r.ErrorCount, r.WarningCount, errs, warns, dumpFindings(r))
	}
}

func dumpFindings(r *model.ValidationReport) string {
	var sb strings.Builder
	for _, f := range r.Findings {
		fmt.Fprintf(&sb, "  [%s] %s\n", f.Level, f.Message)
	}
	return sb.String()
}

// request adds a building-management room request for the exam slot at start, valid
// [from, until].
func (f *roomFixture) request(room string, start, from, until time.Time, approved, active bool) {
	f.t.Helper()
	if err := f.pg.AddRoomRequest(f.ctx, &model.RoomRequest{
		Room: room, Starttime: &start, From: from, Until: until, Approved: approved, Active: active,
	}); err != nil {
		f.t.Fatalf("AddRoomRequest(%s): %v", room, err)
	}
}

// bookings replaces the Anny bookings; personalization "Fakultät Test" is ours.
func (f *roomFixture) bookings(bs ...*model.AnnyBooking) {
	f.t.Helper()
	if err := f.pg.SetAnnyConfig(f.ctx, &model.AnnyConfig{PersonalizationNames: []string{"Fakultät Test"}}); err != nil {
		f.t.Fatalf("SetAnnyConfig: %v", err)
	}
	for i, b := range bs {
		if b.Number == "" {
			b.Number = fmt.Sprintf("B%03d", i+1)
		}
	}
	if err := f.pg.SaveAnnyBookings(f.ctx, bs); err != nil {
		f.t.Fatalf("SaveAnnyBookings: %v", err)
	}
}

// booking is one of our accepted Anny bookings of room for [from, until].
func booking(room string, from, until time.Time) *model.AnnyBooking {
	return &model.AnnyBooking{Room: room, StartDate: from, EndDate: until, Status: "accepted", PersonalizationName: "Fakultät Test"}
}

// block blocks room at the exam start time.
func (f *roomFixture) block(room string, start time.Time) {
	f.t.Helper()
	if err := f.pg.BlockRoomForSlot(f.ctx, &model.BlockedRoom{Room: room, Starttime: &start}); err != nil {
		f.t.Fatalf("BlockRoomForSlot(%s): %v", room, err)
	}
}
