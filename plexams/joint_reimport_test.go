package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
)

// A corrected examiner in a re-imported joint CSV used to stop at the joint_exam
// table: the generated exam kept the data of its first import. It must take the
// correction over while keeping its ancode and its plan entry.
func TestJointReimportUpdatesGeneratedExam(t *testing.T) {
	p := jointImportPlexams(t)
	ctx := t.Context()

	existing, _, err := p.existingExternalByPrimuss(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ancode, ok := existing[primussKey{"DE", 12}]
	if !ok {
		t.Fatal("no external exam for DE/12")
	}
	start := time.Date(2027, 2, 2, 9, 0, 0, 0, time.Local)
	if _, err := p.dbClient.AddExamToSlot(ctx, &model.PlanEntry{Ancode: ancode, Starttime: &start, External: true}); err != nil {
		t.Fatal(err)
	}

	if _, err := p.ImportJointExams(ctx, jointCSVHeader+
		"12;Mathe neu;schriftlich;120;Prof Korrigiert;;DE;FK03\n"); err != nil {
		t.Fatalf("re-import: %v", err)
	}

	exam, err := p.dbClient.ExternalExam(ctx, ancode)
	if err != nil {
		t.Fatalf("external exam %d gone after re-import: %v", ancode, err)
	}
	if exam.MainExamer != "Prof Korrigiert" || exam.Module != "Mathe neu" || exam.Duration != 120 {
		t.Errorf("exam = %q/%q/%d, want the corrected data", exam.Module, exam.MainExamer, exam.Duration)
	}
	if entry, err := p.dbClient.PlanEntry(ctx, ancode); err != nil || entry == nil || entry.Starttime == nil || !entry.Starttime.Equal(start) {
		t.Errorf("plan entry lost or changed: %+v, %v", entry, err)
	}
}

// A manual Primuss mapping on a generated exam was stored but ignored: the
// connection only looked at the number from the joint CSV. It overrides it per
// program, as for ZPA exams, and the import keeps finding the exam by its own key.
func TestManualPrimussMappingConnectsJointExam(t *testing.T) {
	p := jointImportPlexams(t)
	ctx := t.Context()

	existing, _, err := p.existingExternalByPrimuss(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ancode := existing[primussKey{"DE", 12}]

	if _, err := p.dbClient.ReplacePrimussExams(ctx, "DE", []db.PrimussExamRow{
		{Ancode: 2, Module: "Mathe", MainExamer: "Prof A", Raw: map[string]any{}},
	}); err != nil {
		t.Fatal(err)
	}

	before, err := p.GetConnectedExam(ctx, ancode)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.PrimussExams) != 0 {
		t.Fatalf("DE/12 should not exist in Primuss, got %d connected", len(before.PrimussExams))
	}

	got, err := p.AddPrimussAncode(ctx, ancode, "DE", 2)
	if err != nil {
		t.Fatalf("AddPrimussAncode: %v", err)
	}
	if len(got.PrimussExams) != 1 || got.PrimussExams[0].AnCode != 2 {
		t.Errorf("connected = %+v, want Primuss DE/2", got.PrimussExams)
	}
	if len(got.AddedPrograms) != 1 || got.AddedPrograms[0] != "DE" {
		t.Errorf("addedPrograms = %v, want [DE]", got.AddedPrograms)
	}

	all, err := p.GetConnectedExams(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		if c.ZpaExam.AnCode == ancode && (len(c.PrimussExams) != 1 || c.PrimussExams[0].AnCode != 2) {
			t.Errorf("GetConnectedExams: %d connected to %+v, want DE/2", ancode, c.PrimussExams)
		}
	}

	// the re-import still recognises the exam by (DE, 12): no new ancode, no deletion
	res, err := p.ImportJointExams(ctx, jointCSVHeader+"12;Mathe;schriftlich;90;Prof A;;DE;FK03\n")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExamsCreated != 0 || res.ExamsRemoved != 0 || res.ExamsExisting != 1 {
		t.Errorf("re-import after manual mapping = %+v, want 1 existing, nothing created/removed", res)
	}
}
