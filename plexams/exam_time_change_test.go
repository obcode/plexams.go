package plexams

import (
	"context"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/internal/pgtest"
	"github.com/obcode/plexams.go/plexams/apierr"
)

func seedOneAssembledExam(t *testing.T) (*Plexams, context.Context) {
	t.Helper()
	ctx := context.Background()
	pg := pgtest.NewDBWithSemester(t)
	p := &Plexams{dbClient: pg}
	zpaExam := &model.ZPAExam{
		AnCode: 100, Module: "Analysis", MainExamer: "Test", MainExamerID: 1,
		ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Groups: []string{},
	}
	if err := pg.CacheZPAExams([]*model.ZPAExam{zpaExam}); err != nil {
		t.Fatal(err)
	}
	if err := pg.CacheAssembledExams(ctx, []*model.AssembledExam{{Ancode: 100, ZpaExam: zpaExam, MaxDuration: 90}}); err != nil {
		t.Fatal(err)
	}
	if err := pg.SetZPAExamsToPlan(ctx, []*model.ZPAExam{zpaExam}, nil); err != nil {
		t.Fatal(err)
	}
	return p, ctx
}

func planEntryAt(t *testing.T, p *Plexams, ctx context.Context) *model.PlanEntry {
	t.Helper()
	e, err := p.dbClient.PlanEntry(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// Every manual move is recorded with the old and the new time; undoing the latest
// one puts the exam back, undoing the undo is a redo, and an older change whose exam
// has been moved since is refused.
func TestUndoExamTimeChange(t *testing.T) {
	p, ctx := seedOneAssembledExam(t)
	first := time.Date(2027, 1, 25, 10, 30, 0, 0, time.Local)
	second := first.Add(2 * time.Hour)

	if _, err := p.SetExamTime(ctx, 100, first); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetExamTime(ctx, 100, first); err != nil { // no change, no record
		t.Fatal(err)
	}
	if _, err := p.SetExamTime(ctx, 100, second); err != nil {
		t.Fatal(err)
	}

	changes, err := p.ExamTimeChanges(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 {
		t.Fatalf("got %d changes, want 2", len(changes))
	}
	latest, older := changes[0], changes[1]
	if !latest.OldStarttime.Equal(first) || !latest.NewStarttime.Equal(second) || !latest.Undoable {
		t.Errorf("latest = %+v, want first -> second, undoable", latest)
	}
	if older.OldStarttime != nil || !older.NewStarttime.Equal(first) || older.Undoable {
		t.Errorf("older = %+v, want nil -> first, not undoable", older)
	}
	if latest.Module == nil || *latest.Module != "Analysis" {
		t.Errorf("module = %v, want Analysis", latest.Module)
	}

	if _, err := p.UndoExamTimeChange(ctx, older.ID); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("undo of an overtaken change: err = %v, want INVALID_INPUT", err)
	}

	undo, err := p.UndoExamTimeChange(ctx, latest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if undo.Operation != opUndo || undo.UndoesID == nil || *undo.UndoesID != latest.ID || !undo.Undoable {
		t.Errorf("undo = %+v", undo)
	}
	if e := planEntryAt(t, p, ctx); e == nil || !e.Starttime.Equal(first) {
		t.Errorf("after undo: %+v, want at %v", e, first)
	}
	if _, err := p.UndoExamTimeChange(ctx, latest.ID); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("second undo: err = %v, want INVALID_INPUT", err)
	}

	// Undo the undo: back to the second time.
	if _, err := p.UndoExamTimeChange(ctx, undo.ID); err != nil {
		t.Fatal(err)
	}
	if e := planEntryAt(t, p, ctx); e == nil || !e.Starttime.Equal(second) {
		t.Errorf("after redo: %+v, want at %v", e, second)
	}
}

// Undoing the first placement takes the exam out of the plan again; undoing a fix
// restores the lock as it was.
func TestUndoRestoresNoTimeAndTheOldLock(t *testing.T) {
	p, ctx := seedOneAssembledExam(t)
	first := time.Date(2027, 1, 25, 10, 30, 0, 0, time.Local)
	second := first.Add(2 * time.Hour)

	if _, err := p.SetExamTime(ctx, 100, first); err != nil {
		t.Fatal(err)
	}
	if _, err := p.FixExamTime(ctx, 100, second); err != nil {
		t.Fatal(err)
	}
	changes, err := p.ExamTimeChanges(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if changes[0].Operation != opFixExamTime || !changes[0].NewLocked || changes[0].OldLocked {
		t.Fatalf("fix change = %+v", changes[0])
	}
	if _, err := p.UndoExamTimeChange(ctx, changes[0].ID); err != nil {
		t.Fatal(err)
	}
	if e := planEntryAt(t, p, ctx); e == nil || e.Locked || !e.Starttime.Equal(first) {
		t.Errorf("after undoing the fix: %+v, want unlocked at %v", e, first)
	}
	if _, err := p.UndoExamTimeChange(ctx, changes[1].ID); err != nil {
		t.Fatal(err)
	}
	if e := planEntryAt(t, p, ctx); e != nil {
		t.Errorf("after undoing the first placement: %+v, want no plan entry", e)
	}
}
