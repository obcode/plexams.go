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

func TestMoveToEnrolmentPrograms(t *testing.T) {
	known := map[string]bool{"WD": true, "WT": true, "IN": true, "DC": true, "DC-M": true, "IF": true}
	nta := &model.NTA{Mtknr: "in"}
	wd := &model.EnhancedPrimussExam{
		Exam: &model.PrimussExam{Program: "WD", AnCode: 246, Module: "M"},
		StudentRegs: []*model.EnhancedStudentReg{
			{Mtknr: "wd", Program: "WD"},
			{Mtknr: "in", Program: "IN"}, // own program, no IN list -> moved
			{Mtknr: "rs", Program: "RS"}, // other faculty -> stays
			{Mtknr: "if", Program: "IF"}, // the exam has an IF list -> stays
		},
		Ntas: []*model.NTA{nta},
	}
	ifx := &model.EnhancedPrimussExam{Exam: &model.PrimussExam{Program: "IF"}}
	dcm := &model.EnhancedPrimussExam{
		Exam:        &model.PrimussExam{Program: "DC-M"},
		StudentRegs: []*model.EnhancedStudentReg{{Mtknr: "dc", Program: "DC"}}, // same letters -> stays
	}

	out := moveToEnrolmentPrograms([]*model.EnhancedPrimussExam{wd, ifx, dcm}, 999, func(p string) bool { return known[p] })

	if len(out) != 4 {
		t.Fatalf("want one extra group, got %d lists", len(out))
	}
	in := out[3]
	if !in.WithoutPrimussList || in.Exam.Program != "IN" || in.Exam.AnCode != 999 || in.Exam.Module != "M" {
		t.Errorf("unexpected group: %+v / %+v", in, in.Exam)
	}
	if len(in.StudentRegs) != 1 || in.StudentRegs[0].Mtknr != "in" || len(in.Ntas) != 1 {
		t.Errorf("IN group must hold the student and her NTA: %+v", in)
	}
	if len(wd.StudentRegs) != 3 || len(wd.Ntas) != 0 {
		t.Errorf("WD must keep wd, rs, if and lose the NTA: %+v", wd.StudentRegs)
	}
	if len(dcm.StudentRegs) != 1 {
		t.Error("a DC student in the DC-M list must stay")
	}
}

func TestExamForMailListsOtherFacultiesSeparately(t *testing.T) {
	wd := &model.EnhancedPrimussExam{
		Exam:        &model.PrimussExam{Program: "WD"},
		StudentRegs: []*model.EnhancedStudentReg{{Mtknr: "1", Program: "WD"}, {Mtknr: "2", Program: "RS"}},
	}
	exam := &model.AssembledExam{Ancode: 246, PrimussExams: []*model.EnhancedPrimussExam{wd}}

	mail := examForMail(exam)

	if len(mail.PrimussExams) != 2 || mail.PrimussExams[1].Exam.Program != "RS" {
		t.Fatalf("want an RS section in the mail: %+v", mail.PrimussExams)
	}
	if len(exam.PrimussExams) != 1 || len(wd.StudentRegs) != 2 {
		t.Error("the stored exam must not change")
	}
}

func TestExamForMailDropsPlaceholderAddresses(t *testing.T) {
	stored := &model.ZPAStudent{Email: "dummy@cs.hm.edu"}
	ifx := &model.EnhancedPrimussExam{
		Exam: &model.PrimussExam{Program: "IF"},
		StudentRegs: []*model.EnhancedStudentReg{
			{Mtknr: "1", Program: "IF", ZpaStudent: &model.ZPAStudent{Email: "a@hm.edu", Gender: "w"}},
			{Mtknr: "2", Program: "DI", ZpaStudent: stored},
		},
	}
	exam := &model.AssembledExam{Ancode: 1, PrimussExams: []*model.EnhancedPrimussExam{ifx}}

	mail := examForMail(exam)

	if len(mail.PrimussExams) != 2 {
		t.Fatalf("want a DI section: %+v", mail.PrimussExams)
	}
	if mail.PrimussExams[0].StudentRegs[0].ZpaStudent == nil {
		t.Error("a real address must stay")
	}
	if mail.PrimussExams[1].StudentRegs[0].ZpaStudent != nil {
		t.Error("a placeholder address must read as not in the ZPA")
	}
	if ifx.StudentRegs[1].ZpaStudent != stored {
		t.Error("the stored registration must not change")
	}
}

func TestIsPlaceholderEmail(t *testing.T) {
	for addr, want := range map[string]bool{"": true, "dummy@cs.hm.edu": true, "Dummy@hm.edu": true, "a.dummy@hm.edu": false, "anna@hm.edu": false} {
		if got := isPlaceholderEmail(addr); got != want {
			t.Errorf("%q: got %v", addr, got)
		}
	}
}
