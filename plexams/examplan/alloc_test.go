package examplan

import "testing"

func sharedRooms() []TbauRoom {
	return []TbauRoom{
		{Name: "T1", Seats: 30, Usable: 27, SebUsable: 27, Exahm: true, Seb: true},
		{Name: "T2", Seats: 30, Usable: 27, SebUsable: 27, Exahm: true, Seb: true},
	}
}

func placed(p TbauPlacement) int {
	n := 0
	for _, r := range p.Rooms {
		n += r.Seats
	}
	return n
}

// A room both kinds can use is one room: what EXaHM takes is gone for SEB, and the SEB
// seats that no longer fit overflow instead of being seated twice.
func TestAllocateTbauSharesRoomsExahmFirst(t *testing.T) {
	got := AllocateTbau(sharedRooms(), []TbauExam{
		{Ancode: 2, Seats: 40, Exahm: false},
		{Ancode: 1, Seats: 30, Exahm: true},
	})
	if got[1].Overflow != 0 || placed(got[1]) != 30 {
		t.Fatalf("EXaHM exam must be seated completely, got %+v", got[1])
	}
	if placed(got[0]) != 24 || got[0].Overflow != 16 {
		t.Fatalf("SEB exam gets the 24 seats left and overflows 16, got %+v", got[0])
	}
	used := map[string]int{}
	for _, p := range got {
		for _, r := range p.Rooms {
			used[r.Room] += r.Seats
		}
	}
	for room, n := range used {
		if n > 27 {
			t.Errorf("room %s holds %d seats, only 27 usable", room, n)
		}
	}
}

func TestAllocateTbauPrefersRoomsTheOtherKindCannotUse(t *testing.T) {
	rooms := []TbauRoom{
		{Name: "T1", Seats: 20, Usable: 20, SebUsable: 20, Exahm: true, Seb: true},
		{Name: "T2", Seats: 20, Usable: 20, Exahm: true},
	}
	got := AllocateTbau(rooms, []TbauExam{
		{Ancode: 1, Seats: 20, Exahm: true},
		{Ancode: 2, Seats: 20, Exahm: false},
	})
	if len(got[0].Rooms) != 1 || got[0].Rooms[0].Room != "T2" {
		t.Fatalf("EXaHM exam belongs into the EXaHM-only room, got %+v", got[0])
	}
	if got[1].Overflow != 0 {
		t.Fatalf("SEB exam fits into the shared room, got %+v", got[1])
	}
}

func TestAllocateTbauHonoursPins(t *testing.T) {
	got := AllocateTbau(sharedRooms(), []TbauExam{
		{Ancode: 1, Seats: 10, Exahm: true, Pinned: []RoomSeats{{Room: "T2", Seats: 10}}},
		{Ancode: 2, Seats: 27, Exahm: true},
	})
	if len(got[0].Rooms) != 1 || got[0].Rooms[0].Room != "T2" {
		t.Fatalf("pinned exam must stay in T2, got %+v", got[0])
	}
	if len(got[1].Rooms) != 1 || got[1].Rooms[0].Room != "T1" || got[1].Overflow != 0 {
		t.Fatalf("the other exam takes the free room, got %+v", got[1])
	}
}

// An exam with a long Vorlauf must get the rooms booked early enough for it, even if a
// tighter room would otherwise be the better fit -- and it is seated before a larger exam
// that could take those rooms away.
func TestAllocateTbauPrefersRoomsBookedForTheWholeWindow(t *testing.T) {
	rooms := []TbauRoom{
		{Name: "T1", Seats: 30, Usable: 27, SebUsable: 27, Exahm: true, Seb: true},
		{Name: "T2", Seats: 30, Usable: 27, SebUsable: 27, Exahm: true, Seb: true},
		{Name: "T3", Seats: 30, Usable: 27, SebUsable: 27, Exahm: true, Seb: true},
	}
	got := AllocateTbau(rooms, []TbauExam{
		{Ancode: 1, Seats: 54, Exahm: true},
		{Ancode: 2, Seats: 13, Exahm: true, Preferred: map[string]bool{"T2": true}},
	})
	if len(got[1].Rooms) != 1 || got[1].Rooms[0].Room != "T2" {
		t.Fatalf("the exam with the long Vorlauf belongs into T2, got %+v", got[1])
	}
	if got[0].Overflow != 0 || placed(got[0]) != 54 {
		t.Fatalf("the large exam still fits around it, got %+v", got[0])
	}
}
