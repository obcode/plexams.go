package plexams

import (
	"testing"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/roomplan"
)

// Pinned seats beyond the usable seats of a T-building room raise that cell up to the
// physical seats; other rooms and cells stay as they are.
func TestReserveSeatsForPins(t *testing.T) {
	allRooms := []*model.Room{{Name: "R1.001", Seats: 30}, {Name: "T3.016", Seats: 31}}
	rooms := []roomplan.Room{{Name: "R1.001", Seats: 30}, {Name: "T3.016", Seats: 27}} // 10 % kept free
	exams := []roomplan.Exam{{Ancode: 222, Slot: 0}, {Ancode: 421, Slot: 0}, {Ancode: 500, Slot: 1}}
	pin := func(exam, room, n int) []roomplan.Seat {
		out := make([]roomplan.Seat, n)
		for i := range out {
			out[i] = roomplan.Seat{Exam: exam, Fixed: true, FixedRoom: room}
		}
		return out
	}
	var seats []roomplan.Seat
	seats = append(seats, pin(0, 1, 26)...)       // SEB, one seat from the reserve
	seats = append(seats, pin(1, 1, 2)...)        // EXaHM in the same room
	seats = append(seats, pin(2, 1, 40)...)       // another start time: more pins than the room has
	seats = append(seats, pin(2, 0, 35)...)       // own room overfilled: not ours to raise
	seats = append(seats, roomplan.Seat{Exam: 0}) // not pinned: does not count

	got := reserveSeatsForPins(seats, exams, rooms, allRooms)
	if got[[2]int{1, 0}] != 1 {
		t.Fatalf("28 pinned seats on 27 usable: want 1 extra seat, got %d", got[[2]int{1, 0}])
	}
	if got[[2]int{1, 1}] != 4 {
		t.Fatalf("pins beyond the physical seats raise the cell to 31 only: want 4, got %d", got[[2]int{1, 1}])
	}
	if n, ok := got[[2]int{0, 1}]; ok {
		t.Fatalf("a room without a reserve must not be raised, got %d", n)
	}
}
