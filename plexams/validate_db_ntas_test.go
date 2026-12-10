package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

// seedNtaFixture: FK07 exams 100 (IF) and 102 (IB), registrations prepared after
// the NTAs are stored.
func seedNtaFixture(t *testing.T, regs []reg, ntas ...*model.NTA) *vfix {
	t.Helper()
	f := newWinterVFix(t)
	f.zpa([]*model.ZPAExam{zpaExam(100, "A", "IF"), zpaExam(102, "C", "IB")})
	f.primussExams("IF", 100)
	f.primussExams("IB", 102)
	f.primussRegs(regs...)
	for _, n := range ntas {
		f.nta(n)
	}
	f.prepare()
	return f
}

func nta(mtknr, program string, percent int) *model.NTA {
	return &model.NTA{Name: "Person " + mtknr, Mtknr: mtknr, Compensation: "Zeitverlängerung",
		DeltaDurationPercent: percent, Program: program}
}

// NTAs that reach their students, a deactivated one, one of a student not
// registered this semester and one of a joint-program student sitting an FK07 exam:
// nothing to report.
func TestValidateDBNtasClean(t *testing.T) {
	deactivated := nta("00000004", "IB", 10)
	deactivated.Deactivated = true
	f := seedNtaFixture(t,
		[]reg{
			{"IF", 100, "00000001", "IF"},
			{"IB", 102, "00000002", "IB"},
			{"IF", 100, "00000003", "DE"}, // MUC.DAI student in an FK07 exam
			{"IB", 102, "00000004", "IF"},
		},
		nta("00000001", "IF", 25),
		nta("00000002", "IB", 0),
		nta("00000003", "DE", 100),
		deactivated,
		nta("00000009", "IF", 10), // not registered this semester
	)

	report, err := f.p.ValidateDBNtas(newDiscardReporter())
	expectFindings(t, report, err)
}

// An NTA whose program differs from the student's registration is dropped by the
// preparation: the student silently loses their Nachteilsausgleich.
func TestValidateDBNtasNotApplied(t *testing.T) {
	f := seedNtaFixture(t,
		[]reg{{"IF", 100, "00000001", "IF"}, {"IF", 100, "00000002", "IF"}},
		nta("00000001", "IB", 25),
		nta("00000002", "", 25),
	)

	report, err := f.p.ValidateDBNtas(newDiscardReporter())
	expectFindings(t, report, err,
		warnAt(0, "Matrikelnummer 00000001 (Person 00000001) wird nicht angewandt: im Nachteilsausgleich steht Studiengang IB, in der Anmeldung IF"),
		warnAt(0, "Matrikelnummer 00000002 (Person 00000002) wird nicht angewandt: im Nachteilsausgleich steht Studiengang (leer)"),
	)
}

func TestValidateDBNtasImplausibleDuration(t *testing.T) {
	f := seedNtaFixture(t, nil, nta("00000001", "IF", 150), nta("00000002", "IF", 100), nta("00000003", "IF", 0))

	report, err := f.p.ValidateDBNtas(newDiscardReporter())
	expectFindings(t, report, err, warnAt(0, "00000001 (Person 00000001) hat eine Zeitverlängerung von 150%"))
	if m := report.Findings[0].StudentMtknr; m == nil || *m != "00000001" {
		t.Errorf("studentMtknr = %v, want 00000001", m)
	}
}

// An NTA without a Matrikelnummer cannot be matched to anybody.
func TestValidateDBNtasWithoutMtknr(t *testing.T) {
	f := seedNtaFixture(t, []reg{{"IF", 100, "00000001", "IF"}}, nta("", "IF", 25))

	report, err := f.p.ValidateDBNtas(newDiscardReporter())
	expectFindings(t, report, err, errAt(0, "keine Matrikelnummer"))
}

// Without prepared registrations only the NTA data itself is checked.
func TestValidateDBNtasWithoutRegistrations(t *testing.T) {
	f := newWinterVFix(t)
	f.nta(nta("00000001", "IB", 25))

	report, err := f.p.ValidateDBNtas(newDiscardReporter())
	expectFindings(t, report, err)
}

// A registration added by hand carries no student program. When it is the
// student's first registration, the preparation must still take the student's
// program from a Primuss registration -- otherwise the NTA is dropped.
func TestValidateDBNtasManualRegistrationKeepsTheNta(t *testing.T) {
	f := seedNtaFixture(t,
		[]reg{{"IF", 100, "00000001", "IF"}},
		nta("00000001", "IF", 25),
	)
	// IB sorts before IF, so the manual registration comes first.
	if err := f.pg.AddStudentReg(f.ctx, "IB", 102, "00000001"); err != nil {
		t.Fatal(err)
	}
	f.prepare()

	report, err := f.p.ValidateDBNtas(newDiscardReporter())
	expectFindings(t, report, err)

	student, err := f.pg.StudentByMtknr(f.ctx, "00000001")
	if err != nil {
		t.Fatal(err)
	}
	if student.Program != "IF" || student.Nta == nil || len(student.ZpaAncodes) != 2 {
		t.Errorf("prepared student: program %q, nta %v, ancodes %v; want IF, the NTA, [100 102]",
			student.Program, student.Nta, student.ZpaAncodes)
	}
}
