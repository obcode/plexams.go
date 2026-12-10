package plexams

import (
	"testing"
	"time"

	"github.com/obcode/plexams.go/graph/model"
)

// Database-backed tests for ValidateRoomsBlocked: a room blocked at a start time must
// not still be planned there.

// blockedFixture plans exam 100 in R1.001 and exam 101 in R1.002, both at start.
func blockedFixture(t *testing.T, start time.Time) *roomFixture {
	t.Helper()
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.room("R1.002", 30)
	f.exam(100, &start, 90, mtknrs(1, 10)...)
	f.exam(101, &start, 90, mtknrs(101, 10)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...), pr(101, "R1.002", 90, mtknrs(101, 10)...))
	return f
}

func TestRoomsBlockedSkipsWithoutRooms(t *testing.T) {
	useBerlin(t)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.block("R1.001", lt(time.January, 25, 8, 30))
	if r := run(t, f.p.ValidateRoomsBlocked); !r.Skipped {
		t.Errorf("want skipped without planned rooms")
	}
}

func TestRoomsBlocked(t *testing.T) {
	useBerlin(t)
	start := lt(time.January, 25, 10, 30)
	t.Run("no blocks", func(t *testing.T) {
		f := blockedFixture(t, start)
		wantClean(t, run(t, f.p.ValidateRoomsBlocked))
	})
	t.Run("planned room blocked at its start", func(t *testing.T) {
		f := blockedFixture(t, start)
		f.block("R1.001", start)
		r := run(t, f.p.ValidateRoomsBlocked)
		wantCounts(t, r, 1, 0)
		got := wantN(t, r, 1, model.ValidationLevelError, "R1.001", "Mo 25.01. 10:30", "gesperrt")
		if len(got) == 1 && (got[0].Room == nil || *got[0].Room != "R1.001" || got[0].Starttime == nil || !got[0].Starttime.Equal(start)) {
			t.Errorf("finding refs room=%v start=%v, want R1.001 at %v", got[0].Room, got[0].Starttime, start)
		}
	})
	t.Run("blocked at the previous and next start", func(t *testing.T) {
		f := blockedFixture(t, start)
		f.block("R1.001", start.Add(-2*time.Hour))
		f.block("R1.001", start.Add(2*time.Hour))
		wantClean(t, run(t, f.p.ValidateRoomsBlocked))
	})
	t.Run("same time on the next day", func(t *testing.T) {
		f := blockedFixture(t, start)
		f.block("R1.001", start.AddDate(0, 0, 1))
		wantClean(t, run(t, f.p.ValidateRoomsBlocked))
	})
	t.Run("an unused room is blocked", func(t *testing.T) {
		f := blockedFixture(t, start)
		f.room("R1.003", 30)
		f.block("R1.003", start)
		wantClean(t, run(t, f.p.ValidateRoomsBlocked))
	})
	t.Run("both planned rooms blocked", func(t *testing.T) {
		f := blockedFixture(t, start)
		f.block("R1.001", start)
		f.block("R1.002", start)
		wantCounts(t, run(t, f.p.ValidateRoomsBlocked), 2, 0)
	})
}

// A block entered as UTC (as a browser sends it) still hits the planned room.
func TestRoomsBlockedMatchesAcrossTimeZones(t *testing.T) {
	useBerlin(t)
	start := lt(time.March, 29, 10, 30) // CEST, = 08:30 UTC
	f := newRoomFixture(t, start)
	f.room("R1.001", 30)
	f.exam(100, &start, 90, mtknrs(1, 10)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...))
	f.block("R1.001", time.Date(2027, time.March, 29, 8, 30, 0, 0, time.UTC))
	wantN(t, run(t, f.p.ValidateRoomsBlocked), 1, model.ValidationLevelError, "R1.001", "Mo 29.03. 10:30")
}

// A block applies to one exact start time.
//
// CURRENT BEHAVIOUR, questionable: an exam at an off-grid time (11:00) in a room
// blocked for the 10:30 slot overlaps the blocked time but is not reported -- the
// block and the planned room are matched by their start time only.
func TestRoomsBlockedOverlappingOffGridExamIsNotReported(t *testing.T) {
	useBerlin(t)
	slot := lt(time.January, 25, 10, 30)
	offGrid := lt(time.January, 25, 11, 0)
	f := newRoomFixture(t, roomGridSlots()...)
	f.room("R1.001", 30)
	f.exam(100, &offGrid, 90, mtknrs(1, 10)...)
	f.plan(pr(100, "R1.001", 90, mtknrs(1, 10)...))
	f.block("R1.001", slot)
	wantClean(t, run(t, f.p.ValidateRoomsBlocked))
}
