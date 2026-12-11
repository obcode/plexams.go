package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// Database-backed tests for ValidateRoomsNeedRequest: a planned room that must be
// requested (building management) or booked (Anny) needs an active request or one of
// our bookings covering the time it is used.

// needRequestFixture plans exam 100 (90 min, 40 students) at start in room.
func needRequestFixture(t *testing.T, start time.Time, room string, mods ...func(*model.Room)) *roomFixture {
	t.Helper()
	f := newRoomFixture(t, roomGridSlots()...)
	f.room(room, 80, mods...)
	f.exam(100, &start, 90, mtknrs(1, 40)...)
	f.plan(pr(100, room, 90, mtknrs(1, 40)...))
	return f
}

func TestRoomsNeedRequestSkipsWithoutRooms(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	if r := run(t, f.p.ValidateRoomsNeedRequest); !r.Skipped {
		t.Errorf("want skipped without planned rooms")
	}
}

func TestRoomsNeedRequestOrdinaryRoomNeedsNothing(t *testing.T) {
	useBerlin(t)
	f := needRequestFixture(t, lt(time.January, 25, 8, 30), "R1.001")
	wantClean(t, run(t, f.p.ValidateRoomsNeedRequest))
}

func TestRoomsNeedRequestManagementRoom(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 10, 30)
	end := start.Add(90 * time.Minute)
	t.Run("approved request with buffers", func(t *testing.T) {
		f := needRequestFixture(t, start, "R0.101", viaManagement)
		f.request("R0.101", start, start.Add(-15*time.Minute), end.Add(15*time.Minute), true, true)
		wantClean(t, run(t, f.p.ValidateRoomsNeedRequest))
	})
	t.Run("request not yet approved", func(t *testing.T) {
		f := needRequestFixture(t, start, "R0.101", viaManagement)
		f.request("R0.101", start, start.Add(-15*time.Minute), end.Add(15*time.Minute), false, true)
		r := run(t, f.p.ValidateRoomsNeedRequest)
		wantCounts(t, r, 0, 1)
		wantN(t, r, 1, model.ValidationLevelWarning, "R0.101", "noch nicht genehmigt")
	})
	t.Run("no request", func(t *testing.T) {
		f := needRequestFixture(t, start, "R0.101", viaManagement)
		r := run(t, f.p.ValidateRoomsNeedRequest)
		wantCounts(t, r, 1, 0)
		wantN(t, r, 1, model.ValidationLevelError, "R0.101", "Mo 25.01. 10:30", "bis 12:00", "muss angefragt werden")
	})
	t.Run("inactive request", func(t *testing.T) {
		f := needRequestFixture(t, start, "R0.101", viaManagement)
		f.request("R0.101", start, start.Add(-15*time.Minute), end.Add(15*time.Minute), true, false)
		wantCounts(t, run(t, f.p.ValidateRoomsNeedRequest), 1, 0)
	})
	t.Run("request for another room", func(t *testing.T) {
		f := needRequestFixture(t, start, "R0.101", viaManagement)
		f.room("R0.102", 80, viaManagement)
		f.request("R0.102", start, start.Add(-15*time.Minute), end.Add(15*time.Minute), true, true)
		wantCounts(t, run(t, f.p.ValidateRoomsNeedRequest), 1, 0)
	})
	t.Run("request ends one minute before the exam", func(t *testing.T) {
		f := needRequestFixture(t, start, "R0.101", viaManagement)
		f.request("R0.101", start, start.Add(-15*time.Minute), end.Add(-time.Minute), true, true)
		wantCounts(t, run(t, f.p.ValidateRoomsNeedRequest), 1, 0)
	})
	t.Run("request for the previous slot only", func(t *testing.T) {
		f := needRequestFixture(t, start, "R0.101", viaManagement)
		prev := start.Add(-2 * time.Hour)
		f.request("R0.101", prev, prev.Add(-15*time.Minute), prev.Add(105*time.Minute), true, true)
		wantCounts(t, run(t, f.p.ValidateRoomsNeedRequest), 1, 0)
	})
}

