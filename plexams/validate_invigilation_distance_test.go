package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

// Database-backed tests of ValidateInvigilationsTimeDistance: the break between
// two duties of one person on one day.

func runInvigilationsTimeDistance(t *testing.T, f *invigFixture, timelag int) *model.ValidationReport {
	t.Helper()
	f.p.semesterConfig.TimelagMin = timelag
	r, err := f.p.ValidateInvigilationsTimeDistance(newDiscardReporter())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// distanceFixture: a lecturer's exams at 08:30 (R1) and 10:30 (R2) on Di 26.01.
func distanceFixture(t *testing.T) *invigFixture {
	t.Helper()
	f := newStdInvigFixture(t)
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	f.exam(100, 2001, ivAt(t, "2027-01-26 08:30"), 90, ivRoom{name: "R1", duration: 90})
	f.exam(101, 2001, ivAt(t, "2027-01-26 10:30"), 90, ivRoom{name: "R2", duration: 90})
	return f
}

func TestInvigilationsTimeDistanceSkipsWithoutInvigilations(t *testing.T) {
	f := distanceFixture(t)
	r := runInvigilationsTimeDistance(t, f, 30)
	if !r.Skipped || !r.Ok {
		t.Errorf("want a skipped, ok report, got skipped=%v ok=%v", r.Skipped, r.Ok)
	}
}

// 08:30 + 90 min ends at 10:00; the next duty at 10:30 leaves exactly 30 minutes.
func TestInvigilationsTimeDistanceExactlyAtTheLimit(t *testing.T) {
	f := distanceFixture(t)
	f.invig(1001, "R1", ivAt(t, "2027-01-26 08:30"), 90)
	f.invig(1001, "R2", ivAt(t, "2027-01-26 10:30"), 90)

	wantNoFindings(t, runInvigilationsTimeDistance(t, f, 30))
	got := onlyFindings(t, runInvigilationsTimeDistance(t, f, 31), model.ValidationLevelError, 1,
		"Prof. A", "Di 26.01.", "endet um 10:00", "beginnt um 10:30", "nur 30 Minuten (nötig sind 31)")
	if len(got) == 1 && (got[0].InvigilatorID == nil || *got[0].InvigilatorID != 1001) {
		t.Errorf("finding should name invigilator 1001, got %v", got[0].InvigilatorID)
	}
}

// One minute longer than the break allows: the stored duration counts.
func TestInvigilationsTimeDistanceOneMinuteShort(t *testing.T) {
	f := distanceFixture(t)
	f.invig(1001, "R1", ivAt(t, "2027-01-26 08:30"), 91)
	f.invig(1001, "R2", ivAt(t, "2027-01-26 10:30"), 90)

	onlyFindings(t, runInvigilationsTimeDistance(t, f, 30), model.ValidationLevelError, 1, "endet um 10:01", "nur 29 Minuten")
}

func TestInvigilationsTimeDistanceOverlap(t *testing.T) {
	f := distanceFixture(t)
	f.invig(1001, "R1", ivAt(t, "2027-01-26 08:30"), 150)
	f.invig(1001, "R2", ivAt(t, "2027-01-26 10:30"), 90)

	onlyFindings(t, runInvigilationsTimeDistance(t, f, 15), model.ValidationLevelError, 1, "überschneiden sich")
}

// Another person's duties do not interfere, and neither do duties on another day.
func TestInvigilationsTimeDistanceOtherPersonAndOtherDay(t *testing.T) {
	f := distanceFixture(t)
	f.invig(1001, "R1", ivAt(t, "2027-01-26 08:30"), 90)
	f.invig(1002, "R2", ivAt(t, "2027-01-26 10:30"), 90)
	f.exam(102, 2001, ivAt(t, "2027-01-26 14:30"), 240, ivRoom{name: "R3", duration: 240})
	f.invig(1001, "R3", ivAt(t, "2027-01-26 14:30"), 240) // ends 18:30
	f.exam(103, 2001, ivAt(t, "2027-01-27 08:30"), 90, ivRoom{name: "R1", duration: 90})
	f.invig(1001, "R1", ivAt(t, "2027-01-27 08:30"), 90)

	wantNoFindings(t, runInvigilationsTimeDistance(t, f, 30))
}

// A reserve lasts until the longest exam at its start time ends, whatever the
// stored duration says.
func TestInvigilationsTimeDistanceReserveLastsAsLongAsTheLongestExam(t *testing.T) {
	f := distanceFixture(t)
	f.exam(102, 2001, ivAt(t, "2027-01-26 08:30"), 110, ivRoom{name: "R3", duration: 110}) // ends 10:20
	f.invig(1001, "", ivAt(t, "2027-01-26 08:30"), 60)
	f.invig(1001, "R2", ivAt(t, "2027-01-26 10:30"), 90)

	wantNoFindings(t, runInvigilationsTimeDistance(t, f, 10))
	onlyFindings(t, runInvigilationsTimeDistance(t, f, 11), model.ValidationLevelError, 1,
		"die Reserveaufsicht endet um 10:20", "nur 10 Minuten", "Die erste ist eine Reserveaufsicht")
}

// A self-invigilation (stored with duration 0) lasts as long as the examiner's own
// room -- not as long as other rooms at that time.
func TestInvigilationsTimeDistanceSelfInvigilationLastsAsLongAsItsRoom(t *testing.T) {
	f := newStdInvigFixture(t)
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	s := ivAt(t, "2027-01-26 08:30")
	f.exam(100, 1001, s, 120, ivRoom{name: "R1", duration: 120}) // own exam, ends 10:30
	f.exam(101, 2001, s, 200, ivRoom{name: "R2", duration: 200}) // another exam, ends 11:50
	f.selfInvig(1001, "R1", s)
	f.exam(102, 2001, ivAt(t, "2027-01-26 10:45"), 60, ivRoom{name: "R3", duration: 60})
	f.invig(1001, "R3", ivAt(t, "2027-01-26 10:45"), 60)

	wantNoFindings(t, runInvigilationsTimeDistance(t, f, 15))
	onlyFindings(t, runInvigilationsTimeDistance(t, f, 16), model.ValidationLevelError, 1,
		"die Aufsicht in Raum R1 endet um 10:30", "nur 15 Minuten")
}

// A long first duty overlaps a third one even when the second in between ends
// early: every pair on a day counts, not only neighbours in start order.
func TestInvigilationsTimeDistanceLongFirstDutyOverlapsTheThird(t *testing.T) {
	f := newStdInvigFixture(t)
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	f.exam(100, 2001, ivAt(t, "2027-01-26 08:30"), 240, ivRoom{name: "R1", duration: 240}) // ends 12:30
	f.exam(101, 2001, ivAt(t, "2027-01-26 10:30"), 30, ivRoom{name: "R2", duration: 30})   // ends 11:00
	f.exam(102, 2001, ivAt(t, "2027-01-26 12:00"), 60, ivRoom{name: "R3", duration: 60})
	f.invig(1001, "R1", ivAt(t, "2027-01-26 08:30"), 240)
	f.invig(1001, "R2", ivAt(t, "2027-01-26 10:30"), 30)
	f.invig(1001, "R3", ivAt(t, "2027-01-26 12:00"), 60)

	onlyFindings(t, runInvigilationsTimeDistance(t, f, 15), model.ValidationLevelError, 2,
		"die Aufsicht in Raum R1 endet um 12:30, die Aufsicht in Raum R2 beginnt um 10:30",
		"die Aufsicht in Raum R1 endet um 12:30, die Aufsicht in Raum R3 beginnt um 12:00")
}

// The day after the switch to summer time: the times are wall-clock times.
func TestInvigilationsTimeDistanceAcrossDST(t *testing.T) {
	f := newInvigFixture(t, "2027-03-24", "2027-04-02")
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	f.exam(100, 2001, ivAt(t, "2027-03-29 08:30"), 90, ivRoom{name: "R1", duration: 90})
	f.exam(101, 2001, ivAt(t, "2027-03-29 10:30"), 90, ivRoom{name: "R2", duration: 90})
	f.invig(1001, "R1", ivAt(t, "2027-03-29 08:30"), 90)
	f.invig(1001, "R2", ivAt(t, "2027-03-29 10:30"), 90)
	// Fr 26.03. late and Mo 29.03. early are different days.
	f.exam(102, 2001, ivAt(t, "2027-03-26 14:30"), 600, ivRoom{name: "R3", duration: 600})
	f.invig(1001, "R3", ivAt(t, "2027-03-26 14:30"), 600)

	wantNoFindings(t, runInvigilationsTimeDistance(t, f, 30))
	onlyFindings(t, runInvigilationsTimeDistance(t, f, 31), model.ValidationLevelError, 1, "Mo 29.03.", "endet um 10:00")
}

// Without a configured break the default of 15 minutes applies.
func TestInvigilationsTimeDistanceDefaultTimelag(t *testing.T) {
	f := distanceFixture(t)
	f.invig(1001, "R1", ivAt(t, "2027-01-26 08:30"), 116) // ends 10:26
	f.invig(1001, "R2", ivAt(t, "2027-01-26 10:30"), 90)

	onlyFindings(t, runInvigilationsTimeDistance(t, f, 0), model.ValidationLevelError, 1, "nur 4 Minuten (nötig sind 15)")
}
