package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

// The conflict list of the saved plan ("Konflikte des aktuellen Plans") must show a
// conflict with another faculty's exam at an off-grid time (13:30 next to our 10:30
// exam the same day). It used to keep only exams on the start-time grid, so such a
// pair never appeared -- the GS case of 2026-12-10.
func TestExamScheduleConflictsIncludeOffGridForeignExam(t *testing.T) {
	f := newValFixture(t)
	f.exam(100, 90)
	f.external(90001, 90)
	f.commit()
	f.place(100, bt(2027, 1, 26, 10, 30))
	f.placeExternal(90001, bt(2027, 1, 26, 13, 30))
	f.students(student("00000001", 100, 90001), student("00000002", 100, 90001))

	conflicts, err := f.p.ExamScheduleConflicts(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found *model.ExamScheduleConflict
	for _, c := range conflicts {
		if (c.Ancode1 == 100 && c.Ancode2 == 90001) || (c.Ancode1 == 90001 && c.Ancode2 == 100) {
			found = c
		}
	}
	if found == nil {
		t.Fatalf("conflict 100 x 90001 (13:30, off the grid) missing; got %d conflicts", len(conflicts))
	}
	if found.StudentCount != 2 {
		t.Errorf("studentCount = %d, want 2", found.StudentCount)
	}
	if found.Proximity == "SAME_SLOT" {
		t.Errorf("proximity = %v, want a same-day kind", found.Proximity)
	}
}