// The validator only demands that a request covers the exam itself, strictly
// (from < start, until > end).
//
// CURRENT BEHAVIOUR, questionable: room requests are generated with the 15-minute
// Vorlauf/Nachlauf (roomRequestBuffer, or the exam's larger preExamMinutes /
// postExamMinutes), and Anny bookings are checked with these buffers when exams are
// placed (exahmWindowCovered). This validator accepts a request that starts one
// minute before and ends one minute after the exam, and rejects one that covers the
// exam exactly -- neither matches the buffer rule.
func TestRoomsNeedRequestIgnoresSetupBuffers(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 10, 30)
	end := start.Add(90 * time.Minute)
	t.Run("one minute on each side is accepted", func(t *testing.T) {
		f := needRequestFixture(t, start, "R0.101", viaManagement)
		f.request("R0.101", start, start.Add(-time.Minute), end.Add(time.Minute), true, true)
		wantClean(t, run(t, f.p.ValidateRoomsNeedRequest))
	})
	t.Run("exactly the exam is rejected", func(t *testing.T) {
		f := needRequestFixture(t, start, "R0.101", viaManagement)
		f.request("R0.101", start, start, end, true, true)
		wantCounts(t, run(t, f.p.ValidateRoomsNeedRequest), 1, 0)
	})
	t.Run("a larger Vorlauf of the exam is not checked", func(t *testing.T) {
		f := needRequestFixture(t, start, "R0.101", viaManagement)
		f.constraints(100, &model.Constraints{RoomConstraints: &model.RoomConstraints{PreExamMinutes: intPtr(60)}})
		f.request("R0.101", start, start.Add(-15*time.Minute), end.Add(15*time.Minute), true, true)
		wantClean(t, run(t, f.p.ValidateRoomsNeedRequest))
	})
}

// An NTA's room is used for the extended time; a request covering only the base
// exam plus the Nachlauf does not cover a long extension.
func TestRoomsNeedRequestNtaRoomUsesExtendedDuration(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 10, 30)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R0.101", 80, viaManagement)
	f.room("R0.102", 10, viaManagement)
	f.exam(100, &start, 90, mtknrs(1, 41)...)
	f.nta("00000041", true, 100)
	f.plan(pr(100, "R0.101", 90, mtknrs(1, 40)...), ntaRoom(100, "R0.102", 113, "00000041"))
	for _, room := range []string{"R0.101", "R0.102"} {
		f.request(room, start, start.Add(-15*time.Minute), start.Add(105*time.Minute), true, true)
	}
	r := run(t, f.p.ValidateRoomsNeedRequest)
	wantCounts(t, r, 1, 0)
	wantN(t, r, 1, model.ValidationLevelError, "R0.102", "bis 12:23")
}

// T-building rooms are covered by our accepted Anny bookings.
func TestRoomsNeedRequestAnnyRoom(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	end := start.Add(90 * time.Minute)
	cases := []struct {
		name     string
		bookings []*model.AnnyBooking
		errs     int
	}{
		{"covering booking", []*model.AnnyBooking{booking("T3.014", start.Add(-15*time.Minute), end.Add(15*time.Minute))}, 0},
		{"two touching bookings", []*model.AnnyBooking{
			booking("T3.014", start.Add(-15*time.Minute), start.Add(30*time.Minute)),
			booking("T3.014", start.Add(30*time.Minute), end.Add(15*time.Minute)),
		}, 0},
		{"booking ends one minute early", []*model.AnnyBooking{booking("T3.014", start.Add(-15*time.Minute), end.Add(-time.Minute))}, 1},
		{"booking of another room", []*model.AnnyBooking{booking("T3.015", start.Add(-15*time.Minute), end.Add(15*time.Minute))}, 1},
		{"no booking", nil, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := needRequestFixture(t, start, "T3.014", viaAnny, exahmRoom)
			f.room("T3.015", 30, viaAnny, exahmRoom)
			if c.bookings != nil {
				f.bookings(c.bookings...)
			}
			wantCounts(t, run(t, f.p.ValidateRoomsNeedRequest), c.errs, 0)
		})
	}
	t.Run("booking of another faculty", func(t *testing.T) {
		f := needRequestFixture(t, start, "T3.014", viaAnny, exahmRoom)
		b := booking("T3.014", start.Add(-15*time.Minute), end.Add(15*time.Minute))
		b.PersonalizationName = "Andere Fakultät"
		f.bookings(b)
		wantCounts(t, run(t, f.p.ValidateRoomsNeedRequest), 1, 0)
	})
	t.Run("canceled booking", func(t *testing.T) {
		f := needRequestFixture(t, start, "T3.014", viaAnny, exahmRoom)
		b := booking("T3.014", start.Add(-15*time.Minute), end.Add(15*time.Minute))
		b.Status = "canceled"
		f.bookings(b)
		wantCounts(t, run(t, f.p.ValidateRoomsNeedRequest), 1, 0)
	})
}

