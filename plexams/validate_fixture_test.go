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

// valFixture is a throwaway semester for the database-backed validator tests: exams,
// constraints, plan entries and students are seeded through the db layer, and the
// validators are run against it exactly as the GUI runs them.
type valFixture struct {
	t     *testing.T
	ctx   context.Context
	pg    *db.PG
	p     *Plexams
	exams map[int]*model.ZPAExam
	ntas  map[int][]*model.NTA
	order []int
	ext   map[int]bool
}

// berlin pins time.Local to Europe/Berlin for the duration of the test, as main.go
// does in production -- every date comparison depends on it.
func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data")
	}
	old := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = old })
	return loc
}

// bt is a Berlin wall-clock time in the test semester.
func bt(year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, time.Local)
}

var gridStarts = [][2]int{{8, 30}, {10, 30}, {12, 30}, {14, 30}, {16, 30}}

// gridSlots is the slot grid (08:30 .. 16:30) for every day from..until (inclusive).
func gridSlots(from, until time.Time) []*model.Slot {
	slots := make([]*model.Slot, 0)
	for d := from; !d.After(until); d = d.AddDate(0, 0, 1) {
		for _, s := range gridStarts {
			slots = append(slots, &model.Slot{Starttime: time.Date(d.Year(), d.Month(), d.Day(), s[0], s[1], 0, 0, time.Local)})
		}
	}
	return slots
}

// newValFixture creates a semester whose exam schedule counts as generated, with a slot
// grid over the exam period 2027-01-25 .. 2027-02-12 (winter) and the default gaps.
func newValFixture(t *testing.T) *valFixture {
	t.Helper()
	berlin(t)
	ctx := context.Background()
	pg := pgtest.NewDBWithSemester(t)
	from, until := bt(2027, 1, 25, 0, 0), bt(2027, 2, 12, 0, 0)
	p := &Plexams{
		dbClient: pg,
		semester: "2026-WS",
		semesterConfig: &model.SemesterConfig{
			From:                  from,
			Until:                 until,
			Slots:                 gridSlots(from, until),
			ExamGapMinutes:        30,
			NotTooCloseMinutes:    180,
			CrossCampusGapMinutes: 120,
		},
	}
	if err := pg.SetPlanningCondition(ctx, condExamScheduleGenerated, true); err != nil {
		t.Fatal(err)
	}
	return &valFixture{t: t, ctx: ctx, pg: pg, p: p, exams: map[int]*model.ZPAExam{}, ntas: map[int][]*model.NTA{}, ext: map[int]bool{}}
}

// exam adds one of our ZPA exams (written, given duration).
func (f *valFixture) exam(ancode, duration int) *model.ZPAExam {
	e := &model.ZPAExam{
		AnCode: ancode, Module: fmt.Sprintf("Modul %d", ancode), MainExamer: "Prüferin Test", MainExamerID: 1,
		ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Duration: duration, Groups: []string{},
	}
	f.exams[ancode] = e
	f.order = append(f.order, ancode)
	return e
}

// nta gives a student an NTA time extension for an exam (assembled-exam level).
func (f *valFixture) nta(ancode int, mtknr string, percent int) {
	f.ntas[ancode] = append(f.ntas[ancode], &model.NTA{Name: "Student " + mtknr, Mtknr: mtknr, DeltaDurationPercent: percent})
}

// commit caches the ZPA exams and assembles them.
func (f *valFixture) commit() {
	f.t.Helper()
	zpa := make([]*model.ZPAExam, 0, len(f.order))
	assembled := make([]*model.AssembledExam, 0, len(f.order))
	for _, a := range f.order {
		e := f.exams[a]
		if !f.ext[a] {
			zpa = append(zpa, e)
		}
		assembled = append(assembled, &model.AssembledExam{Ancode: a, ZpaExam: e, Ntas: f.ntas[a], MaxDuration: e.Duration})
	}
	if err := f.pg.CacheZPAExams(zpa); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pg.CacheAssembledExams(f.ctx, assembled); err != nil {
		f.t.Fatal(err)
	}
}

// external adds an exam of another faculty (joint program, ancode >= 90000). Like in
// production it is assembled too (connected exams include the external ones); call it
// before commit.
func (f *valFixture) external(ancode, duration int) {
	f.t.Helper()
	e := &model.ZPAExam{
		AnCode: ancode, Module: fmt.Sprintf("Fremdmodul %d", ancode), MainExamer: "FK99", Duration: duration,
		ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Groups: []string{},
	}
	if err := f.pg.AddExternalExam(f.ctx, e); err != nil {
		f.t.Fatal(err)
	}
	f.exams[ancode] = e
	f.ext[ancode] = true
	f.order = append(f.order, ancode)
}

