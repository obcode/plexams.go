package plexams

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/internal/pgtest"
	"github.com/obcode/plexams.go/zpa"
)

// invigFixture seeds a test database with everything the invigilation validators
// read: teachers, ZPA requirements, per-invigilator constraints, exams with plan
// entries and planned rooms, self/other invigilations and pre-planned ones. All data
// is anonymous. Each setter rewrites its whole table, so a test can call them in any
// order.
type invigFixture struct {
	t   *testing.T
	ctx context.Context
	pg  *db.PG
	p   *Plexams

	teachers     []*model.Teacher
	rooms        map[string]bool
	zpaExams     []*model.ZPAExam
	assembled    []*model.AssembledExam
	plannedRooms []*model.PlannedRoom
	requirements []interface{}
	other        []interface{}
	self         []interface{}
}

// useBerlin pins time.Local to Europe/Berlin for the test, as main.go does in
// production. Everything day- and slot-related depends on it.
func useBerlin(t *testing.T) *time.Location {
	t.Helper()
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data")
	}
	old := time.Local
	time.Local = berlin
	t.Cleanup(func() { time.Local = old })
	return berlin
}

// newInvigFixture creates a semester from `from` to `until` (dates as "2006-01-02")
// with the given daily start times.
func newInvigFixture(t *testing.T, from, until string, startTimes ...string) *invigFixture {
	t.Helper()
	useBerlin(t)
	pg := pgtest.NewDBWithSemester(t)
	p := &Plexams{dbClient: pg}
	if len(startTimes) == 0 {
		startTimes = []string{"08:30", "10:30", "12:30", "14:30"}
	}
	p.deriveSemesterConfig(&model.SemesterConfigInput{
		From:       ivDay(t, from),
		Until:      ivDay(t, until),
		StartTimes: startTimes,
	})
	return &invigFixture{t: t, ctx: context.Background(), pg: pg, p: p, rooms: map[string]bool{}}
}

// newStdInvigFixture is the two-week winter exam period Mo 25.01.2027 – Fr 05.02.2027.
func newStdInvigFixture(t *testing.T) *invigFixture {
	t.Helper()
	return newInvigFixture(t, "2027-01-25", "2027-02-05")
}