// Requests and exams on both sides of the switch to summer time.
func TestRoomsNeedRequestAcrossDSTSwitch(t *testing.T) {
	useBerlin(t)
	before := lt(time.March, 26, 10, 30)
	after := lt(time.March, 29, 10, 30)
	f := newRoomFixture(t, before, after)
	f.room("R0.101", 80, viaManagement)
	f.exam(100, &before, 90, mtknrs(1, 40)...)
	f.exam(101, &after, 90, mtknrs(101, 40)...)
	f.plan(pr(100, "R0.101", 90, mtknrs(1, 40)...), pr(101, "R0.101", 90, mtknrs(101, 40)...))
	for _, s := range []time.Time{before, after} {
		f.request("R0.101", s, s.Add(-15*time.Minute), s.Add(105*time.Minute), true, true)
	}
	wantClean(t, run(t, f.p.ValidateRoomsNeedRequest))
}

// Rooms of an EXaHM/SEB exam need Vorlauf + exam + Nachlauf booked in Anny; a room with
// NTA students needs their extended time plus ntaNachlaufSlack -- only that room, not
// every room of the exam.
func TestRoomsNeedRequestExahmWindowPerRoom(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 10, 30)
	seb := &model.Constraints{RoomConstraints: &model.RoomConstraints{Seb: true}}
	setup := func(t *testing.T, rooms ...*model.PlannedRoom) *roomFixture {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("T3.014", 40, viaAnny, exahmRoom)
		f.room("T3.015", 10, viaAnny, exahmRoom)
		f.exam(100, &start, 90, mtknrs(1, 41)...)
		f.nta("00000041", true, 100)
		f.constraints(100, seb)
		f.plan(rooms...)
		return f
	}
	mainRoom := pr(100, "T3.014", 90, mtknrs(1, 40)...)
	vorlauf := start.Add(-30 * time.Minute)
	nachlauf := start.Add(120 * time.Minute) // 90 min + 30 Nachlauf = 12:30

	t.Run("without NTA, Vorlauf + exam + Nachlauf booked", func(t *testing.T) {
		f := setup(t, pr(100, "T3.014", 90, mtknrs(1, 40)...))
		f.bookings(booking("T3.014", vorlauf, nachlauf))
		wantClean(t, run(t, f.p.ValidateRoomsNeedRequest))
	})
	t.Run("Vorlauf not booked", func(t *testing.T) {
		f := setup(t, pr(100, "T3.014", 90, mtknrs(1, 40)...))
		f.bookings(booking("T3.014", start, nachlauf))
		r := run(t, f.p.ValidateRoomsNeedRequest)
		wantCounts(t, r, 1, 0)
		wantN(t, r, 1, model.ValidationLevelError, "T3.014", "von 10:00 bis 12:30")
	})
	t.Run("NTA room booked like the exam only", func(t *testing.T) {
		f := setup(t, mainRoom, ntaRoom(100, "T3.015", 135, "00000041"))
		f.bookings(booking("T3.014", vorlauf, nachlauf), booking("T3.015", vorlauf, nachlauf))
		r := run(t, f.p.ValidateRoomsNeedRequest)
		wantCounts(t, r, 1, 0)
		wantN(t, r, 1, model.ValidationLevelError, "T3.015", "Nachteilsausgleich", "135 Minuten", "von 10:00 bis 12:50")
	})
	t.Run("NTA room booked long enough", func(t *testing.T) {
		f := setup(t, mainRoom, ntaRoom(100, "T3.015", 135, "00000041"))
		f.bookings(booking("T3.014", vorlauf, nachlauf), booking("T3.015", vorlauf, start.Add(140*time.Minute)))
		wantClean(t, run(t, f.p.ValidateRoomsNeedRequest))
	})
	t.Run("NTA room booked 4 minutes after the extended end", func(t *testing.T) {
		f := setup(t, mainRoom, ntaRoom(100, "T3.015", 135, "00000041"))
		f.bookings(booking("T3.014", vorlauf, nachlauf), booking("T3.015", vorlauf, start.Add(139*time.Minute)))
		wantCounts(t, run(t, f.p.ValidateRoomsNeedRequest), 1, 0)
	})
	t.Run("NTA in the main room", func(t *testing.T) {
		f := setup(t, pr(100, "T3.014", 135, mtknrs(1, 41)...))
		f.bookings(booking("T3.014", vorlauf, nachlauf))
		r := run(t, f.p.ValidateRoomsNeedRequest)
		wantCounts(t, r, 1, 0)
		wantN(t, r, 1, model.ValidationLevelError, "T3.014", "bis 12:50")
	})
	t.Run("short NTA fits into the Nachlauf", func(t *testing.T) {
		f := setup(t, mainRoom, ntaRoom(100, "T3.015", 113, "00000041"))
		f.bookings(booking("T3.014", vorlauf, nachlauf), booking("T3.015", vorlauf, nachlauf))
		wantClean(t, run(t, f.p.ValidateRoomsNeedRequest))
	})
}
