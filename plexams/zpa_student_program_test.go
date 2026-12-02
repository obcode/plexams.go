package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

func TestStudentZpaProgram(t *testing.T) {
	bachelor, master := "Bachelor", "Master"
	programs := []*model.StudyProgram{
		{Shortname: "DC", Degree: &bachelor},
		{Shortname: "DC-M", Degree: &master},
		{Shortname: "IF", Degree: &bachelor},
		{Shortname: "IN", Degree: &master},
		{Shortname: "WX", ZpaCode: "WZ"},
	}
	for _, tc := range []struct{ stg, degree, want string }{
		{"IN", "M", "IN"},
		{"DC", "B", "DC"},
		{"DC", "M", "DC-M"},
		{"DC", "", "DC"},
		{"WX", "B", "WZ"},
		{"RS", "M", "RS"}, // another faculty's program
		{"", "B", ""},
	} {
		if got := studentZpaProgram(tc.stg, tc.degree, programs); got != tc.want {
			t.Errorf("studentZpaProgram(%q, %q) = %q, want %q", tc.stg, tc.degree, got, tc.want)
		}
	}
}

func TestZpaProgramForRegFallsBackToExamProgram(t *testing.T) {
	master := 90
	degrees := map[int]string{84: "B", 90: "M"}
	m := "Master"
	programs := []*model.StudyProgram{{Shortname: "DC"}, {Shortname: "DC-M", Degree: &m}}

	if got := zpaProgramForReg(&model.StudentReg{Program: "DC", Aaspf: &master}, "WD", degrees, programs); got != "DC-M" {
		t.Errorf("want the student's program DC-M, got %q", got)
	}
	if got := zpaProgramForReg(&model.StudentReg{}, "WD", degrees, programs); got != "WD" {
		t.Errorf("without Stg want the exam's program WD, got %q", got)
	}
}
