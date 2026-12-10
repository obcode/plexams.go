package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
)

// seedReferencesFixture: FK07 exams 100, 101 (IF) to plan, 102 not to plan, and the
// MUC.DAI exam DE/12, represented by the external exam 9002. Registrations with
// matching Primuss counts.
func seedReferencesFixture(t *testing.T, regs ...reg) *vfix {
	t.Helper()
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(101, "B", "IF")}, zpaExam(102, "C", "IF"))
	f.external(9002, "Datenbanken MUC.DAI", model.ZPAPrimussAncodes{Program: "DE", Ancode: 12})
	f.primussExams("IF", 100, 101, 102)
	f.primussExams("DE", 12)
	if len(regs) == 0 {
		regs = []reg{{"IF", 100, "00000001", "IF"}, {"IF", 101, "00000001", "IF"}, {"DE", 12, "00000002", "DE"}}
	}
	f.primussRegs(regs...)
	f.prepare()
	return f
}

func (f *vfix) jointLink(program string, primussAncode int, ancode *int) {
	f.t.Helper()
	status := "unresolved"
	if ancode != nil {
		status = "linked"
	}
	if err := f.pg.UpsertJointLink(f.ctx, &db.JointLink{Program: program, PrimussAncode: primussAncode,
		Kind: "external", Ancode: ancode, Status: status, Source: "auto", Module: "Modul", MainExamer: "Prüfer"}); err != nil {
		f.t.Fatal(err)
	}
}

func TestValidateDBReferencesClean(t *testing.T) {
	f := seedReferencesFixture(t)
	if _, err := f.pg.SetExamDurationOverride(f.ctx, 100, 120); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pg.SetExamDurationOverride(f.ctx, 9002, 60); err != nil {
		t.Fatal(err)
	}
	if err := f.pg.UpsertCanShareSlot(f.ctx, 100, 9002); err != nil {
		t.Fatal(err)
	}
	ext := 9002
	f.jointLink("DE", 12, &ext)

	report, err := f.p.ValidateDBReferences(newDiscardReporter())
	expectFindings(t, report, err)
}

// Overrides and pairs of exams that are not planned (any more) do nothing.
func TestValidateDBReferencesToExamsNotPlanned(t *testing.T) {
	f := seedReferencesFixture(t)
	if _, err := f.pg.SetExamDurationOverride(f.ctx, 102, 120); err != nil {
		t.Fatal(err)
	}
	if err := f.pg.UpsertCanShareSlot(f.ctx, 100, 102); err != nil {
		t.Fatal(err)
	}

	report, err := f.p.ValidateDBReferences(newDiscardReporter())
	expectFindings(t, report, err,
		warnAt(102, "abweichende Dauer (120 Minuten) ist für Ancode 102"),
		warnAt(102, "Das Paar (100, 102)"),
	)
}

// A joint link pointing at an ancode that no longer exists, and one that is not
// linked yet.
func TestValidateDBReferencesJointLinks(t *testing.T) {
	f := seedReferencesFixture(t)
	gone := 9099
	f.jointLink("DE", 12, &gone)
	f.jointLink("DE", 13, nil)

	report, err := f.p.ValidateDBReferences(newDiscardReporter())
	expectFindings(t, report, err,
		warnAt(9099, "DE/12 (gemeinsamer Studiengang) zeigt auf Ancode 9099"),
		infoAt(0, "DE/13 eines gemeinsamen Studiengangs ist noch mit keiner Prüfung verknüpft"),
	)
}

// A student registered twice for the same exam, as the Primuss data really has it.
func TestValidateDBReferencesDuplicateRegistration(t *testing.T) {
	f := seedReferencesFixture(t,
		reg{"IF", 100, "00000001", "IF"},
		reg{"IF", 100, "00000001", "IF"},
		reg{"IF", 101, "00000002", "IF"},
	)

	report, err := f.p.ValidateDBReferences(newDiscardReporter())
	expectFindings(t, report, err, warnAt(100, "Studiengang IF, Prüfung 100: Matrikelnummer 00000001 ist 2-mal"))
}
