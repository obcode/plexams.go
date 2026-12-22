package plexams

import (
	"context"
	"testing"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/internal/pgtest"
	"github.com/obcode/plexams.go/plexams/apierr"
)

// seedExamMeans stores three exams: 100 digital by its aids and not marked, 200 marked
// SEB with paper aids, 300 paper and not marked (not listed). 400 is digital but not to
// plan, so its deviation is never open.
func seedExamMeans(t *testing.T) (*Plexams, context.Context) {
	t.Helper()
	ctx := context.Background()
	pg := pgtest.NewDBWithSemester(t)
	p := &Plexams{dbClient: pg}
	exam := func(ancode int, means []model.ZPAExamMean, extra string) *model.ZPAExam {
		return &model.ZPAExam{
			AnCode: ancode, Module: "Modul", MainExamer: "Test", MainExamerID: 1,
			ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Groups: []string{},
			ExamMeans: means, ExtraExamMeans: extra,
		}
	}
	dig := model.ZPAExamMean{ID: 12, ShortName: "dig", Name: "digitale Prüfung"}
	tr := model.ZPAExamMean{ID: 2, ShortName: "nicht-prog. TR", Name: "nicht-programmierbarer Taschenrechner"}
	exams := []*model.ZPAExam{
		exam(100, []model.ZPAExamMean{dig}, ""),
		exam(200, []model.ZPAExamMean{tr}, ""),
		exam(300, []model.ZPAExamMean{tr}, ""),
		exam(400, nil, "EXaHM"),
	}
	if err := pg.CacheZPAExams(exams); err != nil {
		t.Fatal(err)
	}
	if err := pg.SetZPAExamsToPlan(ctx, exams[:3], exams[3:]); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.AddConstraints(ctx, 200, &model.Constraints{Ancode: 200, RoomConstraints: &model.RoomConstraints{Seb: true}}); err != nil {
		t.Fatal(err)
	}
	return p, ctx
}

func meansItem(t *testing.T, o *model.ExamMeansCheckOverview, ancode int) *model.ExamMeansCheck {
	t.Helper()
	for _, it := range o.Items {
		if it.Ancode == ancode {
			return it
		}
	}
	return nil
}

func TestExamMeansCheck(t *testing.T) {
	p, ctx := seedExamMeans(t)

	o, err := p.ExamMeansCheck(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if o.ExamsTotal != 4 || o.ExamsWithMeans != 4 || o.Open != 2 || len(o.Items) != 3 {
		t.Fatalf("overview = total %d, with means %d, open %d, items %d; want 4, 4, 2, 3",
			o.ExamsTotal, o.ExamsWithMeans, o.Open, len(o.Items))
	}
	if it := meansItem(t, o, 100); it == nil || it.Status != model.ExamMeansStatusMissing || !it.Open {
		t.Errorf("100 = %+v, want open MISSING", it)
	}
	if it := meansItem(t, o, 200); it == nil || it.Status != model.ExamMeansStatusNotInMeans || !it.Open {
		t.Errorf("200 = %+v, want open NOT_IN_MEANS", it)
	}
	if it := meansItem(t, o, 400); it == nil || it.Open || it.Planned {
		t.Errorf("400 = %+v, want listed, not planned, not open", it)
	}
	if done, _ := p.examMeansChecked(ctx); done {
		t.Errorf("phase-0 step done with open deviations")
	}
	hints := p.openExamMeansHints(ctx)
	if len(hints) != 2 || hints[100] == "" {
		t.Errorf("hints = %v, want 100 and 200", hints)
	}

	// Accepting needs a note, and closes the deviation.
	if _, err := p.AcceptExamMeansCheck(ctx, 200, " "); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("accept without note: err = %v, want INVALID_INPUT", err)
	}
	it, err := p.AcceptExamMeansCheck(ctx, 200, "Moodle-Quiz, mit dem Prüfer geklärt")
	if err != nil {
		t.Fatal(err)
	}
	if it.Open || it.Acceptance == nil || it.Acceptance.Stale {
		t.Errorf("accepted 200 = %+v, want closed with a valid acceptance", it)
	}

	// Marking 100 as EXaHM closes it; then everything is done.
	if _, err := p.dbClient.AddConstraints(ctx, 100, &model.Constraints{Ancode: 100, RoomConstraints: &model.RoomConstraints{Exahm: true}}); err != nil {
		t.Fatal(err)
	}
	if done, err := p.examMeansChecked(ctx); err != nil || !done {
		t.Errorf("phase-0 step: done = %v, err = %v; want done", done, err)
	}

	// Changing the marking of 200 invalidates the acceptance.
	if _, err := p.dbClient.AddConstraints(ctx, 200, &model.Constraints{Ancode: 200, RoomConstraints: &model.RoomConstraints{Exahm: true}}); err != nil {
		t.Fatal(err)
	}
	o, err = p.ExamMeansCheck(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if it := meansItem(t, o, 200); it == nil || !it.Open || it.Acceptance == nil || !it.Acceptance.Stale {
		t.Errorf("200 after the marking changed = %+v, want open with a stale acceptance", it)
	}

	// Withdrawing the acceptance; an unknown ancode is NOT_FOUND.
	if it, err := p.RemoveExamMeansCheckAcceptance(ctx, 200); err != nil || it.Acceptance != nil {
		t.Errorf("remove acceptance: %+v, %v", it, err)
	}
	if _, err := p.AcceptExamMeansCheck(ctx, 999, "x"); apierr.Code(err) != apierr.CodeNotFound {
		t.Errorf("unknown ancode: err = %v, want NOT_FOUND", err)
	}

	// Setting the marking from the overview: paper closes 200, DIGITAL is refused.
	if it, err := p.SetExamMeansMarking(ctx, 200, model.ExamMeansKindNone); err != nil || it.Status != model.ExamMeansStatusOk || it.Exahm || it.Seb {
		t.Errorf("200 set to paper = %+v, %v; want OK without flags", it, err)
	}
	if _, err := p.SetExamMeansMarking(ctx, 200, model.ExamMeansKindDigital); apierr.Code(err) != apierr.CodeInvalidInput {
		t.Errorf("DIGITAL marking: err = %v, want INVALID_INPUT", err)
	}

	// The inquiry is recorded.
	if err := p.dbClient.RecordExamMeansInquiry(ctx, 100, nil); err != nil {
		t.Fatal(err)
	}
	o, _ = p.ExamMeansCheck(ctx)
	if it := meansItem(t, o, 100); it == nil || it.InquirySentAt == nil {
		t.Errorf("100 after the inquiry = %+v, want inquirySentAt", it)
	}
}

func TestSyncMeansView(t *testing.T) {
	exams := &syncSourceResult{key: "zpa-import-exams"}
	report := &SyncRunReport{Sources: []*syncSourceResult{exams}, Means: &syncMeansResult{Open: []string{"x"}}}
	if v := newSyncMeansView(report); v != nil {
		t.Errorf("open deviations without exam changes are mentioned: %+v", v)
	}
	exams.entry = &model.SyncLogEntry{Changed: 1}
	if v := newSyncMeansView(report); v == nil || len(v.Open) != 1 {
		t.Errorf("open deviations after exam changes = %+v, want listed", v)
	}
	report = &SyncRunReport{Sources: []*syncSourceResult{{key: "zpa-import-exams"}}, Means: &syncMeansResult{FirstAvailable: true}}
	if v := newSyncMeansView(report); v == nil || !v.FirstAvailable {
		t.Errorf("first aids = %+v, want mentioned", v)
	}
}
