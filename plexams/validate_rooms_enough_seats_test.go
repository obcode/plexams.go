package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// Database-backed tests for ValidateRoomsEnoughSeats: every exam's normal rooms keep
// a reserve of max(2, ceil(5%)) free seats, also when rooms are shared.

func TestRoomsEnoughSeatsSkipsWithoutRooms(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	if r := run(t, f.p.ValidateRoomsEnoughSeats); !r.Skipped {
		t.Errorf("want skipped without planned rooms")
	}
}

func TestRoomsEnoughSeatsBufferBoundary(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	cases := []struct {
		name            string
		students, seats int
		warn            bool
	}{
		{"40 students, exactly 2 free", 40, 42, false},
		{"40 students, 1 free", 40, 41, true},
		{"100 students, exactly 5 free", 100, 105, false},
		{"100 students, 4 free", 100, 104, true},
		{"101 students, 6 free (ceil 5.05)", 101, 107, false},
		{"101 students, 5 free", 101, 106, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newRoomFixture(t, roomGridSlots()...)
			f.room("R0.101", c.seats)
			f.exam(100, &start, 90, mtknrs(1, c.students)...)
			f.plan(pr(100, "R0.101", 90, mtknrs(1, c.students)...))
			r := run(t, f.p.ValidateRoomsEnoughSeats)
			if c.warn {
				wantCounts(t, r, 0, 1)
				wantN(t, r, 1, model.ValidationLevelWarning, "Modul 100", "Mo 25.01. 08:30", "knapp belegt")
			} else {
				wantClean(t, r)
			}
		})
	}
}

// Students spread over several rooms: the free seats of all rooms count.
func TestRoomsEnoughSeatsSeveralRooms(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.room("R1.002", 30)
	f.exam(100, &start, 90, mtknrs(1, 57)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 30)...), pr(100, "R1.002", 90, mtknrs(31, 27)...)) // 3 free = ceil(5% of 57)
	wantClean(t, run(t, f.p.ValidateRoomsEnoughSeats))
}

// A reserve room counts as free seats; an NTA's own room is ignored.
func TestRoomsEnoughSeatsReserveAndNtaRooms(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	t.Run("full room plus reserve room", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.room("R1.002", 10)
		f.exam(100, &start, 90, mtknrs(1, 30)...)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 30)...), reserve(100, "R1.002", 90))
		wantClean(t, run(t, f.p.ValidateRoomsEnoughSeats))
	})
	t.Run("the NTA's own room does not add free seats", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.001", 30)
		f.room("R1.009", 20, handicapRoom)
		f.exam(100, &start, 90, mtknrs(1, 31)...)
		f.nta("00000031", true, 100)
		f.plan(pr(100, "R1.001", 90, mtknrs(1, 30)...), ntaRoom(100, "R1.009", 113, "00000031"))
		wantCounts(t, run(t, f.p.ValidateRoomsEnoughSeats), 0, 1)
	})
	t.Run("only an NTA room: nothing to check", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.009", 1, handicapRoom)
		f.exam(100, &start, 90, "00000001")
		f.nta("00000001", true, 100)
		f.plan(ntaRoom(100, "R1.009", 113, "00000001"))
		wantClean(t, run(t, f.p.ValidateRoomsEnoughSeats))
	})
}

// Exams planned by another faculty are not ours to check.
func TestRoomsEnoughSeatsIgnoresExamsNotPlannedByMe(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 8, 30)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.exam(100, &start, 90, mtknrs(1, 30)...)
	f.constraints(100, &model.Constraints{NotPlannedByMe: true})
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 30)...))
	wantClean(t, run(t, f.p.ValidateRoomsEnoughSeats))
}

// A room shared by two exams must hold both exams' reserves.
func TestRoomsEnoughSeatsSharedRoom(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 10, 30)
	cases := []struct {
		name  string
		seats int
		warn  bool
	}{
		{"both reserves fit", 44, false},
		{"only one reserve fits", 43, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newRoomFixture(t, roomGridSlots()...)
			f.room("R0.101", c.seats)
			f.exam(100, &start, 90, mtknrs(1, 20)...)
			f.exam(101, &start, 60, mtknrs(101, 20)...)
			f.plan(pr(100, "R0.101", 90, mtknrs(1, 20)...), pr(101, "R0.101", 60, mtknrs(101, 20)...))
			r := run(t, f.p.ValidateRoomsEnoughSeats)
			if !c.warn {
				wantClean(t, r)
				return
			}
			wantCounts(t, r, 0, 1)
			got := wantN(t, r, 1, model.ValidationLevelWarning, "R0.101", "von 2 Prüfungen geteilt", "3 freie Plätze", "zusammen 4")
			if len(got) == 1 && (len(got[0].RelatedAncodes) != 2 || got[0].RelatedAncodes[0] != 100 || got[0].RelatedAncodes[1] != 101) {
				t.Errorf("RelatedAncodes = %v, want [100 101]", got[0].RelatedAncodes)
			}
		})
	}
	t.Run("same room at consecutive starts is not shared", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R0.101", 22)
		f.exam(100, &start, 90, mtknrs(1, 20)...)
		f.exam(101, tp(start.Add(2*time.Hour)), 90, mtknrs(101, 20)...)
		f.plan(pr(100, "R0.101", 90, mtknrs(1, 20)...), pr(101, "R0.101", 90, mtknrs(101, 20)...))
		wantClean(t, run(t, f.p.ValidateRoomsEnoughSeats))
	})
	t.Run("shared handicap room is not checked", func(t *testing.T) {
		f := newRoomFixture(t, roomGridSlots()...)
		f.room("R1.009", 4, handicapRoom)
		f.exam(100, &start, 90, mtknrs(1, 2)...)
		f.exam(101, &start, 90, mtknrs(101, 2)...)
		f.plan(pr(100, "R1.009", 90, mtknrs(1, 2)...), pr(101, "R1.009", 90, mtknrs(101, 2)...))
		// each exam alone: 4 seats - 2 students = 2 free = its buffer
		wantClean(t, run(t, f.p.ValidateRoomsEnoughSeats))
	})
}
