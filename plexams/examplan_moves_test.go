package plexams

import (
	"testing"
	"time"
)

func TestScheduleMoves(t *testing.T) {
	day := func(d, h int) time.Time { return time.Date(2027, 2, d, h, 0, 0, 0, time.Local) }
	ptr := func(t time.Time) *time.Time { return &t }

	saved := map[int]time.Time{
		1: day(1, 8),  // stays
		2: day(1, 10), // moves
		3: day(2, 8),  // becomes unplaced
		9: day(3, 8),  // fixed: not in generated
	}
	generated := map[int]*time.Time{
		1: ptr(day(1, 8)),
		2: ptr(day(4, 8)),
		3: nil,
		4: ptr(day(2, 10)), // newly placed
		5: nil,             // unplaced before and after
	}
	info := map[int]examInfo{2: {module: "Krypto", examer: "Prüfer"}}

	moves := scheduleMoves(saved, generated, info)
	if len(moves) != 3 {
		t.Fatalf("want 3 moves, got %d", len(moves))
	}
	// ordered by new time, unplaced last
	if moves[0].Ancode != 4 || moves[0].From != nil || !moves[0].To.Equal(day(2, 10)) {
		t.Errorf("first move want newly placed 4, got %+v", moves[0])
	}
	if moves[1].Ancode != 2 || !moves[1].From.Equal(day(1, 10)) || !moves[1].To.Equal(day(4, 8)) {
		t.Errorf("second move want 2 from 1.2. 10:00 to 4.2. 08:00, got %+v", moves[1])
	}
	if moves[1].Module != "Krypto" || moves[1].MainExamer != "Prüfer" {
		t.Errorf("names missing: %+v", moves[1])
	}
	if moves[2].Ancode != 3 || moves[2].To != nil || !moves[2].From.Equal(day(2, 8)) {
		t.Errorf("last move want unplaced 3, got %+v", moves[2])
	}
}
