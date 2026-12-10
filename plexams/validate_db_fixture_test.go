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
)

// Database-backed fixtures for the validators. All names and Matrikelnummern are
// invented.

// useBerlin pins time.Local to Europe/Berlin for the test, as main.go does in
// production. It must run before the database is opened: the session time zone and
// every time read back from PostgreSQL follow time.Local.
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

// The exam period of the fixture: two weeks, Monday 25.01.2027 to Friday
// 05.02.2027, four start times a day. 10:30 and 13:30 are deliberately NOT on the
// grid -- those are typical start times of other faculties.
var fixtureStartTimes = []string{"08:30", "11:00", "14:00", "16:30"}

type vfix struct {
	t   *testing.T
	ctx context.Context
	pg  *db.PG
	p   *Plexams
}

// newVFix opens a fresh semester database and derives a semester config from the
// given period, exactly as the server does on start.
func newVFix(t *testing.T, from, until time.Time, jointTimes ...*model.JointProgramTimes) *vfix {
	t.Helper()
	useBerlin(t)
	pg := pgtest.NewDBWithSemester(t)
	p := &Plexams{dbClient: pg, semester: "2026 WS", zpa: &ZPA{}}
	p.deriveSemesterConfig(&model.SemesterConfigInput{
		From:                     from,
		Until:                    until,
		StartTimes:               fixtureStartTimes,
		JointProgramAllowedTimes: jointTimes,
	})
	f := &vfix{t: t, ctx: context.Background(), pg: pg, p: p}
	f.programs()
	return f
}

// newWinterVFix is the default fixture: winter exam period, MUC.DAI program DE with
// two reserved times (Wednesday 27.01. 11:00 and Wednesday 03.02. 14:00).
func newWinterVFix(t *testing.T) *vfix {
	t.Helper()
	useBerlin(t)
	return newVFix(t,
		time.Date(2027, 1, 25, 0, 0, 0, 0, time.Local),
		time.Date(2027, 2, 5, 0, 0, 0, 0, time.Local),
		&model.JointProgramTimes{Program: "DE", AllowedTimes: []time.Time{
			time.Date(2027, 1, 27, 11, 0, 0, 0, time.Local),
			time.Date(2027, 2, 3, 14, 0, 0, 0, time.Local),
		}},
	)
}

// at is a time in the fixture's (Berlin) zone.
func (f *vfix) at(year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, time.Local)
}

func (f *vfix) programs() {
	f.t.Helper()
	joint := "MUC.DAI"
	for _, sp := range []*model.StudyProgram{
		{Shortname: "IF", Name: "Informatik", Category: "fk07", Active: true},
		{Shortname: "IB", Name: "Wirtschaftsinformatik", Category: "fk07", Active: true},
		{Shortname: "DE", Name: "Data Engineering", Category: "joint", Active: true, JointFaculty: &joint},
	} {
		if err := f.pg.UpsertStudyProgram(f.ctx, sp); err != nil {
			f.t.Fatal(err)
		}
	}
}

// zpaExam builds a ZPA exam whose Primuss identity is the given program and the same
// ancode, as is normal for FK07.
func zpaExam(ancode int, module string, programs ...string) *model.ZPAExam {
	primuss := make([]model.ZPAPrimussAncodes, 0, len(programs))
	groups := make([]string, 0, len(programs))
	for _, prog := range programs {
		primuss = append(primuss, model.ZPAPrimussAncodes{Program: prog, Ancode: ancode})
		// the import keeps a Primuss ancode only for a program among the groups
		groups = append(groups, prog+"3A")
	}
	return &model.ZPAExam{
		AnCode: ancode, Module: module, MainExamer: "Prüfer, Test", MainExamerID: 1,
		ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Duration: 90,
		Groups: groups, PrimussAncodes: primuss,
	}
}

// zpa caches the ZPA exams (in one import -- a second CacheZPAExams withdraws what
// the first delivered) and marks toPlan as to be planned, the rest as not.
func (f *vfix) zpa(toPlan []*model.ZPAExam, notToPlan ...*model.ZPAExam) {
	f.t.Helper()
	all := append(append([]*model.ZPAExam{}, toPlan...), notToPlan...)
	if err := f.pg.CacheZPAExams(all); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pg.SetZPAExamsToPlan(f.ctx, toPlan, notToPlan); err != nil {
		f.t.Fatal(err)
	}
}

// external adds an exam owned by another faculty (or a joint program).
func (f *vfix) external(ancode int, module string, primuss ...model.ZPAPrimussAncodes) {
	f.t.Helper()
	if err := f.pg.AddExternalExam(f.ctx, &model.ZPAExam{
		AnCode: ancode, Module: module, MainExamer: "Andere, Fakultät", ExamType: "sp",
		ExamTypeFull: "schriftliche Prüfung", Duration: 90, Groups: []string{}, Faculty: "FK03",
		PrimussAncodes: primuss,
	}); err != nil {
		f.t.Fatal(err)
	}
}

