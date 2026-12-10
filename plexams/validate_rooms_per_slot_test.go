package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// Database-backed tests for ValidateRoomsPerSlot: every planned room must be
// available at its start time and not hold more students than it has seats.

// gridSlots is the slot grid of Mo 25.01. and Di 26.01.2027.
func roomGridSlots() []time.Time {
	slots := make([]time.Time, 0, 8)
	for _, day := range []int{25, 26} {
		for _, h := range []int{8, 10, 12, 14} {
			slots = append(slots, lt(time.January, day, h, 30))
		}
	}
	return slots
}

func TestRoomsPerSlotSkipsWithoutRooms(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	f.exam(100, tp(lt(time.January, 25, 8, 30)), 90, mtknrs(1, 3)...)
	r := run(t, f.p.ValidateRoomsPerSlot)
	if !r.Skipped {
		t.Errorf("want skipped without planned rooms, got %+v", r)
	}
}

func TestRoomsPerSlotExactlyFullRoomIsFine(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.exam(100, tp(lt(time.January, 25, 8, 30)), 90, mtknrs(1, 30)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 30)...))
	wantClean(t, run(t, f.p.ValidateRoomsPerSlot))
}

func TestRoomsPerSlotOneStudentTooMany(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.exam(100, tp(lt(time.January, 25, 8, 30)), 90, mtknrs(1, 31)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 31)...))
	r := run(t, f.p.ValidateRoomsPerSlot)
	wantCounts(t, r, 1, 0)
	wantN(t, r, 1, model.ValidationLevelError, "R1.001", "überbelegt", "31 Studierende", "30 Plätze")
}

// Two exams sharing a room at the same start count together.
func TestRoomsPerSlotSharedRoomCountsBothExams(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 10, 30)
	t.Run("fits", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.exam(100, &start, 90, mtknrs(1, 15)...)
		f.exam(101, &start, 60, mtknrs(101, 15)...)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 15)...), pr(101, "R1.001", 60, mtknrs(101, 15)...))
		wantClean(t, run(t, f.p.ValidateRoomsPerSlot))
	})
	t.Run("one too many", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.exam(100, &start, 90, mtknrs(1, 15)...)
		f.exam(101, &start, 60, mtknrs(101, 16)...)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 15)...), pr(101, "R1.001", 60, mtknrs(101, 16)...))
		r := run(t, f.p.ValidateRoomsPerSlot)
		wantCounts(t, r, 1, 0)
		wantN(t, r, 1, model.ValidationLevelError, "R1.001", "31 Studierende")
	})
}

// The same full room at two consecutive start times is two separate groups.
func TestRoomsPerSlotConsecutiveSlotsAreSeparate(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.exam(100, tp(lt(time.January, 25, 8, 30)), 90, mtknrs(1, 30)...)
	f.exam(101, tp(lt(time.January, 25, 10, 30)), 90, mtknrs(101, 30)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 30)...), pr(101, "R1.001", 90, mtknrs(101, 30)...))
	wantClean(t, run(t, f.p.ValidateRoomsPerSlot))
}

// An NTA's own room and a reserve room count their (one / zero) students.
func TestRoomsPerSlotNtaAndReserveRooms(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.room("R1.002", 1, handicapRoom)
	f.room("R1.003", 20)
	f.exam(100, tp(lt(time.January, 25, 8, 30)), 90, mtknrs(1, 31)...)
	f.nta("00000031", true, 100)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 30)...), ntaRoom(100, "R1.002", 113, "00000031"), reserve(100, "R1.003", 90))
	wantClean(t, run(t, f.p.ValidateRoomsPerSlot))
}

// Students left without a room by the generation are errors, with a note if an NTA
// needing an own room is among them.
func TestRoomsPerSlotReportsUnplacedStudents(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	start := lt(time.January, 25, 8, 30)
	f.exam(100, &start, 90, mtknrs(1, 32)...)
	f.exam(101, &start, 90, mtknrs(101, 2)...)
	f.nta("00000032", true, 100)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 30)...))
	nta := "00000032"
	if err := f.pg.ReplaceUnplacedExams(f.ctx, []*model.UnplacedExam{
		{Ancode: 100, Mtknrs: []string{"00000031", "00000032"}, NtaMtknr: &nta},
		{Ancode: 101, Mtknrs: mtknrs(101, 2)},
	}); err != nil {
		t.Fatal(err)
	}
	r := run(t, f.p.ValidateRoomsPerSlot)
	wantCounts(t, r, 2, 0)
	got := wantN(t, r, 1, model.ValidationLevelError, "Modul 100", "2 Studierende haben beim Generieren keinen Raum", "NTA")
	if len(got) == 1 && (got[0].Starttime == nil || !got[0].Starttime.Equal(start)) {
		t.Errorf("finding starttime = %v, want %v", got[0].Starttime, start)
	}
	wantN(t, r, 1, model.ValidationLevelError, "Modul 101", "2 Studierende")
	if n := len(matching(r, model.ValidationLevelError, "Modul 101", "NTA")); n != 0 {
		t.Errorf("exam 101 has no NTA among the unplaced, but the finding mentions one")
	}
}

