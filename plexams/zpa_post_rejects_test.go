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
	if len(got) != 1 {
		t.Fatalf("want one reason, got %+v", got)
	}
	if !strings.Contains(got[0].label, "Studiengang passt nicht") ||
		got[0].detail != "Plexams meldet DA, laut ZPA eingeschrieben in RS" {
		t.Errorf("unexpected reason: %+v", got[0])
	}
}

func TestRejectReasonsUnknownMessageDropsMtknr(t *testing.T) {
	reg := &model.ZPAStudentReg{Mtknr: "11111111", Program: "IF"}
	got := rejectReasons(reg, &model.ZPAStudentRegError{Mtknr: "Student (11111111) not found"})
	if len(got) != 1 || strings.Contains(got[0].label, "11111111") ||
		got[0].label != "Matrikelnummer — Meldung des ZPA: Student not found" {
		t.Errorf("unexpected reason: %+v", got)
	}
}
