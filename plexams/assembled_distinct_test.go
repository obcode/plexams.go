package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

func TestDistinctStudentsAndNtas(t *testing.T) {
	nta := &model.NTA{Mtknr: "2"}
	exams := []*model.EnhancedPrimussExam{
		{StudentRegs: []*model.EnhancedStudentReg{{Mtknr: "1"}, {Mtknr: "2"}}, Ntas: []*model.NTA{nta}},
		// the same students again from a second Sammelliste, plus one more
		{StudentRegs: []*model.EnhancedStudentReg{{Mtknr: "2"}, {Mtknr: "3"}}, Ntas: []*model.NTA{nta}},
	}
	count, ntas := distinctStudentsAndNtas(exams)
	if count != 3 {
		t.Errorf("want 3 students, got %d", count)
	}
	if len(ntas) != 1 {
		t.Errorf("want the NTA once, got %d", len(ntas))
	}
}
