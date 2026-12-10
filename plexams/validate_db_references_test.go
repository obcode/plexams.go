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

// The finding names the Primuss exam (program and Primuss ancode) in its text, but
// its ancode -- what the GUI links to -- must be the exam's internal ancode. For a
// joint-program exam the two differ: DE/12 is exam 9002, and an FK07 exam 12 may
// well exist.
func TestValidateDBReferencesDuplicateRegistrationOfJointExam(t *testing.T) {
	f := seedReferencesFixture(t,
		reg{"IF", 100, "00000001", "IF"},
		reg{"DE", 12, "00000002", "DE"},
		reg{"DE", 12, "00000002", "DE"},
	)

	report, err := f.p.ValidateDBReferences(newDiscardReporter())
	expectFindings(t, report, err, warnAt(9002, "Studiengang DE, Prüfung 12: Matrikelnummer 00000002 ist 2-mal"))
}

// Stored registrations disagreeing with the Primuss count, and an exam for which
// Primuss delivered no count at all.
func TestValidateDBReferencesCountMismatch(t *testing.T) {
	f := seedReferencesFixture(t)
	if _, err := f.pg.ReplacePrimussCounts(f.ctx, "IF", []db.PrimussCountRow{
		{Ancode: 100, Total: 3, Raw: map[string]any{}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pg.ReplacePrimussCounts(f.ctx, "DE", []db.PrimussCountRow{
		{Ancode: 12, Total: 2, Raw: map[string]any{}},
	}); err != nil {
		t.Fatal(err)
	}

	report, err := f.p.ValidateDBReferences(newDiscardReporter())
	expectFindings(t, report, err,
		warnAt(100, "Studiengang IF, Prüfung 100: 1 Anmeldungen sind gespeichert, Primuss nennt 3"),
		warnAt(101, "Studiengang IF, Prüfung 101: 1 Anmeldungen sind gespeichert, aber Primuss hat für diese Prüfung keine Anmeldezahl"),
		warnAt(9002, "Studiengang DE, Prüfung 12: 1 Anmeldungen sind gespeichert, Primuss nennt 2"),
	)
}

// A Primuss exam no planned exam is connected to: its registration findings carry
// no ancode rather than a wrong one.
func TestValidateDBReferencesDuplicateOfUnconnectedExam(t *testing.T) {
	f := seedReferencesFixture(t,
		reg{"IF", 100, "00000001", "IF"},
		reg{"IF", 102, "00000002", "IF"},
		reg{"IF", 102, "00000002", "IF"},
	)

	report, err := f.p.ValidateDBReferences(newDiscardReporter())
	expectFindings(t, report, err, warnAt(0, "Studiengang IF, Prüfung 102: Matrikelnummer 00000002 ist 2-mal"))
}

// An FK07 exam whose Primuss ancode differs from its ZPA ancode: IB/210 is exam 110.
func TestValidateDBReferencesDuplicateWithDifferentPrimussAncode(t *testing.T) {
	f := newWinterVFix(t)
	ib := zpaExam(110, "Recht", "IB")
	ib.PrimussAncodes = []model.ZPAPrimussAncodes{{Program: "IB", Ancode: 210}}
	f.zpa([]*model.ZPAExam{ib})
	f.primussExams("IB", 210)
	f.primussRegs(reg{"IB", 210, "00000001", "IB"}, reg{"IB", 210, "00000001", "IB"})
	f.prepare()

	report, err := f.p.ValidateDBReferences(newDiscardReporter())
	expectFindings(t, report, err, warnAt(110, "Studiengang IB, Prüfung 210: Matrikelnummer 00000001 ist 2-mal"))
}

// Registrations of a program whose Primuss exam list was never imported.
//
// CURRENT BEHAVIOUR, questionable: GetPrograms only knows programs that have Primuss
// exams, so neither these duplicate registrations nor the missing counts are
// reported -- and PrepareStudentRegs drops the registrations just as silently.
// Whether a registration list without its exam list deserves a finding is a
// product decision (the import may make it impossible in practice).
func TestValidateDBReferencesRegistrationsWithoutExamList(t *testing.T) {
	f := seedReferencesFixture(t)
	row := db.PrimussStudentRegRow{Mtknr: "00000003", PrimussAncode: 300, StudentProgram: "IB", Raw: map[string]any{}}
	if _, err := f.pg.ReplacePrimussStudentRegs(f.ctx, "IB", []db.PrimussStudentRegRow{row, row}); err != nil {
		t.Fatal(err)
	}

	report, err := f.p.ValidateDBReferences(newDiscardReporter())
	expectFindings(t, report, err)
}