// A room that needs a building-management request is only available at the start
// times it was (actively) requested for.
func TestRoomsPerSlotRequestRoomAvailability(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 10, 30)
	setup := func(t *testing.T) *roomFixture {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R0.101", 80, viaManagement)
		f.exam(100, &start, 90, mtknrs(1, 60)...)
		f.plan(pr(100, "R0.101", 90, mtknrs(1, 60)...))
		return f
	}
	t.Run("not requested", func(t *testing.T) {
		f := setup(t)
		r := run(t, f.p.ValidateRoomsPerSlot)
		wantCounts(t, r, 1, 0)
		wantN(t, r, 1, model.ValidationLevelError, "R0.101", "steht zu dieser Zeit aber nicht zur Verfügung")
	})
	t.Run("requested for this start", func(t *testing.T) {
		f := setup(t)
		f.request("R0.101", start, start.Add(-15*time.Minute), start.Add(105*time.Minute), true, true)
		wantClean(t, run(t, f.p.ValidateRoomsPerSlot))
	})
	t.Run("requested for another start only", func(t *testing.T) {
		f := setup(t)
		other := lt(time.January, 25, 8, 30)
		f.request("R0.101", other, other.Add(-15*time.Minute), other.Add(105*time.Minute), true, true)
		wantN(t, run(t, f.p.ValidateRoomsPerSlot), 1, model.ValidationLevelError, "R0.101", "nicht zur Verfügung")
	})
	t.Run("inactive request", func(t *testing.T) {
		f := setup(t)
		f.request("R0.101", start, start.Add(-15*time.Minute), start.Add(105*time.Minute), true, false)
		wantN(t, run(t, f.p.ValidateRoomsPerSlot), 1, model.ValidationLevelError, "R0.101", "nicht zur Verfügung")
	})
}

// Blocked and deactivated rooms are not available.
func TestRoomsPerSlotBlockedAndDeactivatedRooms(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 12, 30)
	t.Run("blocked at this start", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.exam(100, &start, 90, mtknrs(1, 10)...)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...))
		f.block("R1.001", start)
		wantN(t, run(t, f.p.ValidateRoomsPerSlot), 1, model.ValidationLevelError, "R1.001", "nicht zur Verfügung")
	})
	t.Run("blocked at the next start only", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.exam(100, &start, 90, mtknrs(1, 10)...)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...))
		f.block("R1.001", start.Add(2*time.Hour))
		wantClean(t, run(t, f.p.ValidateRoomsPerSlot))
	})
	t.Run("deactivated", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30, func(r *model.Room) { r.Deactivated = true })
		f.exam(100, &start, 90, mtknrs(1, 10)...)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...))
		wantN(t, run(t, f.p.ValidateRoomsPerSlot), 1, model.ValidationLevelError, "R1.001", "nicht zur Verfügung")
	})
}