// place writes a plan entry directly (no follower sync, no grid check).
func (f *valFixture) place(ancode int, start time.Time) {
	f.t.Helper()
	s := start
	if _, err := f.pg.AddExamToSlot(f.ctx, &model.PlanEntry{Ancode: ancode, Starttime: &s}); err != nil {
		f.t.Fatal(err)
	}
}

// placeExternal writes an external plan entry (time fixed by another faculty).
func (f *valFixture) placeExternal(ancode int, start time.Time) {
	f.t.Helper()
	s := start
	if _, err := f.pg.AddExamToSlot(f.ctx, &model.PlanEntry{Ancode: ancode, Starttime: &s, External: true}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *valFixture) constrain(ancode int, c *model.Constraints) {
	f.t.Helper()
	c.Ancode = ancode
	if _, err := f.pg.AddConstraints(f.ctx, ancode, c); err != nil {
		f.t.Fatal(err)
	}
}

// students stores the prepared per-student registrations.
func (f *valFixture) students(students ...*model.Student) {
	f.t.Helper()
	raw := make([]interface{}, 0, len(students))
	for _, s := range students {
		raw = append(raw, s)
	}
	if err := f.pg.SaveStudentRegs(f.ctx, raw); err != nil {
		f.t.Fatal(err)
	}
}

func student(mtknr string, ancodes ...int) *model.Student {
	return &model.Student{Mtknr: mtknr, Program: "IF", Group: "IF1A", Name: "Student " + mtknr, ZpaAncodes: ancodes}
}

func ptrTime(t time.Time) *time.Time { return &t }

// findingsFor returns the report's findings about an ancode (as main or related exam).
func findingsFor(r *model.ValidationReport, ancode int) []*model.ValidationFinding {
	out := make([]*model.ValidationFinding, 0)
	for _, f := range r.Findings {
		if f.Ancode != nil && *f.Ancode == ancode {
			out = append(out, f)
			continue
		}
		for _, a := range f.RelatedAncodes {
			if a == ancode {
				out = append(out, f)
				break
			}
		}
	}
	return out
}

func dumpFindings(r *model.ValidationReport) string {
	var b strings.Builder
	for _, f := range r.Findings {
		a := 0
		if f.Ancode != nil {
			a = *f.Ancode
		}
		fmt.Fprintf(&b, "\n  [%s] %d %v: %s", f.Level, a, f.RelatedAncodes, f.Message)
	}
	return b.String()
}

// wantLevels asserts the exact multiset of finding levels in the report.
func wantLevels(t *testing.T, r *model.ValidationReport, errs, warns, infos int) {
	t.Helper()
	if r == nil {
		t.Fatal("no report")
	}
	if r.Skipped {
		t.Fatalf("validator was skipped: %v", *r.SkipReason)
	}
	if r.ErrorCount != errs || r.WarningCount != warns || r.InfoCount != infos {
		t.Errorf("got %d errors, %d warnings, %d infos; want %d/%d/%d%s",
			r.ErrorCount, r.WarningCount, r.InfoCount, errs, warns, infos, dumpFindings(r))
	}
}

// wantFinding asserts there is a finding at the level whose message contains substr.
func wantFinding(t *testing.T, r *model.ValidationReport, level model.ValidationLevel, substr string) *model.ValidationFinding {
	t.Helper()
	for _, f := range r.Findings {
		if f.Level == level && strings.Contains(f.Message, substr) {
			return f
		}
	}
	t.Errorf("no %s finding containing %q%s", level, substr, dumpFindings(r))
	return nil
}

func runConstraints(t *testing.T, f *valFixture) *model.ValidationReport {
	t.Helper()
	r, err := f.p.ValidateConstraints(newDiscardReporter())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func minutes(n int) time.Duration { return time.Duration(n) * time.Minute }

// levelOf is the most severe level present in a (errors, warnings) expectation.
func levelOf(errs, warns int) model.ValidationLevel {
	switch {
	case errs > 0:
		return model.ValidationLevelError
	case warns > 0:
		return model.ValidationLevelWarning
	default:
		return model.ValidationLevelInfo
	}
}
