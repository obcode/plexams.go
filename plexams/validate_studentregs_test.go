package plexams

import (
	"strings"
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

func TestValidateStudentRegsSkipsWithoutRegistrations(t *testing.T) {
	f := newWinterVFix(t)

	report, err := f.p.ValidateStudentRegs(newDiscardReporter())
	if err != nil {
		t.Fatal(err)
	}
	if !report.Skipped || !report.Ok {
		t.Errorf("report = %+v, want skipped and ok", report)
	}
}

// Several exams of one program are the normal case.
func TestValidateStudentRegsOneProgram(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF")})
	f.primussExams("IF", 100, 101)
	f.primussRegs(reg{"IF", 100, "00000001", "IF"}, reg{"IF", 101, "00000001", "IF"})
	f.prepare()

	report, err := f.p.ValidateStudentRegs(newDiscardReporter())
	expectFindings(t, report, err)
}

// A student registered in an FK07 program and for a MUC.DAI exam: an info naming
// the Primuss identities (program/Primuss ancode) and the exams behind them --
// looked up by their internal ancode, so the external exam's module shows up.
func TestValidateStudentRegsSeveralPrograms(t *testing.T) {
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "Analysis", "IF")})
	f.external(9002, "Datenbanken MUC.DAI", model.ZPAPrimussAncodes{Program: "DE", Ancode: 12})
	f.primussExams("IF", 100)
	f.primussExams("DE", 12)
	f.primussRegs(reg{"IF", 100, "00000001", "IF"}, reg{"DE", 12, "00000001", "IF"}, reg{"DE", 12, "00000002", "DE"})
	f.prepare()

	report, err := f.p.ValidateStudentRegs(newDiscardReporter())
	expectFindings(t, report, err, infoAt(0, "DE/12: Datenbanken MUC.DAI"))
	finding := report.Findings[0]
	if finding.StudentMtknr == nil || *finding.StudentMtknr != "00000001" {
		t.Errorf("studentMtknr = %v, want 00000001", finding.StudentMtknr)
	}
	for _, s := range []string{"IF/100: Analysis", "Matrikelnummer 00000001"} {
		if !strings.Contains(finding.Message, s) {
			t.Errorf("message %q lacks %q", finding.Message, s)
		}
	}
}

// An FK07 exam whose Primuss ancode differs from its ZPA ancode (a correction in
// the Prüfungsamt): the text shows the Primuss ancode, the module is found through
// the ZPA ancode.
func TestValidateStudentRegsDifferentPrimussAncode(t *testing.T) {
	f := newWinterVFix(t)
	ib := zpaExam(110, "Recht", "IB")
	ib.PrimussAncodes = []model.ZPAPrimussAncodes{{Program: "IB", Ancode: 210}}
	f.zpa([]*model.ZPAExam{zpaExam(100, "Analysis", "IF"), ib})
	f.primussExams("IF", 100)
	f.primussExams("IB", 210)
	f.primussRegs(reg{"IF", 100, "00000001", "IF"}, reg{"IB", 210, "00000001", "IF"})
	f.prepare()

	report, err := f.p.ValidateStudentRegs(newDiscardReporter())
	expectFindings(t, report, err, infoAt(0, "IB/210: Recht"))
}
