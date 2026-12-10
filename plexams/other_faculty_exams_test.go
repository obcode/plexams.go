package plexams

import (
	"context"
	"reflect"
	"testing"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/internal/pgtest"
)

// An exam planned by another faculty needs its Termin entered only while it is to be
// planned at all. Taken out of the plan ("nicht planen", e.g. no registrations) it keeps
// its constraint but must not be reported as missing -- the page "Prüfungen anderer FKs"
// does not list it, so the planner could not enter a Termin anyway.
func TestOtherFacultyExamsIgnoresExamsNotToPlan(t *testing.T) {
	ctx := context.Background()
	pg := pgtest.NewDBWithSemester(t)
	p := &Plexams{dbClient: pg}
	exam := func(ancode int) *model.ZPAExam {
		return &model.ZPAExam{
			AnCode: ancode, Module: "Modul", MainExamer: "Test", MainExamerID: 1,
			ExamType: "sp", ExamTypeFull: "schriftliche Prüfung", Groups: []string{},
		}
	}
	scheduledByOther, missingByOther, notToPlan := exam(397), exam(398), exam(403)
	if err := pg.CacheZPAExams([]*model.ZPAExam{scheduledByOther, missingByOther, notToPlan}); err != nil {
		t.Fatal(err)
	}
	if err := pg.SetZPAExamsToPlan(ctx, []*model.ZPAExam{scheduledByOther, missingByOther}, []*model.ZPAExam{notToPlan}); err != nil {
		t.Fatal(err)
	}
	for _, a := range []int{397, 398, 403} {
		if _, err := pg.AddConstraints(ctx, a, &model.Constraints{Ancode: a, NotPlannedByMe: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.SetExternalExamTime(ctx, 397, "25.01.2027", "10:30"); err != nil {
		t.Fatal(err)
	}

	needed, missing, err := p.otherFacultyExams(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(needed, []int{397, 398}) {
		t.Errorf("needed = %v, want [397 398] (403 is not to be planned)", needed)
	}
	if !reflect.DeepEqual(missing, []int{398}) {
		t.Errorf("missing = %v, want [398]", missing)
	}
}
