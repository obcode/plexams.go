package plexams

import (
	"slices"
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

// The GUI offers ✕ only for programs listed here, so the field must be sorted,
// carry each manual mapping's program and never be nil (non-null in GraphQL).
func TestProgramsOfAddedMappings(t *testing.T) {
	for _, disconnected := range []bool{false, true} {
		if got := programsOf(nil, disconnected); got == nil || len(got) != 0 {
			t.Errorf("programsOf(nil, %v) = %#v, want empty non-nil slice", disconnected, got)
		}
	}
	added := []model.ZPAPrimussAncodes{
		{Program: "IF", Ancode: 7}, {Program: "DC", Ancode: 1},
		{Program: "WT", Ancode: 0}, {Program: "WD", Ancode: 0},
	}
	if got, want := programsOf(added, false), []string{"DC", "IF"}; !slices.Equal(got, want) {
		t.Errorf("programsOf(added) = %v, want %v", got, want)
	}
	if got, want := programsOf(added, true), []string{"WD", "WT"}; !slices.Equal(got, want) {
		t.Errorf("programsOf(disconnected) = %v, want %v", got, want)
	}
}

// A ZPA mapping switched off by hand (manual mapping to 0) must not connect a
// Primuss exam, raise a "nicht gefunden" hint or count as an owner of it.
func TestDisconnectedZPAMappingIsSkipped(t *testing.T) {
	zpa := &model.ZPAExam{AnCode: 362, Module: "Software-Architektur", MainExamer: "Ebke, Johannes",
		PrimussAncodes: []model.ZPAPrimussAncodes{{Program: "IF", Ancode: 362}, {Program: "WD", Ancode: 362}}}
	merged := withAddedPrimussAncodes(zpa, []model.ZPAPrimussAncodes{{Program: "IF", Ancode: 0}})
	idx := &primussExamIndex{
		byAncode: map[string]map[int]*model.PrimussExam{
			"IF": {362: {Program: "IF", AnCode: 362, Module: "Software-Architektur", MainExamer: "Hafner U."}},
			"WD": {362: {Program: "WD", AnCode: 362, Module: "Software-Architektur", MainExamer: "Hafner U."}},
		},
	}
	exam := computeConnectedExternalExam(merged, []model.ZPAPrimussAncodes{{Program: "IF", Ancode: 0}}, idx)
	if len(exam.PrimussExams) != 1 || exam.PrimussExams[0].Program != "WD" {
		t.Errorf("primussExams = %v, want only WD/362", exam.PrimussExams)
	}
	if len(exam.Warnings) != 0 {
		t.Errorf("warnings = %v, want none", exam.Warnings)
	}
	if !slices.Equal(exam.DisconnectedPrograms, []string{"IF"}) || len(exam.AddedPrograms) != 0 {
		t.Errorf("added = %v, disconnected = %v", exam.AddedPrograms, exam.DisconnectedPrograms)
	}
}

// After switching a program off, the row must not suggest that program again.
func TestDropSuggestionsForDisconnected(t *testing.T) {
	wt, wd := "WT", "WD"
	exam := &model.ConnectedExam{
		OtherPrimussExams: []*model.PrimussExam{{Program: "WT", AnCode: 114}, {Program: "IF", AnCode: 114}},
		Warnings: []*model.ConnectedExamWarning{
			{Level: "warning", Message: "gleiche Nummer auch in WT/114", Program: &wt},
			{Level: "info", Message: "WD-Schreibweise", Program: &wd},
			{Level: "warning", Message: "ohne Bezug"},
		},
	}
	dropSuggestionsFor(exam, []string{"WT"})
	if len(exam.OtherPrimussExams) != 1 || exam.OtherPrimussExams[0].Program != "IF" {
		t.Errorf("otherPrimussExams = %v, want only IF", exam.OtherPrimussExams)
	}
	if len(exam.Warnings) != 2 {
		t.Errorf("warnings = %d, want 2 (WT hint dropped)", len(exam.Warnings))
	}
}