// ivDay parses "2006-01-02" as local midnight.
func ivDay(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// ivAt parses "2006-01-02 15:04" in local time.
func ivAt(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// teacher adds an invigilator (a FK07 professor) and stores all teachers.
func (f *invigFixture) teacher(id int, name string) {
	f.t.Helper()
	f.teachers = append(f.teachers, &model.Teacher{
		ID: id, Shortname: fmt.Sprintf("T%d", id), Fullname: name,
		Email: fmt.Sprintf("t%d@example.invalid", id), IsProf: true, IsActive: true, FK: "FK07",
	})
	if err := f.pg.CacheTeachers(f.teachers, "test"); err != nil {
		f.t.Fatal(err)
	}
}

// examer adds a teacher who examines but does no invigilation (a lecturer), so
// their exams create work without them taking part in it.
func (f *invigFixture) examer(id int, name string) {
	f.t.Helper()
	f.teachers = append(f.teachers, &model.Teacher{
		ID: id, Shortname: fmt.Sprintf("L%d", id), Fullname: name,
		Email: fmt.Sprintf("l%d@example.invalid", id), IsLBA: true, IsActive: true, FK: "FK07",
	})
	if err := f.pg.CacheTeachers(f.teachers, "test"); err != nil {
		f.t.Fatal(err)
	}
}

func (f *invigFixture) room(name string) {
	f.t.Helper()
	if f.rooms[name] {
		return
	}
	if _, err := f.pg.AddRoom(f.ctx, &model.Room{
		Name: name, Seats: 40, RequestWith: model.RoomRequestTypeNone,
		AnnyResourceID: ptr("anny-" + name),
	}); err != nil {
		f.t.Fatal(err)
	}
	f.rooms[name] = true
}

// ivRoom is one planned room of an exam.
type ivRoom struct {
	name     string
	duration int
	nta      bool // a room for a single NTA student (no NTA row is stored)
}

// exam plans an exam of examerID at start with the given rooms. duration is the
// exam's regular duration.
func (f *invigFixture) exam(ancode, examerID int, start time.Time, duration int, rooms ...ivRoom) {
	f.t.Helper()
	zpaExam := &model.ZPAExam{
		AnCode: ancode, Module: fmt.Sprintf("Modul %d", ancode), MainExamer: f.name(examerID),
		MainExamerID: examerID, ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Groups: []string{},
		Duration: duration,
	}
	f.zpaExams = append(f.zpaExams, zpaExam)
	if err := f.pg.CacheZPAExams(f.zpaExams); err != nil {
		f.t.Fatal(err)
	}
	f.assembled = append(f.assembled, &model.AssembledExam{Ancode: ancode, ZpaExam: zpaExam, MaxDuration: duration})
	if err := f.pg.CacheAssembledExams(f.ctx, f.assembled); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.pg.AddExamToSlot(f.ctx, &model.PlanEntry{Ancode: ancode, Starttime: &start}); err != nil {
		f.t.Fatal(err)
	}
	for _, r := range rooms {
		f.room(r.name)
		f.plannedRooms = append(f.plannedRooms, &model.PlannedRoom{
			Ancode: ancode, RoomName: r.name, Duration: r.duration,
			StudentsInRoom: []string{}, Handicap: r.nta,
		})
	}
	if err := f.pg.ReplacePlannedRooms(f.ctx, f.plannedRooms); err != nil {
		f.t.Fatal(err)
	}
}

func (f *invigFixture) name(id int) string {
	for _, t := range f.teachers {
		if t.ID == id {
			return t.Fullname
		}
	}
	return fmt.Sprintf("Unbekannt %d", id)
}

// requirement stores ZPA requirements for one invigilator; excluded are ZPA
// date strings ("02.01.06").
func (f *invigFixture) requirement(req *zpa.SupervisorRequirements) {
	f.t.Helper()
	f.requirements = append(f.requirements, req)
	if err := f.pg.ReplaceAll(f.ctx, db.TargetInvigilatorRequirements, f.requirements); err != nil {
		f.t.Fatal(err)
	}
}

// constraints stores the GUI-maintained constraints of one invigilator.
func (f *invigFixture) constraints(c *model.InvigilatorConstraints) {
	f.t.Helper()
	if err := f.pg.UpsertInvigilatorConstraints(f.ctx, c); err != nil {
		f.t.Fatal(err)
	}
}

// invig stores a generated invigilation; room "" is the reserve.
func (f *invigFixture) invig(invigilatorID int, room string, start time.Time, duration int) {
	f.t.Helper()
	inv := &model.Invigilation{Starttime: &start, Duration: duration, InvigilatorID: invigilatorID}
	if room == "" {
		inv.IsReserve = true
	} else {
		f.room(room)
		inv.RoomName = ptr(room)
	}
	f.other = append(f.other, inv)
	if err := f.pg.ReplaceAll(f.ctx, db.TargetOtherInvigilations, f.other); err != nil {
		f.t.Fatal(err)
	}
}

// selfInvig stores a self-invigilation of an examiner in the room of their exam.
func (f *invigFixture) selfInvig(invigilatorID int, room string, start time.Time) {
	f.t.Helper()
	f.room(room)
	f.self = append(f.self, &model.Invigilation{
		Starttime: &start, RoomName: ptr(room), InvigilatorID: invigilatorID, IsSelfInvigilation: true,
	})
	if err := f.pg.ReplaceAll(f.ctx, db.TargetSelfInvigilations, f.self); err != nil {
		f.t.Fatal(err)
	}
}

// prePlan pins an invigilator to a room (room "" = reserve).
//
//nolint:unused // TEMP
func (f *invigFixture) prePlan(invigilatorID int, room string, start time.Time) {
	f.t.Helper()
	pp := &model.PrePlannedInvigilation{Starttime: &start, InvigilatorID: invigilatorID}
	if room == "" {
		pp.IsReserve = true
	} else {
		pp.RoomName = ptr(room)
	}
	if _, err := f.pg.AddPrePlannedInvigilation(f.ctx, pp); err != nil {
		f.t.Fatal(err)
	}
}

// --- assertions on reports ---------------------------------------------------

func findingsAt(r *model.ValidationReport, level model.ValidationLevel) []*model.ValidationFinding {
	out := make([]*model.ValidationFinding, 0)
	for _, f := range r.Findings {
		if f.Level == level {
			out = append(out, f)
		}
	}
	return out
}

func dumpFindings(r *model.ValidationReport) string {
	var b strings.Builder
	for _, f := range r.Findings {
		fmt.Fprintf(&b, "\n  [%s] %s", f.Level, f.Message)
	}
	return b.String()
}

// wantClean fails unless the report ran and found nothing.
func wantClean(t *testing.T, r *model.ValidationReport) {
	t.Helper()
	if r == nil {
		t.Fatal("no report")
	}
	if r.Skipped {
		t.Fatalf("report %s skipped: %v", r.Name, r.SkipReason)
	}
	if len(r.Findings) != 0 || !r.Ok {
		t.Errorf("report %s: want no findings, got ok=%v%s", r.Name, r.Ok, dumpFindings(r))
	}
}

// wantFindings fails unless the report has exactly n findings at level, each
// containing all of the given substrings in at least one of them.
func wantFindings(t *testing.T, r *model.ValidationReport, level model.ValidationLevel, n int, contains ...string) []*model.ValidationFinding {
	t.Helper()
	if r == nil {
		t.Fatal("no report")
	}
	if r.Skipped {
		t.Fatalf("report %s skipped: %v", r.Name, r.SkipReason)
	}
	got := findingsAt(r, level)
	if len(got) != n {
		t.Errorf("report %s: want %d %s finding(s), got %d:%s", r.Name, n, level, len(got), dumpFindings(r))
		return got
	}
	for _, s := range contains {
		found := false
		for _, f := range got {
			if strings.Contains(f.Message, s) {
				found = true
			}
		}
		if !found {
			t.Errorf("report %s: no %s finding contains %q:%s", r.Name, level, s, dumpFindings(r))
		}
	}
	return got
}

// onlyFindings additionally checks there are no findings at any other level.
func onlyFindings(t *testing.T, r *model.ValidationReport, level model.ValidationLevel, n int, contains ...string) []*model.ValidationFinding {
	t.Helper()
	got := wantFindings(t, r, level, n, contains...)
	if len(r.Findings) != len(got) {
		t.Errorf("report %s: unexpected findings at other levels:%s", r.Name, dumpFindings(r))
	}
	return got
}