// A T-building room booked in Anny is available at a start time only if our booking
// covers the whole slot block (08:30-10:30), boundaries inclusive.
func TestRoomsPerSlotAnnyBookingCoversSlotBlock(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	cases := []struct {
		name        string
		from, until time.Time
		ok          bool
	}{
		{"exactly the block", start, start.Add(2 * time.Hour), true},
		{"with buffers", start.Add(-15 * time.Minute), start.Add(135 * time.Minute), true},
		{"starts one minute late", start.Add(time.Minute), start.Add(2 * time.Hour), false},
		{"ends one minute early", start, start.Add(119 * time.Minute), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newRoomFixture(t, roomGridSlots()...)
			f.room("T3.014", 30, viaAnny, exahmRoom)
			f.exam(100, &start, 90, mtknrs(1, 20)...)
			f.plan(pr(100, "T3.014", 90, mtknrs(1, 20)...))
			f.bookings(booking("T3.014", c.from, c.until))
			r := run(t, f.p.ValidateRoomsPerSlot)
			if c.ok {
				wantClean(t, r)
			} else {
				wantN(t, r, 1, model.ValidationLevelError, "T3.014", "nicht zur Verfügung")
			}
		})
	}
	t.Run("booked by another faculty", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("T3.014", 30, viaAnny, exahmRoom)
		f.exam(100, &start, 90, mtknrs(1, 20)...)
		f.plan(pr(100, "T3.014", 90, mtknrs(1, 20)...))
		b := booking("T3.014", start.Add(-15*time.Minute), start.Add(135*time.Minute))
		b.PersonalizationName = "Andere Fakultät"
		f.bookings(b)
		wantN(t, run(t, f.p.ValidateRoomsPerSlot), 1, model.ValidationLevelError, "T3.014", "nicht zur Verfügung")
	})
	t.Run("canceled booking", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("T3.014", 30, viaAnny, exahmRoom)
		f.exam(100, &start, 90, mtknrs(1, 20)...)
		f.plan(pr(100, "T3.014", 90, mtknrs(1, 20)...))
		b := booking("T3.014", start.Add(-15*time.Minute), start.Add(135*time.Minute))
		b.Status = "canceled"
		f.bookings(b)
		wantN(t, run(t, f.p.ValidateRoomsPerSlot), 1, model.ValidationLevelError, "T3.014", "nicht zur Verfügung")
	})
}

// An exam at a start time that is not on the slot grid (e.g. 11:00) has no rooms
// available at all, so every room planned for it is reported.
//
// CURRENT BEHAVIOUR, questionable: the message says the room is "not available
// (not requested or booked, blocked or deactivated)", although the real cause is
// that the exam's start time is not a slot of the semester. An ordinary room that
// is free all day is reported the same way.
func TestRoomsPerSlotOffGridExam(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	offGrid := lt(time.January, 25, 11, 0)
	f.exam(100, &offGrid, 90, mtknrs(1, 10)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...))
	r := run(t, f.p.ValidateRoomsPerSlot)
	wantCounts(t, r, 1, 0)
	wantN(t, r, 1, model.ValidationLevelError, "R1.001", "Mo 25.01. 11:00", "nicht zur Verfügung")
}

// A plan across the switch to summer time (Sun 28.03.2027): slots, requests and
// planned rooms on both sides must still match by wall-clock time.
func TestRoomsPerSlotAcrossDSTSwitch(t *testing.T) {
	useBerlin(t)
	before := lt(time.March, 26, 8, 30) // Fr, CET
	after := lt(time.March, 29, 8, 30)  // Mo, CEST
	f := newRoomFixture(t, before, before.Add(2*time.Hour), after, after.Add(2*time.Hour))
	f.room("R0.101", 80, viaManagement)
	f.room("R1.001", 30)
	f.exam(100, &before, 90, mtknrs(1, 60)...)
	f.exam(101, &after, 90, mtknrs(101, 60)...)
	f.exam(102, tp(after.Add(2*time.Hour)), 90, mtknrs(201, 30)...)
	for _, s := range []time.Time{before, after} {
		f.request("R0.101", s, s.Add(-15*time.Minute), s.Add(105*time.Minute), true, true)
	}
	f.plan(pr(100, "R0.101", 90, mtknrs(1, 60)...), pr(101, "R0.101", 90, mtknrs(101, 60)...), pr(102, "R1.001", 90, mtknrs(201, 30)...))
	wantClean(t, run(t, f.p.ValidateRoomsPerSlot))
}

// A room request whose start time is not on the slot grid (an exam moved to an
// off-grid time, or a grid changed after the request was made) must not break
// the validation of every other room.
func TestRoomsPerSlotOffGridRoomRequestDoesNotBreakValidation(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R0.101", 80, viaManagement)
	f.room("R1.001", 30)
	start := lt(time.January, 25, 10, 30)
	f.exam(100, &start, 90, mtknrs(1, 20)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 20)...))
	offGrid := lt(time.January, 25, 11, 0)
	f.request("R0.101", offGrid, offGrid.Add(-15*time.Minute), offGrid.Add(105*time.Minute), true, true)
	wantClean(t, run(t, f.p.ValidateRoomsPerSlot))
}