// plan stores a plan entry; external marks a time set by another faculty.
func (f *vfix) plan(ancode int, start time.Time, external bool) {
	f.t.Helper()
	if _, err := f.pg.AddExamToSlot(f.ctx, &model.PlanEntry{Ancode: ancode, Starttime: &start, External: external}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *vfix) assembled(ancodes ...int) {
	f.t.Helper()
	exams := make([]*model.AssembledExam, 0, len(ancodes))
	for _, a := range ancodes {
		exams = append(exams, &model.AssembledExam{Ancode: a, MaxDuration: 90})
	}
	if err := f.pg.CacheAssembledExams(f.ctx, exams); err != nil {
		f.t.Fatal(err)
	}
}

func (f *vfix) constraints(ancode int, c *model.Constraints) {
	f.t.Helper()
	if _, err := f.pg.AddConstraints(f.ctx, ancode, c); err != nil {
		f.t.Fatalf("AddConstraints(%d): %v", ancode, err)
	}
}

// primussExams imports a Primuss exam list for a program.
func (f *vfix) primussExams(program string, ancodes ...int) {
	f.t.Helper()
	rows := make([]db.PrimussExamRow, 0, len(ancodes))
	for _, a := range ancodes {
		rows = append(rows, db.PrimussExamRow{Ancode: a, Module: "Modul", MainExamer: "Prüfer, Test", Raw: map[string]any{}})
	}
	if _, err := f.pg.ReplacePrimussExams(f.ctx, program, rows); err != nil {
		f.t.Fatal(err)
	}
}

// reg is one Primuss registration: the student of studentProgram registered for
// (program, primussAncode).
type reg struct {
	program        string
	primussAncode  int
	mtknr          string
	studentProgram string
}

// primussRegs imports the registrations (grouped by exam program) and the matching
// counts, so no count mismatch is reported unless a test wants one.
func (f *vfix) primussRegs(regs ...reg) {
	f.t.Helper()
	perProgram := make(map[string][]db.PrimussStudentRegRow)
	counts := make(map[string]map[int]int)
	for _, r := range regs {
		perProgram[r.program] = append(perProgram[r.program], db.PrimussStudentRegRow{
			Mtknr: r.mtknr, PrimussAncode: r.primussAncode, StudentProgram: r.studentProgram,
			Group: r.studentProgram + "1A", Name: "Student " + r.mtknr, Raw: map[string]any{},
		})
		if counts[r.program] == nil {
			counts[r.program] = make(map[int]int)
		}
		counts[r.program][r.primussAncode]++
	}
	for program, rows := range perProgram {
		if _, err := f.pg.ReplacePrimussStudentRegs(f.ctx, program, rows); err != nil {
			f.t.Fatal(err)
		}
		countRows := make([]db.PrimussCountRow, 0)
		for a, n := range counts[program] {
			countRows = append(countRows, db.PrimussCountRow{Ancode: a, Total: n, Raw: map[string]any{}})
		}
		if _, err := f.pg.ReplacePrimussCounts(f.ctx, program, countRows); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *vfix) prepare() {
	f.t.Helper()
	if err := f.p.PrepareStudentRegs(); err != nil {
		f.t.Fatalf("PrepareStudentRegs: %v", err)
	}
}

func (f *vfix) room(name string, deactivated bool) {
	f.t.Helper()
	if _, err := f.pg.AddRoom(f.ctx, &model.Room{Name: name, Seats: 40, RequestWith: model.RoomRequestTypeNone}); err != nil {
		f.t.Fatal(err)
	}
	if deactivated {
		if _, err := f.pg.SetRoomDeactivated(f.ctx, name, true); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *vfix) nta(n *model.NTA) {
	f.t.Helper()
	if _, err := f.pg.AddNta(f.ctx, n); err != nil {
		f.t.Fatal(err)
	}
}

func (f *vfix) plannedRooms(rooms ...*model.PlannedRoom) {
	f.t.Helper()
	if err := f.pg.ReplacePlannedRooms(f.ctx, rooms); err != nil {
		f.t.Fatal(err)
	}
}

// want describes one expected finding: its level, the ancode it points at (0 = no
// ancode) and a fragment of its message.
type want struct {
	level    model.ValidationLevel
	ancode   int
	contains string
}

func errAt(ancode int, contains string) want {
	return want{model.ValidationLevelError, ancode, contains}
}

func warnAt(ancode int, contains string) want {
	return want{model.ValidationLevelWarning, ancode, contains}
}

func infoAt(ancode int, contains string) want {
	return want{model.ValidationLevelInfo, ancode, contains}
}

// expectFindings asserts that the report holds exactly the wanted findings, in any
// order, and that its counts and ok flag agree with them.
func expectFindings(t *testing.T, report *model.ValidationReport, err error, wants ...want) {
	t.Helper()
	if err != nil {
		t.Fatalf("validator failed: %v", err)
	}
	if report == nil {
		t.Fatal("no report")
	}
	if report.Skipped {
		t.Fatalf("validator skipped: %v", report.SkipReason)
	}
	matched := make([]bool, len(report.Findings))
	for _, w := range wants {
		found := false
		for i, f := range report.Findings {
			if matched[i] || f.Level != w.level || !strings.Contains(f.Message, w.contains) {
				continue
			}
			if w.ancode == 0 && f.Ancode != nil || w.ancode != 0 && (f.Ancode == nil || *f.Ancode != w.ancode) {
				continue
			}
			matched[i] = true
			found = true
			break
		}
		if !found {
			t.Errorf("missing finding %s (ancode %d) containing %q", w.level, w.ancode, w.contains)
		}
	}
	for i, f := range report.Findings {
		if !matched[i] {
			ancode := "-"
			if f.Ancode != nil {
				ancode = fmt.Sprint(*f.Ancode)
			}
			t.Errorf("unexpected finding %s (ancode %s): %s", f.Level, ancode, f.Message)
		}
	}
	errs, warns, infos := 0, 0, 0
	for _, w := range wants {
		switch w.level {
		case model.ValidationLevelError:
			errs++
		case model.ValidationLevelWarning:
			warns++
		case model.ValidationLevelInfo:
			infos++
		}
	}
	if report.ErrorCount != errs || report.WarningCount != warns || report.InfoCount != infos {
		t.Errorf("counts = %d/%d/%d, want %d/%d/%d",
			report.ErrorCount, report.WarningCount, report.InfoCount, errs, warns, infos)
	}
	if report.Ok != (errs == 0) {
		t.Errorf("ok = %v with %d errors", report.Ok, errs)
	}
}
