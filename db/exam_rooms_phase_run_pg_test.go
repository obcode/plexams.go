package db_test

import (
	"encoding/json"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/internal/pgtest"
)

// fillDistinct gives every field below v its own non-zero value: lists get one
// element, pointers are allocated. By reflection for the reason given at
// distinctGenerationConfig -- a field added to the report later takes part in
// the round trip without anyone remembering this test.
func fillDistinct(t *testing.T, v reflect.Value, n *int) {
	t.Helper()
	*n++
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillDistinct(t, v.Elem(), n)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillDistinct(t, v.Index(0), n)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			v.Set(reflect.ValueOf(time.Date(2027, 1, 25, 8, 30, 0, 0, time.Local).Add(time.Duration(*n) * time.Minute)))
			return
		}
		for i := range v.NumField() {
			fillDistinct(t, v.Field(i), n)
		}
	case reflect.Int:
		v.SetInt(int64(100 + *n))
	case reflect.Float64:
		v.SetFloat(float64(*n) + 0.5)
	case reflect.String:
		v.SetString("s" + strconv.Itoa(*n))
	case reflect.Bool:
		v.SetBool(true)
	default:
		t.Fatalf("kind %s (%s) is not handled by this fixture", v.Kind(), v.Type())
	}
}

func distinctExamRoomsPhaseRun(t *testing.T) *model.ExamRoomsPhaseRun {
	t.Helper()
	report := &model.ExamScheduleReport{}
	n := 0
	fillDistinct(t, reflect.ValueOf(report).Elem(), &n)
	return &model.ExamRoomsPhaseRun{
		FinishedAt: time.Date(2026, 12, 7, 9, 12, 0, 0, time.Local),
		StartedBy:  "Erika Musterfrau",
		Report:     report,
	}
}

func TestExamRoomsPhaseRunMissingReturnsNilNil(t *testing.T) {
	pg := pgtest.NewDBWithSemester(t)

	got, err := pg.ExamRoomsPhaseRun(t.Context())
	if err != nil {
		t.Fatalf("ExamRoomsPhaseRun: %v", err)
	}
	if got != nil {
		t.Errorf("ExamRoomsPhaseRun = %v, want nil before the first run", got)
	}
}

// TestExamRoomsPhaseRunRoundTrip: what the run reported comes back field by
// field, and the next run replaces it instead of adding a second row.
func TestExamRoomsPhaseRunRoundTrip(t *testing.T) {
	pg := pgtest.NewDBWithSemester(t)
	ctx := t.Context()

	first := distinctExamRoomsPhaseRun(t)
	if err := pg.SaveExamRoomsPhaseRun(ctx, first); err != nil {
		t.Fatalf("SaveExamRoomsPhaseRun: %v", err)
	}

	want := distinctExamRoomsPhaseRun(t)
	want.FinishedAt = want.FinishedAt.Add(time.Hour)
	want.StartedBy = "Max Mustermann"
	want.Report.Seed = 4711
	if err := pg.SaveExamRoomsPhaseRun(ctx, want); err != nil {
		t.Fatalf("SaveExamRoomsPhaseRun again: %v", err)
	}
	if n := count(t, pg, `select count(*) from exam_rooms_phase_run`); n != 1 {
		t.Errorf("exam_rooms_phase_run rows = %d, want 1", n)
	}

	got, err := pg.ExamRoomsPhaseRun(ctx)
	if err != nil {
		t.Fatalf("ExamRoomsPhaseRun: %v", err)
	}
	if got == nil {
		t.Fatal("ExamRoomsPhaseRun = nil, want the second run")
	}
	if !got.FinishedAt.Equal(want.FinishedAt) || got.StartedBy != want.StartedBy {
		t.Errorf("run = %v by %q, want %v by %q", got.FinishedAt, got.StartedBy, want.FinishedAt, want.StartedBy)
	}

	// The conflicts name students and are deliberately not kept.
	if len(want.Report.Conflicts) == 0 || len(want.Report.Conflicts[0].AffectedStudents) == 0 {
		t.Fatal("the fixture carries no conflict with students, so the test below proves nothing")
	}
	if len(got.Report.Conflicts) != 0 || len(got.Report.ResolvedConflicts) != 0 {
		t.Errorf("conflicts were stored: %d current, %d resolved", len(got.Report.Conflicts), len(got.Report.ResolvedConflicts))
	}
	want.Report.Conflicts = []*model.ExamScheduleConflict{}
	want.Report.ResolvedConflicts = []*model.ExamScheduleConflict{}

	// Compared as JSON: a time read back carries another *time.Location than
	// the one written, which reflect.DeepEqual would report as a difference.
	wantJSON, _ := json.Marshal(want.Report)
	gotJSON, _ := json.Marshal(got.Report)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("report changed on the way through jsonb:\n got %s\nwant %s", gotJSON, wantJSON)
	}
	if got.Report.RoomsPhase == nil || len(got.Report.RoomsPhase.Slots) != 1 ||
		len(got.Report.RoomsPhase.Slots[0].Exams) != 1 {
		t.Errorf("the per-start-time detail did not survive: %s", gotJSON)
	}
}

// TestExamRoomsPhaseRunOfAnotherFormatIsNone: an outdated snapshot must not
// fail the page that merely shows it.
func TestExamRoomsPhaseRunOfAnotherFormatIsNone(t *testing.T) {
	pg := pgtest.NewDBWithSemester(t)
	ctx := t.Context()

	if err := pg.SaveExamRoomsPhaseRun(ctx, distinctExamRoomsPhaseRun(t)); err != nil {
		t.Fatalf("SaveExamRoomsPhaseRun: %v", err)
	}
	exec(t, pg, `update exam_rooms_phase_run set format_version = format_version + 1`)

	got, err := pg.ExamRoomsPhaseRun(ctx)
	if err != nil {
		t.Fatalf("ExamRoomsPhaseRun: %v", err)
	}
	if got != nil {
		t.Errorf("ExamRoomsPhaseRun = %v, want nil for another format version", got)
	}
}
