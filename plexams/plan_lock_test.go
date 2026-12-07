package plexams

import (
	"context"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/internal/pgtest"
	"github.com/obcode/plexams.go/plexams/apierr"
)

// A lock is the planner's "keep this exam here": moving the exam by hand keeps it,
// and an exam without a time cannot be locked.
func TestExamLockSurvivesAManualMove(t *testing.T) {
	ctx := context.Background()
	pg := pgtest.NewDBWithSemester(t)
	p := &Plexams{dbClient: pg}
	if err := pg.CacheZPAExams([]*model.ZPAExam{{
		AnCode: 100, Module: "Analysis", MainExamer: "Test", MainExamerID: 1,
		ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Groups: []string{},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := pg.CacheAssembledExams(ctx, []*model.AssembledExam{{Ancode: 100, MaxDuration: 90}}); err != nil {
		t.Fatal(err)
	}

	if _, err := p.SetExamLocked(ctx, 100, true); apierr.Code(err) != apierr.CodeNotFound {
		t.Fatalf("locking an exam without a time: err = %v, want NOT_FOUND", err)
	}

	first := time.Date(2027, 1, 25, 10, 30, 0, 0, time.Local)
	if _, err := p.SetExamTime(ctx, 100, first); err != nil {
		t.Fatal(err)
	}
	if entry, err := p.SetExamLocked(ctx, 100, true); err != nil || entry == nil || !entry.Locked {
		t.Fatalf("SetExamLocked = %+v, %v; want a locked entry", entry, err)
	}

	second := first.Add(2 * time.Hour)
	if _, err := p.SetExamTime(ctx, 100, second); err != nil {
		t.Fatal(err)
	}
	entry, err := pg.PlanEntry(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !entry.Locked || !entry.Starttime.Equal(second) {
		t.Errorf("after the move: locked=%v at %v, want locked at %v", entry.Locked, entry.Starttime, second)
	}

	if entry, err := p.SetExamLocked(ctx, 100, false); err != nil || entry.Locked {
		t.Fatalf("unlock = %+v, %v; want an unlocked entry", entry, err)
	}
}

// seedExamsToPlan caches three ZPA exams and marks 100 and 101 as "to plan"; none of
// them is assembled, as while the exams are still being selected.
func seedExamsToPlan(t *testing.T) (*Plexams, context.Context) {
	t.Helper()
	ctx := context.Background()
	pg := pgtest.NewDBWithSemester(t)
	p := &Plexams{dbClient: pg}
	exam := func(ancode int) *model.ZPAExam {
		return &model.ZPAExam{
			AnCode: ancode, Module: "Betriebssysteme", MainExamer: "Test", MainExamerID: 1,
			ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Groups: []string{},
		}
	}
	e100, e101, e102 := exam(100), exam(101), exam(102)
	if err := pg.CacheZPAExams([]*model.ZPAExam{e100, e101, e102}); err != nil {
		t.Fatal(err)
	}
	if err := pg.SetZPAExamsToPlan(ctx, []*model.ZPAExam{e100, e101}, []*model.ZPAExam{e102}); err != nil {
		t.Fatal(err)
	}
	return p, ctx
}

// Fixing a time needs no assembled exam: it writes the locked plan entry directly,
// and fixing again moves the exam and keeps the lock.
func TestFixExamTimeWithoutAnAssembledExam(t *testing.T) {
	p, ctx := seedExamsToPlan(t)
	first := time.Date(2027, 1, 25, 10, 30, 0, 0, time.Local)

	if _, err := p.SetExamTime(ctx, 100, first); apierr.Code(err) != apierr.CodeNotFound {
		t.Fatalf("SetExamTime without an assembled exam: err = %v, want NOT_FOUND", err)
	}
	entry, err := p.FixExamTime(ctx, 100, first)
	if err != nil {
		t.Fatalf("FixExamTime: %v", err)
	}
	if !entry.Locked || !entry.Starttime.Equal(first) {
		t.Errorf("FixExamTime returned locked=%v at %v, want locked at %v", entry.Locked, entry.Starttime, first)
	}

	second := first.Add(2 * time.Hour)
	if _, err := p.FixExamTime(ctx, 100, second); err != nil {
		t.Fatalf("FixExamTime (move): %v", err)
	}
	stored, err := p.dbClient.PlanEntry(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if stored == nil || !stored.Locked || !stored.Starttime.Equal(second) {
		t.Errorf("stored entry = %+v, want locked at %v", stored, second)
	}
}

func TestFixExamTimeRefusesWhatWeDoNotPlan(t *testing.T) {
	p, ctx := seedExamsToPlan(t)
	start := time.Date(2027, 1, 25, 10, 30, 0, 0, time.Local)

	if _, err := p.FixExamTime(ctx, 102, start); apierr.Code(err) != apierr.CodeNotFound {
		t.Errorf("exam not to plan: err = %v, want NOT_FOUND", err)
	}
	if _, err := p.FixExamTime(ctx, 999, start); apierr.Code(err) != apierr.CodeNotFound {
		t.Errorf("unknown ancode: err = %v, want NOT_FOUND", err)
	}

	notByMe := true
	if _, err := p.AddConstraints(ctx, 101, model.ConstraintsInput{NotPlannedByMe: &notByMe}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.FixExamTime(ctx, 101, start); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("exam not planned by me: err = %v, want INVALID_INPUT", err)
	}

	// A follower needs a host that is assembled.
	if err := p.dbClient.CacheAssembledExams(ctx, []*model.AssembledExam{{Ancode: 100, MaxDuration: 90}}); err != nil {
		t.Fatal(err)
	}
	host := 100
	if _, err := p.AddConstraints(ctx, 101, model.ConstraintsInput{SameTimeAndRoomAs: &host}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.FixExamTime(ctx, 101, start); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("follower exam: err = %v, want INVALID_INPUT", err)
	}
	for _, ancode := range []int{101, 102, 999} {
		if entry, err := p.dbClient.PlanEntry(ctx, ancode); err != nil || entry != nil {
			t.Errorf("ancode %d: entry = %+v, %v; a refused fix must write nothing", ancode, entry, err)
		}
	}
}

// Locking an exam that already sits at the time keeps the freeze of the EXaHM/SEB
// phase; a move drops it, as a move by hand does.
func TestFixExamTimeKeepsThePhaseFreezeInPlace(t *testing.T) {
	p, ctx := seedExamsToPlan(t)
	start := time.Date(2027, 1, 25, 10, 30, 0, 0, time.Local)
	if _, err := p.dbClient.AddExamToSlot(ctx, &model.PlanEntry{Ancode: 100, Starttime: &start, PhaseFixed: true}); err != nil {
		t.Fatal(err)
	}

	if _, err := p.FixExamTime(ctx, 100, start); err != nil {
		t.Fatal(err)
	}
	entry, err := p.dbClient.PlanEntry(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !entry.Locked || !entry.PhaseFixed {
		t.Errorf("same time: locked=%v phaseFixed=%v, want both", entry.Locked, entry.PhaseFixed)
	}

	if _, err := p.FixExamTime(ctx, 100, start.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if entry, err = p.dbClient.PlanEntry(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if !entry.Locked || entry.PhaseFixed {
		t.Errorf("moved: locked=%v phaseFixed=%v, want locked only", entry.Locked, entry.PhaseFixed)
	}
}

// A fix made or released in the plan reaches the pre-planned exam linked to the
// ancode, so the Vorplanung shows what the plan says.
func TestFixAndReleaseReachTheLinkedPreplanExam(t *testing.T) {
	p, ctx := seedExamsToPlan(t)
	pg := p.dbClient
	if err := pg.CacheTeachers([]*model.Teacher{{ID: 1, Fullname: "Test Person"}}, "2026 WS"); err != nil {
		t.Fatal(err)
	}
	notes := ""
	pre, err := p.AddPreplanExam(ctx, &model.PreplanExamInput{
		ExamKind: "SEB", ExamerID: 1, Module: "Betriebssysteme",
		Programs: []string{}, ExpectedStudents: 30, Notes: &notes,
	})
	if err != nil {
		t.Fatalf("AddPreplanExam: %v", err)
	}
	first := time.Date(2027, 1, 25, 10, 30, 0, 0, time.Local)
	if _, err := p.SetPreplanExamTime(ctx, pre.ID, &first); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetPreplanExamFixed(ctx, pre.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ConnectPreplanExamToAncode(ctx, pre.ID, 100); err != nil {
		t.Fatalf("ConnectPreplanExamToAncode: %v", err)
	}

	assertPre := func(when string, fixed bool, at time.Time) {
		t.Helper()
		got, err := pg.PreplanExam(ctx, pre.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.IsFixed != fixed || got.PlannedStarttime == nil || !got.PlannedStarttime.Equal(at) {
			t.Errorf("%s: pre-exam fixed=%v at %v, want fixed=%v at %v", when, got.IsFixed, got.PlannedStarttime, fixed, at)
		}
		if got.Ancode == nil || *got.Ancode != 100 || got.ExamKind != "SEB" || got.ExpectedStudents != 30 {
			t.Errorf("%s: pre-exam lost data: %+v", when, got)
		}
	}
	assertEntry := func(when string, locked bool, at time.Time) {
		t.Helper()
		entry, err := pg.PlanEntry(ctx, 100)
		if err != nil {
			t.Fatal(err)
		}
		if entry == nil || entry.Locked != locked || !entry.Starttime.Equal(at) {
			t.Errorf("%s: plan entry = %+v, want locked=%v at %v", when, entry, locked, at)
		}
	}
	assertEntry("after connect", true, first)

	if _, err := p.SetExamLocked(ctx, 100, false); err != nil {
		t.Fatalf("release: %v", err)
	}
	assertEntry("after release", false, first)
	assertPre("after release", false, first)

	second := first.Add(4 * time.Hour)
	if _, err := p.FixExamTime(ctx, 100, second); err != nil {
		t.Fatalf("FixExamTime: %v", err)
	}
	assertEntry("after fix", true, second)
	assertPre("after fix", true, second)

	if _, err := p.SetExamLocked(ctx, 100, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetExamLocked(ctx, 100, true); err != nil {
		t.Fatal(err)
	}
	assertPre("after locking again", true, second)

	// A move by hand needs the assembled exam; the locked exam takes its pre-exam along.
	if err := pg.CacheAssembledExams(ctx, []*model.AssembledExam{{Ancode: 100, MaxDuration: 90}}); err != nil {
		t.Fatal(err)
	}
	third := second.Add(24 * time.Hour)
	if _, err := p.SetExamTime(ctx, 100, third); err != nil {
		t.Fatalf("SetExamTime: %v", err)
	}
	assertEntry("after the move", true, third)
	assertPre("after the move", true, third)
}
