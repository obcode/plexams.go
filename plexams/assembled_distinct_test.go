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

func TestDedupeAcrossProgramsKeepsTheEnrolmentList(t *testing.T) {
	nta := &model.NTA{Mtknr: "1"}
	dc := &model.EnhancedPrimussExam{
		Exam:        &model.PrimussExam{Program: "DC"},
		StudentRegs: []*model.EnhancedStudentReg{{Mtknr: "1", Name: "B", Program: "DC"}, {Mtknr: "2", Program: "DC"}},
		Ntas:        []*model.NTA{nta},
	}
	ifx := &model.EnhancedPrimussExam{
		Exam:        &model.PrimussExam{Program: "IF"},
		StudentRegs: []*model.EnhancedStudentReg{{Mtknr: "3", Program: "IF"}, {Mtknr: "1", Name: "B", Program: "DC"}},
		Ntas:        []*model.NTA{nta},
	}
	// IF first: the student must still stay in DC, the enrolment program
	dups := dedupeAcrossPrograms([]*model.EnhancedPrimussExam{ifx, dc})

	if len(dups) != 1 || dups[0].KeptIn != "DC" || len(dups[0].RemovedFrom) != 1 || dups[0].RemovedFrom[0] != "IF" {
		t.Fatalf("unexpected duplicates: %+v", dups)
	}
	if len(ifx.StudentRegs) != 1 || ifx.StudentRegs[0].Mtknr != "3" || len(ifx.Ntas) != 0 {
		t.Errorf("student must be taken out of IF, NTA included: %+v / %+v", ifx.StudentRegs, ifx.Ntas)
	}
	if len(dc.StudentRegs) != 2 || len(dc.Ntas) != 1 {
		t.Errorf("DC must keep the student and the NTA")
	}
}

func TestDedupeAcrossProgramsFallsBackToFirstList(t *testing.T) {
	a := &model.EnhancedPrimussExam{Exam: &model.PrimussExam{Program: "WD"},
		StudentRegs: []*model.EnhancedStudentReg{{Mtknr: "1", Program: "RS"}}}
	b := &model.EnhancedPrimussExam{Exam: &model.PrimussExam{Program: "WT"},
		StudentRegs: []*model.EnhancedStudentReg{{Mtknr: "1", Program: "RS"}}}
	dups := dedupeAcrossPrograms([]*model.EnhancedPrimussExam{a, b})
	if len(dups) != 1 || dups[0].KeptIn != "WD" || len(b.StudentRegs) != 0 {
		t.Errorf("want the student kept in the first list WD: %+v", dups)
	}
}
