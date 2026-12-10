package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

// Database-backed tests of ValidateInvigilationDups (two invigilations stored for
// one room or reserve at one time) and ValidateInvigilatorSlots (every room and
// every reserve has exactly one invigilator).

func runInvigilationDups(t *testing.T, f *invigFixture) *model.ValidationReport {
	t.Helper()
	r, err := f.p.ValidateInvigilationDups(newDiscardReporter())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func runInvigilatorSlots(t *testing.T, f *invigFixture) *model.ValidationReport {
	t.Helper()
	r, err := f.p.ValidateInvigilatorSlots(newDiscardReporter())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// slotsFixture: one lecturer's exam in R1 and R2 on Di 26.01. 10:30, two
// invigilators.
func slotsFixture(t *testing.T) *invigFixture {
	t.Helper()
	f := newStdInvigFixture(t)
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	f.teacher(1003, "Prof. C")
	f.exam(100, 2001, ivAt(t, "2027-01-26 10:30"), 90,
		ivRoom{name: "R1", duration: 90}, ivRoom{name: "R2", duration: 90})
	return f
}

func TestInvigilationDupsAndSlotsSkipWithoutInvigilations(t *testing.T) {
	f := slotsFixture(t)
	for name, r := range map[string]*model.ValidationReport{
		"dups":  runInvigilationDups(t, f),
		"slots": runInvigilatorSlots(t, f),
	} {
		if !r.Skipped || !r.Ok {
			t.Errorf("%s: want a skipped, ok report, got skipped=%v ok=%v", name, r.Skipped, r.Ok)
		}
	}
}

func TestInvigilationDupsAndSlotsCleanPlan(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "R1", s, 90)
	f.invig(1002, "R2", s, 90)
	f.invig(1003, "", s, 90)
	// the same room the next day and the next start time is another position
	next := ivAt(t, "2027-01-27 10:30")
	f.exam(101, 2001, next, 90, ivRoom{name: "R1", duration: 90})
	f.invig(1001, "R1", next, 90)
	f.invig(1002, "", next, 90)
	later := ivAt(t, "2027-01-27 12:30")
	f.exam(102, 2001, later, 60, ivRoom{name: "R1", duration: 60})
	f.invig(1003, "R1", later, 60)
	f.invig(1001, "", later, 60)

	wantNoFindings(t, runInvigilationDups(t, f))
	wantNoFindings(t, runInvigilatorSlots(t, f))
}

func TestInvigilationDupsTwoInOneRoom(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "R1", s, 90)
	f.invig(1002, "R1", s, 90)
	f.invig(1003, "R2", s, 90)

	got := onlyFindings(t, runInvigilationDups(t, f), model.ValidationLevelError, 1, "Raum R1", "Prof. A und Prof. B")
	if len(got) == 1 && (got[0].Room == nil || *got[0].Room != "R1") {
		t.Errorf("finding should name room R1, got %v", got[0].Room)
	}
}

func TestInvigilationDupsTwoReserves(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "", s, 90)
	f.invig(1002, "", s, 90)

	onlyFindings(t, runInvigilationDups(t, f), model.ValidationLevelError, 1, "die Reserveaufsicht", "Prof. A und Prof. B")
}

// The same person stored twice for one room is a duplicate too.
func TestInvigilationDupsSamePersonTwice(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "R1", s, 90)
	f.invig(1001, "R1", s, 90)

	onlyFindings(t, runInvigilationDups(t, f), model.ValidationLevelError, 1, "Prof. A und Prof. A")
}

// A generated invigilation in the room of a self-invigilation duplicates it.
func TestInvigilationDupsSelfAndOtherInOneRoom(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-26 10:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.selfInvig(1001, "R1", s)
	f.invig(1002, "R1", s, 90)

	onlyFindings(t, runInvigilationDups(t, f), model.ValidationLevelError, 1, "Raum R1")
	wantFindings(t, runInvigilatorSlots(t, f), model.ValidationLevelError, 1, "mehrere Aufsichten", "R1") // plus the missing reserve
}

// A room with an invigilator and a reserve at one time are not duplicates, even
// when the same person is in both (that is ValidateInvigilatorRequirements' job).
func TestInvigilationDupsRoomAndReserveAreDifferent(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "R1", s, 90)
	f.invig(1001, "", s, 90)

	wantNoFindings(t, runInvigilationDups(t, f))
}

func TestInvigilatorSlotsRoomWithoutInvigilator(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "R1", s, 90)
	f.invig(1003, "", s, 90)

	got := onlyFindings(t, runInvigilatorSlots(t, f), model.ValidationLevelWarning, 1,
		"Di 26.01.", "1 Aufsichten noch offen", "1 Räume ohne Aufsicht und 0 Startzeiten ohne Reserveaufsicht")
	if len(got) == 1 && (got[0].Starttime == nil || got[0].Starttime.Format("2006-01-02") != "2027-01-26") {
		t.Errorf("finding should point at the day, got %v", got[0].Starttime)
	}
}

