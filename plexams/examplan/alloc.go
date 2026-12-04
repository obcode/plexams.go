package examplan

import "sort"

// TbauRoom is one booked T-building room at one start time. Usable is what planning may
// fill (the physical seats minus the reserve for broken computers); SebUsable is the SEB
// share of that (a room may offer fewer SEB seats than seats).
type TbauRoom struct {
	Name      string
	Seats     int
	Usable    int
	SebUsable int
	Exahm     bool
	Seb       bool
}

// TbauExam is one EXaHM or SEB exam to seat at that start time. Pinned holds seats that
// are already decided (a room the planner pre-planned by hand, or the rooms an exam that
// started earlier still occupies) and are placed before anything else.
type TbauExam struct {
	Ancode int
	Seats  int
	Exahm  bool
	Pinned []RoomSeats
	// Preferred, when non-nil, names the rooms whose booking covers this exam's whole
	// window (exam time plus its own Vor- and Nachlauf). Those are tried first; only what
	// does not fit there goes to the other rooms. Among exams of one kind, the ones with
	// such a restriction are seated first, so nobody takes their rooms.
	Preferred map[string]bool
}

// RoomSeats is a number of seats in one room.
type RoomSeats struct {
	Room  string
	Seats int
}

// TbauPlacement is where one exam ended up: its seats per T-building room, and Overflow,
// the seats that found no T-building room. For a SEB exam those go to the R-building labs;
// for an EXaHM exam there is nowhere else, so a non-zero Overflow there is a planning error
// the caller has to report.
type TbauPlacement struct {
	Ancode   int
	Rooms    []RoomSeats
	Overflow int
}

// AllocateTbau distributes the exams of one start time over its booked T-building rooms.
// It is the room-level counterpart of the solver's seat arithmetic (Problem.SebTbauCap):
// EXaHM exams first, into the rooms SEB cannot use before the shared ones, then SEB exams
// into what is left; within a kind the larger exam first. Rooms may be shared between
// exams. An exam is kept together where a room can take all of it (the tightest such
// room), otherwise it fills the emptiest room and continues. Deterministic: ties are
// broken by ancode and room name. The result is index-aligned with exams.
func AllocateTbau(rooms []TbauRoom, exams []TbauExam) []TbauPlacement {
	free := make(map[string]int, len(rooms))    // physical seats left
	sebFree := make(map[string]int, len(rooms)) // SEB seats left
	byName := make(map[string]TbauRoom, len(rooms))
	names := make([]string, 0, len(rooms))
	for _, r := range rooms {
		free[r.Name] = r.Usable
		sebFree[r.Name] = r.SebUsable
		byName[r.Name] = r
		names = append(names, r.Name)
	}
	sort.Strings(names)

	out := make([]TbauPlacement, len(exams))
	left := make([]int, len(exams))
	take := func(i int, room string, n int) {
		if n <= 0 {
			return
		}
		free[room] -= n
		if !exams[i].Exahm {
			sebFree[room] -= n
		}
		left[i] -= n
		for k := range out[i].Rooms {
			if out[i].Rooms[k].Room == room {
				out[i].Rooms[k].Seats += n
				return
			}
		}
		out[i].Rooms = append(out[i].Rooms, RoomSeats{Room: room, Seats: n})
	}
	for i, e := range exams {
		out[i].Ancode = e.Ancode
		left[i] = e.Seats
		for _, pin := range e.Pinned {
			if _, ok := byName[pin.Room]; !ok {
				continue // pinned to a room that is not booked now: nothing to hold
			}
			n := pin.Seats
			if n > left[i] {
				n = left[i]
			}
			take(i, pin.Room, n) // a pin may overfill the room; that is the planner's call
		}
	}

	// restricted: the exam cannot use every room of this start time for its whole window.
	restricted := func(e TbauExam) bool {
		if e.Preferred == nil {
			return false
		}
		for _, name := range names {
			if !e.Preferred[name] {
				return true
			}
		}
		return false
	}
	order := make([]int, len(exams))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ea, eb := exams[order[a]], exams[order[b]]
		if ea.Exahm != eb.Exahm {
			return ea.Exahm
		}
		if ra, rb := restricted(ea), restricted(eb); ra != rb {
			return ra
		}
		if ea.Seats != eb.Seats {
			return ea.Seats > eb.Seats
		}
		return ea.Ancode < eb.Ancode
	})

	avail := func(i int, room string) int {
		r := byName[room]
		n := free[room]
		if exams[i].Exahm {
			if !r.Exahm {
				return 0
			}
		} else {
			if !r.Seb {
				return 0
			}
			if sebFree[room] < n {
				n = sebFree[room]
			}
		}
		if n < 0 {
			return 0
		}
		return n
	}
	// preferred: for EXaHM the rooms SEB cannot use, for SEB the rooms EXaHM cannot use.
	preferred := func(i int, room string) bool {
		r := byName[room]
		if exams[i].Exahm {
			return !r.Seb
		}
		return !r.Exahm
	}
	fill := func(i int, onlyPreferred bool) {
		for left[i] > 0 {
			best, bestAvail, bestFits, bestPref := "", 0, false, false
			for _, room := range names {
				if onlyPreferred && !exams[i].Preferred[room] {
					continue
				}
				a := avail(i, room)
				if a == 0 {
					continue
				}
				fits, pref := a >= left[i], preferred(i, room)
				better := false
				switch {
				case best == "":
					better = true
				case pref != bestPref:
					better = pref
				case fits != bestFits:
					better = fits
				case fits:
					better = a < bestAvail // tightest room that still takes all of it
				default:
					better = a > bestAvail // emptiest room when it has to be split anyway
				}
				if better {
					best, bestAvail, bestFits, bestPref = room, a, fits, pref
				}
			}
			if best == "" {
				break
			}
			n := bestAvail
			if n > left[i] {
				n = left[i]
			}
			take(i, best, n)
		}
	}
	for _, i := range order {
		// first pass: only rooms booked for the exam's whole window; second pass: any room
		for pass := 0; pass < 2 && left[i] > 0; pass++ {
			if pass == 0 && exams[i].Preferred == nil {
				continue
			}
			fill(i, pass == 0)
		}
		out[i].Overflow = left[i]
		sort.Slice(out[i].Rooms, func(a, b int) bool { return out[i].Rooms[a].Room < out[i].Rooms[b].Room })
	}
	return out
}
