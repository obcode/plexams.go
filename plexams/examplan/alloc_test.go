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
	}, 0)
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
	}, 0)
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
	}, 0)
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
	}, 0)
	if len(got[1].Rooms) != 1 || got[1].Rooms[0].Room != "T2" {
		t.Fatalf("the exam with the long Vorlauf belongs into T2, got %+v", got[1])
	}
	if got[0].Overflow != 0 || placed(got[0]) != 54 {
		t.Fatalf("the large exam still fits around it, got %+v", got[0])
	}
}

// tbauRooms31 are the four T-building rooms of the case that started this: 31 seats each,
// 27 usable with the default reduction, and half of the reserve of 4 may be lent.
func tbauRooms31() []TbauRoom {
	rooms := make([]TbauRoom, 0, 4)
	for _, name := range []string{"T3.015", "T3.016", "T3.017", "T3.023"} {
		rooms = append(rooms, TbauRoom{Name: name, Seats: 31, Usable: 27, SebUsable: 27, Borrow: 2, Exahm: true, Seb: true})
	}
	return rooms
}

// One SEB seat too many for the usable seats does not open the R-building: it is taken
// from the reserve of a room the exam sits in anyway.
func TestAllocateTbauSmallRestTakesReserve(t *testing.T) {
	got := AllocateTbau(tbauRooms31(), []TbauExam{
		{Ancode: 222, Seats: 80, Exahm: false},
		{Ancode: 421, Seats: 29, Exahm: true},
	}, 3)
	seb, exahm := got[0], got[1]
	if exahm.Overflow != 0 || placed(exahm) != 29 || len(exahm.Reserve) != 0 {
		t.Fatalf("EXaHM exam must be seated completely without the reserve, got %+v", exahm)
	}
	if seb.Overflow != 0 || placed(seb) != 80 {
		t.Fatalf("SEB exam must stay in the T-building completely, got %+v", seb)
	}
	if len(seb.Reserve) != 1 || seb.Reserve[0].Seats != 1 {
		t.Fatalf("exactly one seat comes from the reserve, got %+v", seb.Reserve)
	}
	used := map[string]int{}
	for _, p := range got {
		for _, r := range p.Rooms {
			used[r.Room] += r.Seats
		}
	}
	over := 0
	for room, n := range used {
		if n > 29 {
			t.Fatalf("room %s takes %d, more than usable plus what it may lend", room, n)
		}
		if n > 27 {
			over += n - 27
		}
	}
	if over != 1 {
		t.Fatalf("one seat above the usable seats in total, got %d (%v)", over, used)
	}
	sitsThere := false
	for _, r := range seb.Rooms {
		sitsThere = sitsThere || (r.Room == seb.Reserve[0].Room && r.Seats > 1)
	}
	if !sitsThere {
		t.Fatalf("the reserve seat must be in a room the exam uses anyway, got %+v", seb)
	}
}

// All or nothing: a rest larger than the limit goes to the R-building completely, and
// with the limit at 0 the reserve is never touched.
func TestAllocateTbauLargerRestGoesToRbau(t *testing.T) {
	for _, tc := range []struct{ seb, borrow, overflow int }{
		{83, 3, 4}, // 4 left over, limit 3
		{80, 0, 1}, // switched off
		{82, 3, 0}, // exactly the limit
	} {
		got := AllocateTbau(tbauRooms31(), []TbauExam{
			{Ancode: 222, Seats: tc.seb, Exahm: false},
			{Ancode: 421, Seats: 29, Exahm: true},
		}, tc.borrow)
		if got[0].Overflow != tc.overflow {
			t.Fatalf("%d SEB seats, limit %d: overflow %d, want %d", tc.seb, tc.borrow, got[0].Overflow, tc.overflow)
		}
		if tc.overflow > 0 && len(got[0].Reserve) != 0 {
			t.Fatalf("%d SEB seats, limit %d: reserve used although the R-building is needed anyway: %+v", tc.seb, tc.borrow, got[0].Reserve)
		}
	}
}

// The reserve is spread: three seats from three rooms rather than two from one, and a
// room never lends more than its Borrow.
func TestAllocateTbauSpreadsReserve(t *testing.T) {
	got := AllocateTbau(tbauRooms31(), []TbauExam{{Ancode: 222, Seats: 111, Exahm: false}}, 3)
	if got[0].Overflow != 0 || len(got[0].Reserve) != 3 {
		t.Fatalf("want three rooms lending one seat each, got %+v", got[0])
	}
	// the rooms cannot lend more than 8 seats in total, whatever the limit says
	got = AllocateTbau(tbauRooms31(), []TbauExam{{Ancode: 222, Seats: 117, Exahm: false}}, 20)
	if got[0].Overflow != 9 || len(got[0].Reserve) != 0 {
		t.Fatalf("9 seats left over exceed what the rooms may lend (8): all go to the R-building, got %+v", got[0])
	}
}