func TestInvigilatorSlotsWithoutReserve(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "R1", s, 90)
	f.invig(1002, "R2", s, 90)

	onlyFindings(t, runInvigilatorSlots(t, f), model.ValidationLevelWarning, 1,
		"0 Räume ohne Aufsicht und 1 Startzeiten ohne Reserveaufsicht")
}

// Open positions are summed up per day; the maximum at one time is reported too.
// A day without any invigilation still counts.
func TestInvigilatorSlotsOpenPositionsPerDay(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "R1", s, 90) // R2 and the reserve open
	f.exam(101, 2001, ivAt(t, "2027-01-26 14:30"), 60, ivRoom{name: "R3", duration: 60})
	f.invig(1002, "", ivAt(t, "2027-01-26 14:30"), 60) // R3 open
	f.exam(102, 2001, ivAt(t, "2027-01-28 08:30"), 60, ivRoom{name: "R1", duration: 60})

	r := runInvigilatorSlots(t, f)
	onlyFindings(t, r, model.ValidationLevelWarning, 2,
		"Am Di 26.01. sind 3 Aufsichten noch offen: 2 Räume ohne Aufsicht und 1 Startzeiten ohne Reserveaufsicht (zur selben Zeit fehlen höchstens 2)",
		"Am Do 28.01. sind 2 Aufsichten noch offen: 1 Räume ohne Aufsicht und 1 Startzeiten ohne Reserveaufsicht (zur selben Zeit fehlen höchstens 2)")
}

func TestInvigilatorSlotsTwoInvigilatorsInOneRoom(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "R1", s, 90)
	f.invig(1002, "R1", s, 90)
	f.invig(1003, "R2", s, 90)
	f.invig(1003, "", s, 90)

	onlyFindings(t, runInvigilatorSlots(t, f), model.ValidationLevelError, 1, "Raum R1", "Prof. A, Prof. B")
}

func TestInvigilatorSlotsReserveDoubled(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "R1", s, 90)
	f.invig(1002, "R2", s, 90)
	f.invig(1003, "", s, 90)
	f.invig(1001, "", s, 90)

	onlyFindings(t, runInvigilatorSlots(t, f), model.ValidationLevelError, 1, "mehrere Reserveaufsichten", "Prof. C")
}

// A self-invigilation is the invigilator of its room.
func TestInvigilatorSlotsSelfInvigilationCovers(t *testing.T) {
	f := newStdInvigFixture(t)
	f.teacher(1001, "Prof. A")
	f.teacher(1002, "Prof. B")
	s := ivAt(t, "2027-01-26 10:30")
	f.exam(100, 1001, s, 90, ivRoom{name: "R1", duration: 90})
	f.selfInvig(1001, "R1", s)
	f.invig(1002, "", s, 90)

	wantNoFindings(t, runInvigilatorSlots(t, f))
}

// Two exams sharing one room at one time: one position, one invigilator.
func TestInvigilatorSlotsSharedRoomIsOnePosition(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.exam(101, 2001, s, 60, ivRoom{name: "R1", duration: 60})
	f.invig(1001, "R1", s, 90)
	f.invig(1002, "R2", s, 90)
	f.invig(1003, "", s, 90)

	wantNoFindings(t, runInvigilatorSlots(t, f))
}

// Slots after the switch to summer time are checked like any other.
func TestInvigilatorSlotsAcrossDST(t *testing.T) {
	f := newInvigFixture(t, "2027-03-24", "2027-04-02")
	f.examer(2001, "Lehrbeauftragte X")
	f.teacher(1001, "Prof. A")
	before := ivAt(t, "2027-03-26 08:30")
	after := ivAt(t, "2027-03-29 08:30")
	f.exam(100, 2001, before, 90, ivRoom{name: "R1", duration: 90})
	f.exam(101, 2001, after, 90, ivRoom{name: "R1", duration: 90})
	f.invig(1001, "R1", before, 90)
	f.invig(1001, "", before, 90)
	f.invig(1001, "", after, 90)

	onlyFindings(t, runInvigilatorSlots(t, f), model.ValidationLevelWarning, 1, "Am Mo 29.03.", "1 Räume ohne Aufsicht")
}

// CURRENT BEHAVIOUR, questionable: only rooms at the configured start times are
// checked. A room at a start time off the grid (e.g. an exam fixed at 11:00) is
// never reported without an invigilator -- the generator creates no position for
// it either (buildInvigilationProblem iterates the grid as well).
func TestInvigilatorSlotsIgnoresOffGridRooms(t *testing.T) {
	f := slotsFixture(t)
	s := ivAt(t, "2027-01-26 10:30")
	f.invig(1001, "R1", s, 90)
	f.invig(1002, "R2", s, 90)
	f.invig(1003, "", s, 90)
	f.exam(101, 2001, ivAt(t, "2027-01-27 11:00"), 90, ivRoom{name: "R3", duration: 90})

	wantNoFindings(t, runInvigilatorSlots(t, f))
}
