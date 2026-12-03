package plexams

import (
	"strings"
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

func TestRejectReasonsProgramMismatch(t *testing.T) {
	reg := &model.ZPAStudentReg{Mtknr: "11111111", Program: "DA"}
	got := rejectReasons(reg, &model.ZPAStudentRegError{
		Program: "Does not meet student's (11111111) program: DA != RS",
	})
	if len(got) != 1 || got[0].kind != model.ZPARegRejectionKindProgramMismatch ||
		got[0].zpaProgram != "RS" || got[0].reason != "Plexams meldet DA, laut ZPA eingeschrieben in RS" {
		t.Errorf("unexpected reasons: %+v", got)
	}
	if strings.Contains(got[0].zpaMessage, "11111111") {
		t.Errorf("matriculation number must not be shown: %q", got[0].zpaMessage)
	}
}

func TestRejectReasonsExamUnknown(t *testing.T) {
	reg := &model.ZPAStudentReg{Mtknr: "11111111", Program: "IF", AnCode: 161}
	got := rejectReasons(reg, &model.ZPAStudentRegError{Exam: "Exam does not exist: 2026 WS / 161"})
	if len(got) != 1 || got[0].kind != model.ZPARegRejectionKindExamUnknown {
		t.Errorf("unexpected reasons: %+v", got)
	}
}

func TestRejectReasonsOtherKeepsZPAText(t *testing.T) {
	reg := &model.ZPAStudentReg{Mtknr: "11111111", Program: "IF"}
	got := rejectReasons(reg, &model.ZPAStudentRegError{Mtknr: "Student (11111111) not found"})
	if len(got) != 1 || got[0].kind != model.ZPARegRejectionKindOther ||
		got[0].zpaMessage != "Student not found" {
		t.Errorf("unexpected reasons: %+v", got)
	}
}

func TestRejectReasonsNotConnected(t *testing.T) {
	reg := &model.ZPAStudentReg{Mtknr: "11111111", Program: "IF", AnCode: 161}
	got := rejectReasons(reg, &model.ZPAStudentRegError{NotConnected: true, ListProgram: "IF"})
	if len(got) != 1 || got[0].kind != model.ZPARegRejectionKindNotConnected ||
		got[0].reason != "Die Primuss-Prüfung IF/161 ist keiner ZPA-Prüfung zugeordnet und wurde nicht gesendet" {
		t.Errorf("unexpected reasons: %+v", got)
	}
}
