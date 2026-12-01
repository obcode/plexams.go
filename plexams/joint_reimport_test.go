package plexams

import (
	"strings"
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

// An older version could cost an external exam its imported mapping (a manual
// mapping onto its own number turned the row manual, the next one deleted it).
// The re-import then generated a second exam and left the planned one orphaned.
// It now recognises the orphan by the stored joint link and gives it its key back.
func TestJointReimportRestoresOrphanedExam(t *testing.T) {
	p := jointImportPlexams(t)
	ctx := t.Context()

	existing, _, err := p.existingExternalByPrimuss(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ancode := existing[primussKey{"DE", 12}]

	// orphan it: same exam, no imported mapping; the joint link still points here
	if err := p.dbClient.DeleteExternalExam(ctx, ancode); err != nil {
		t.Fatal(err)
	}
	if err := p.dbClient.AddExternalExam(ctx, &model.ZPAExam{AnCode: ancode, Module: "Mathe", MainExamer: "Prof A", Faculty: "FK03"}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2027, 2, 2, 9, 0, 0, 0, time.Local)
	if _, err := p.dbClient.AddExamToSlot(ctx, &model.PlanEntry{Ancode: ancode, Starttime: &start, External: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.dbClient.ReplacePrimussExams(ctx, "DE", []db.PrimussExamRow{
		{Ancode: 2, Module: "Mathe", MainExamer: "Prof A", Raw: map[string]any{}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddPrimussAncode(ctx, ancode, "DE", 2); err != nil {
		t.Fatal(err)
	}

	orphan, err := p.GetConnectedExam(ctx, ancode)
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(orphan, "keiner Zeile aus dem Import") {
		t.Errorf("orphan without warning: %+v", orphan.Warnings)
	}

	res, err := p.ImportJointExams(ctx, jointCSVHeader+"12;Mathe;schriftlich;90;Prof Korrigiert;;DE;FK03\n")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExamsCreated != 0 || res.ExamsRemoved != 0 || res.ExamsExisting != 1 {
		t.Errorf("re-import = %+v, want the orphan recognised: 1 existing, nothing created/removed", res)
	}
	exam, err := p.GetConnectedExam(ctx, ancode)
	if err != nil {
		t.Fatal(err)
	}
	if exam.ZpaExam.MainExamer != "Prof Korrigiert" {
		t.Errorf("mainExamer = %q, want the corrected one", exam.ZpaExam.MainExamer)
	}
	if len(exam.PrimussExams) != 1 || exam.PrimussExams[0].AnCode != 2 {
		t.Errorf("connected = %+v, want the manual DE/2", exam.PrimussExams)
	}
	if hasWarning(exam, "keiner Zeile aus dem Import") {
		t.Errorf("still warned as orphan: %+v", exam.Warnings)
	}
	if entry, err := p.dbClient.PlanEntry(ctx, ancode); err != nil || entry == nil || entry.Starttime == nil || !entry.Starttime.Equal(start) {
		t.Errorf("plan entry lost: %+v, %v", entry, err)
	}
}

// Two exams connected to the same Primuss exam count its registrations twice;
// both say so.
func TestSharedPrimussExamIsAnError(t *testing.T) {
	p := jointImportPlexams(t)
	ctx := t.Context()

	existing, _, err := p.existingExternalByPrimuss(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a, b := existing[primussKey{"DE", 12}], existing[primussKey{"ID", 56}]
	if _, err := p.dbClient.ReplacePrimussExams(ctx, "DE", []db.PrimussExamRow{
		{Ancode: 2, Module: "Mathe", MainExamer: "Prof A", Raw: map[string]any{}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, ancode := range []int{a, b} {
		if _, err := p.AddPrimussAncode(ctx, ancode, "DE", 2); err != nil {
			t.Fatal(err)
		}
	}

	all, err := p.GetConnectedExams(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		if (c.ZpaExam.AnCode == a || c.ZpaExam.AnCode == b) && !hasWarning(c, "ist auch mit") {
			t.Errorf("%d: no warning about the shared Primuss exam: %+v", c.ZpaExam.AnCode, c.Warnings)
		}
	}
	single, err := p.GetConnectedExam(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if !hasWarning(single, "ist auch mit") {
		t.Errorf("GetConnectedExam: no warning about the shared Primuss exam: %+v", single.Warnings)
	}
}

func hasWarning(exam *model.ConnectedExam, substr string) bool {
	for _, w := range exam.Warnings {
		if strings.Contains(w.Message, substr) {
			return true
		}
	}
	return false
}

// The production case of 2026-12-01: the planned exam is an orphan, and the
// re-import generated a duplicate that now carries the import row. adoptJointExam
// gives the row back to the orphan and removes the duplicate, so the planner can
// fix it without SQL.
func TestAdoptJointExamReplacesDuplicate(t *testing.T) {
	p := jointImportPlexams(t)
	ctx := t.Context()

	existing, _, err := p.existingExternalByPrimuss(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dup := existing[primussKey{"DE", 12}]
	const orphan = 90013
	if err := p.dbClient.AddExternalExam(ctx, &model.ZPAExam{AnCode: orphan, Module: "Mathe", MainExamer: "Prof Alt", Faculty: "FK03"}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2027, 2, 2, 9, 0, 0, 0, time.Local)
	if _, err := p.dbClient.AddExamToSlot(ctx, &model.PlanEntry{Ancode: orphan, Starttime: &start, External: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.dbClient.ReplacePrimussExams(ctx, "DE", []db.PrimussExamRow{
		{Ancode: 2, Module: "Mathe", MainExamer: "Prof A", Raw: map[string]any{}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddPrimussAncode(ctx, dup, "DE", 2); err != nil {
		t.Fatal(err)
	}

	before, err := p.GetConnectedExam(ctx, orphan)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.JointOrphanCandidates) == 0 || before.JointOrphanCandidates[0].PrimussAncode != 12 {
		t.Fatalf("candidates = %+v, want DE/12 (same module) first", before.JointOrphanCandidates)
	}
	if notOrphan, _ := p.GetConnectedExam(ctx, dup); notOrphan.JointOrphanCandidates != nil {
		t.Errorf("candidates on a non-orphan: %+v", notOrphan.JointOrphanCandidates)
	}

	got, err := p.AdoptJointExam(ctx, orphan, "DE", 12)
	if err != nil {
		t.Fatalf("AdoptJointExam: %v", err)
	}
	if got.ZpaExam.MainExamer != "Prof A" || got.JointOrphanCandidates != nil || hasWarning(got, "keiner Zeile") {
		t.Errorf("adopted = %q, candidates %v, warnings %+v", got.ZpaExam.MainExamer, got.JointOrphanCandidates, got.Warnings)
	}
	if len(got.PrimussExams) != 1 || got.PrimussExams[0].AnCode != 2 {
		t.Errorf("manual mapping not moved over: %+v", got.PrimussExams)
	}
	if _, err := p.dbClient.ExternalExam(ctx, dup); err == nil {
		t.Errorf("duplicate %d still there", dup)
	}
	if entry, err := p.dbClient.PlanEntry(ctx, orphan); err != nil || entry == nil || !entry.Starttime.Equal(start) {
		t.Errorf("plan entry lost: %+v, %v", entry, err)
	}
	links, err := p.dbClient.JointLinks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range links {
		if l.Program == "DE" && l.PrimussAncode == 12 && (l.Ancode == nil || *l.Ancode != orphan) {
			t.Errorf("link DE/12 -> %v, want %d", l.Ancode, orphan)
		}
	}

	res, err := p.ImportJointExams(ctx, jointCSVHeader+"12;Mathe;schriftlich;90;Prof A;;DE;FK03\n")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExamsCreated != 0 || res.ExamsRemoved != 0 {
		t.Errorf("re-import after adopting = %+v, want nothing created/removed", res)
	}
}

// A duplicate that already has a date is not deleted silently.
func TestAdoptJointExamRefusesPlannedDuplicate(t *testing.T) {
	p := jointImportPlexams(t)
	ctx := t.Context()

	existing, _, err := p.existingExternalByPrimuss(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dup := existing[primussKey{"DE", 12}]
	start := time.Date(2027, 2, 3, 9, 0, 0, 0, time.Local)
	if _, err := p.dbClient.AddExamToSlot(ctx, &model.PlanEntry{Ancode: dup, Starttime: &start, External: true}); err != nil {
		t.Fatal(err)
	}
	if err := p.dbClient.AddExternalExam(ctx, &model.ZPAExam{AnCode: 90013, Module: "Mathe"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AdoptJointExam(ctx, 90013, "DE", 12); err == nil || !strings.Contains(err.Error(), "schon einen Termin") {
		t.Errorf("err = %v, want refusal because of the date", err)
	}
	if _, err := p.dbClient.ExternalExam(ctx, dup); err != nil {
		t.Errorf("duplicate deleted despite the refusal: %v", err)
	}
}
