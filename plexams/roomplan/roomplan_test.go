package roomplan

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/obcode/plexams.go/plexams/optimize"
)

// --- test fixtures ---

var berlin = mustLoad("Europe/Berlin")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func at(day, hour int) time.Time { return time.Date(2026, 7, day, hour, 0, 0, 0, berlin) }

// buildScenario builds a small but structurally rich problem: own rooms on floors 0/1/2, a
// booked EXaHM/SEB T-room, three slots on one day, exams that must split across rooms,
// share a slot, need an EXaHM room, and one NTA-alone seat.
func buildScenario(summer bool) *Problem {
	rooms := []Room{
		{Name: "R0.001", Seats: 4, OwnRoom: true, HeatLevel: 0},                          // 0: floor 0
		{Name: "R1.001", Seats: 4, OwnRoom: true, HeatLevel: 1},                          // 1: floor 1
		{Name: "R2.001", Seats: 3, OwnRoom: true, HeatLevel: 2},                          // 2: floor 2
		{Name: "T3.001", Seats: 4, OwnRoom: false, HeatLevel: 0, Exahm: true, Seb: true}, // 3: booked
	}
	slots := []Slot{{Start: at(6, 9)}, {Start: at(6, 12)}, {Start: at(6, 15)}} // one day, 3 slots
	ownRooms := []int{0, 1, 2}
	exams := []Exam{
		// A: 6 normal students in slot 0 → needs ≥2 own rooms.
		{Ancode: 100, Slot: 0, NormalCount: 6, AllowedNormal: ownRooms, AllowedAlone: ownRooms},
		// B: 3 normal in slot 0 (shares the slot with A).
		{Ancode: 200, Slot: 0, NormalCount: 3, AllowedNormal: ownRooms, AllowedAlone: ownRooms},
		// C: 2 normal in slot 1.
		{Ancode: 300, Slot: 1, NormalCount: 2, AllowedNormal: ownRooms, AllowedAlone: ownRooms},
		// D: 3 normal EXaHM in slot 2 → only the T-room.
		{Ancode: 400, Slot: 2, Exahm: true, NormalCount: 3, AllowedNormal: []int{3}, AllowedAlone: []int{3}},
	}
	var seats []Seat
	add := func(exam, n int, kind SeatKind) {
		for k := 0; k < n; k++ {
			seats = append(seats, Seat{Exam: exam, Mtknr: mtk(exam, k), Kind: kind})
		}
	}
	add(0, 6, Normal)
	add(1, 3, Normal)
	// C: 2 normal + 1 NTA-alone (so NormalCount stays 2, alone seat is extra).
	add(2, 2, Normal)
	seats = append(seats, Seat{Exam: 2, Mtknr: "NTA-300", Kind: NTAAlone})
	add(3, 3, Normal)

	w := DefaultWeights()
	p := NewProblem(slots, rooms, exams, seats, w)
	p.Summer = summer
	return p
}

func mtk(exam, k int) string { return string(rune('A'+exam)) + string(rune('0'+k)) }

// recomputeSoftCost sums the Registry soft-constraint costs (the authoritative full
// recompute) for comparison with the incrementally maintained State.Cost().
func recomputeSoftCost(p *Problem, st *State) float64 {
	var total float64
	for _, c := range p.Registry().Soft {
		pen, _ := c.Cost(st)
		total += pen
	}
	return total
}

// --- tests ---

func TestFloorFromName(t *testing.T) {
	cases := map[string]int{
		"R2.007": 2, "R0.011": 0, "R1.046": 1, "R3.026": 3,
		"T3.015": 0, "ONLINE_1": 0, "E0.103": 0, "": 0, "R": 0, "RX.001": 0,
	}
	for name, want := range cases {
		if got := FloorFromName(name); got != want {
			t.Errorf("FloorFromName(%q) = %d, want %d", name, got, want)
		}
	}
}

func TestConstructIsHardFeasible(t *testing.T) {
	for _, summer := range []bool{false, true} {
		p := buildScenario(summer)
		st := construct(p)
		if vs := p.Registry().HardViolations(st); len(vs) > 0 {
			t.Fatalf("summer=%v: construct produced %d hard violations: %+v", summer, len(vs), vs)
		}
	}
}

// TestMovesStayFeasibleAndCostConsistent is the core invariant: after every accepted
// Propose move the state remains hard-feasible, and the incrementally maintained Cost()
// equals the full recompute; undo restores both exactly.
func TestMovesStayFeasibleAndCostConsistent(t *testing.T) {
	p := buildScenario(true)
	st := construct(p)
	rng := rand.New(rand.NewSource(42))
	reg := p.Registry()

	for it := 0; it < 20000; it++ {
		before := st.Cost()
		undo := st.Propose(rng)
		if undo == nil {
			continue
		}
		// feasibility must be preserved on every visited state
		if vs := reg.HardViolations(st); len(vs) > 0 {
			t.Fatalf("iter %d: move produced hard violations: %+v", it, vs)
		}
		// incremental cost must match the full recompute
		if got, want := st.Cost(), recomputeSoftCost(p, st); math.Abs(got-want) > 1e-6 {
			t.Fatalf("iter %d: incremental cost %.4f != recompute %.4f", it, got, want)
		}
		// randomly undo and check the pre-move cost is restored exactly
		if rng.Float64() < 0.5 {
			undo()
			if got := st.Cost(); math.Abs(got-before) > 1e-6 {
				t.Fatalf("iter %d: undo cost %.4f != before %.4f", it, got, before)
			}
			if vs := reg.HardViolations(st); len(vs) > 0 {
				t.Fatalf("iter %d: undo produced hard violations: %+v", it, vs)
			}
		}
	}
}

func TestSolvePlacesEveryoneAndValidates(t *testing.T) {
	p := buildScenario(false)
	opts := optimize.DefaultOptions()
	opts.Iterations = 50000
	opts.Seed = 7
	st, _ := Solve(p, opts, false)

	if n := st.UnplacedCount(); n != 0 {
		t.Fatalf("expected everyone placed, got %d unplaced", n)
	}
	if vs := p.Registry().HardViolations(st); len(vs) > 0 {
		t.Fatalf("solved plan has hard violations: %+v", vs)
	}
	// every exam's seats are assigned; the EXaHM exam sits in the T-room only.
	for _, a := range st.Assignments() {
		if a.Ancode == 400 && a.Room != "T3.001" {
			t.Errorf("EXaHM exam 400 in non-EXaHM room %s", a.Room)
		}
	}
}

// TestSummerCooldown: an own room must never be used in two directly consecutive slots.
func TestSummerCooldown(t *testing.T) {
	// two exams, each 3 students, only room R0.001 allowed, in consecutive slots. In summer
	// they cannot both use it → the second exam's seats stay unplaced.
	rooms := []Room{{Name: "R0.001", Seats: 4, OwnRoom: true}}
	slots := []Slot{{Start: at(6, 9)}, {Start: at(6, 12)}}
	exams := []Exam{
		{Ancode: 1, Slot: 0, NormalCount: 3, AllowedNormal: []int{0}, AllowedAlone: []int{0}},
		{Ancode: 2, Slot: 1, NormalCount: 3, AllowedNormal: []int{0}, AllowedAlone: []int{0}},
	}
	var seats []Seat
	for e := 0; e < 2; e++ {
		for k := 0; k < 3; k++ {
			seats = append(seats, Seat{Exam: e, Mtknr: mtk(e, k), Kind: Normal})
		}
	}
	p := NewProblem(slots, rooms, exams, seats, DefaultWeights())
	p.Summer = true

	opts := optimize.DefaultOptions()
	opts.Iterations = 20000
	st, _ := Solve(p, opts, false)

	if vs := (summerCooldownC{}).Check(st); len(vs) > 0 {
		t.Fatalf("cooldown violated: %+v", vs)
	}
	// exactly one exam gets the room; the other is fully unplaced (3 seats).
	if st.UnplacedCount() != 3 {
		t.Errorf("expected 3 unplaced (one exam blocked by cooldown), got %d", st.UnplacedCount())
	}

	// without summer, the same rooms can be reused in consecutive slots → all placed.
	p2 := NewProblem(slots, rooms, exams, seats, DefaultWeights())
	st2, _ := Solve(p2, opts, false)
	if st2.UnplacedCount() != 0 {
		t.Errorf("winter: expected all placed, got %d unplaced", st2.UnplacedCount())
	}
}

// TestHeatFloorPrefersLowerFloorLate: in summer a late exam prefers a lower floor.
func TestHeatFloorPrefersLowerFloor(t *testing.T) {
	// one exam of 3 students late in the day, choice between a floor-0 and a floor-2 room
	// (both fit). The heat term should drive it to the floor-0 room.
	rooms := []Room{
		{Name: "R0.001", Seats: 3, OwnRoom: true, HeatLevel: 0},
		{Name: "R2.001", Seats: 3, OwnRoom: true, HeatLevel: 2},
	}
	slots := []Slot{{Start: at(6, 16)}} // late
	exams := []Exam{{Ancode: 1, Slot: 0, NormalCount: 3, AllowedNormal: []int{0, 1}, AllowedAlone: []int{0, 1}}}
	var seats []Seat
	for k := 0; k < 3; k++ {
		seats = append(seats, Seat{Exam: 0, Mtknr: mtk(0, k), Kind: Normal})
	}
	p := NewProblem(slots, rooms, exams, seats, DefaultWeights())
	p.Summer = true
	opts := optimize.DefaultOptions()
	opts.Iterations = 20000
	opts.Seed = 3
	st, _ := Solve(p, opts, false)
	for _, a := range st.Assignments() {
		if a.Room != "R0.001" {
			t.Errorf("late summer exam placed on hot floor: room %s", a.Room)
		}
	}
}

// TestPrePlannedFixed: a fixed seat stays in its room through solving.
func TestPrePlannedFixed(t *testing.T) {
	rooms := []Room{{Name: "R0.001", Seats: 5, OwnRoom: true}, {Name: "R1.001", Seats: 5, OwnRoom: true}}
	slots := []Slot{{Start: at(6, 9)}}
	exams := []Exam{{Ancode: 1, Slot: 0, NormalCount: 3, AllowedNormal: []int{0, 1}, AllowedAlone: []int{0, 1}}}
	seats := []Seat{
		{Exam: 0, Mtknr: "X0", Kind: Normal, Fixed: true, FixedRoom: 1}, // pinned to R1.001
		{Exam: 0, Mtknr: "X1", Kind: Normal},
		{Exam: 0, Mtknr: "X2", Kind: Normal},
	}
	p := NewProblem(slots, rooms, exams, seats, DefaultWeights())
	opts := optimize.DefaultOptions()
	opts.Iterations = 10000
	st, _ := Solve(p, opts, false)
	if st.roomOf[0] != 1 {
		t.Fatalf("fixed seat moved to room %d, want 1", st.roomOf[0])
	}
	if vs := (prePlannedC{}).Check(st); len(vs) > 0 {
		t.Fatalf("pre-planned violation: %+v", vs)
	}
}

// TestExtraSeatsForPinnedReserve: pinned seats may reach into a room's reserve where the
// caller raised that cell's capacity; without it the same pins are a capacity violation,
// and seats the solver places itself never get the extra seat.
func TestExtraSeatsForPinnedReserve(t *testing.T) {
	build := func(extra map[[2]int]int) (*Problem, *State) {
		rooms := []Room{{Name: "T3.016", Seats: 2}, {Name: "R1.001", Seats: 5, OwnRoom: true}}
		slots := []Slot{{Start: at(6, 9)}}
		exams := []Exam{{Ancode: 1, Slot: 0, NormalCount: 4, AllowedNormal: []int{0, 1}, AllowedAlone: []int{0, 1}}}
		seats := []Seat{
			{Exam: 0, Mtknr: "X0", Kind: Normal, Fixed: true, FixedRoom: 0},
			{Exam: 0, Mtknr: "X1", Kind: Normal, Fixed: true, FixedRoom: 0},
			{Exam: 0, Mtknr: "X2", Kind: Normal, Fixed: true, FixedRoom: 0}, // third seat in a 2-seat room
			{Exam: 0, Mtknr: "X3", Kind: Normal},
		}
		p := NewProblem(slots, rooms, exams, seats, DefaultWeights())
		p.ExtraSeats = extra
		opts := optimize.DefaultOptions()
		opts.Iterations = 5000
		st, _ := Solve(p, opts, false)
		return p, st
	}
	if _, st := build(nil); len((capacityC{}).Check(st)) == 0 {
		t.Fatal("setup: three pinned seats in a 2-seat room must be a capacity violation")
	}
	p, st := build(map[[2]int]int{{0, 0}: 1})
	if vs := p.Registry().HardViolations(st); len(vs) > 0 {
		t.Fatalf("hard violations although the cell was raised to 3 seats: %+v", vs)
	}
	if st.roomOf[3] != 1 {
		t.Fatalf("the free seat must go to the other room, got room %d", st.roomOf[3])
	}
}

// TestRoomTurnaround: two exams in the same single room in slots too close together (a long
// exam overrunning into the next slot) cannot both use it; a wide enough gap is fine.
func TestRoomTurnaround(t *testing.T) {
	rooms := []Room{{Name: "R0.001", Seats: 5, OwnRoom: true}}
	exams := []Exam{
		// exam 1 at 09:00 runs 120 min → ends 11:00; +15 turnaround → room free 11:15.
		{Ancode: 1, Slot: 0, Duration: 120, NormalCount: 3, AllowedNormal: []int{0}, AllowedAlone: []int{0}},
		// exam 2 at 11:00 would need the room from 11:00 — too soon (needs 11:15).
		{Ancode: 2, Slot: 1, Duration: 60, NormalCount: 3, AllowedNormal: []int{0}, AllowedAlone: []int{0}},
	}
	seats := []Seat{
		{Exam: 0, Mtknr: "a", Kind: Normal}, {Exam: 0, Mtknr: "b", Kind: Normal}, {Exam: 0, Mtknr: "c", Kind: Normal},
		{Exam: 1, Mtknr: "d", Kind: Normal}, {Exam: 1, Mtknr: "e", Kind: Normal}, {Exam: 1, Mtknr: "f", Kind: Normal},
	}
	slotsClose := []Slot{{Start: at(6, 9)}, {Start: at(6, 11)}} // 09:00 & 11:00 — too close
	slotsFar := []Slot{{Start: at(6, 9)}, {Start: at(6, 13)}}   // 09:00 & 13:00 — fine

	opts := optimize.DefaultOptions()
	opts.Iterations = 20000

	pClose := NewProblem(slotsClose, rooms, exams, seats, DefaultWeights())
	stClose, _ := Solve(pClose, opts, false)
	if vs := (overrunC{}).Check(stClose); len(vs) > 0 {
		t.Fatalf("turnaround violated: %+v", vs)
	}
	if stClose.UnplacedCount() != 3 { // one exam blocked out of the shared room
		t.Errorf("close slots: expected 3 unplaced (turnaround), got %d", stClose.UnplacedCount())
	}

	pFar := NewProblem(slotsFar, rooms, exams, seats, DefaultWeights())
	stFar, _ := Solve(pFar, opts, false)
	if stFar.UnplacedCount() != 0 {
		t.Errorf("far slots: expected all placed, got %d unplaced", stFar.UnplacedCount())
	}
}

// TestRoomPreferences: SEB exams prefer a booked T-building room over an R-building SEB room
// (bigger, support on site), and EXaHM exams prefer a booked EXaHM room over an own (R-Bau)
// fallback EXaHM room (e.g. R1.011).
func TestRoomPreferences(t *testing.T) {
	rooms := []Room{
		{Name: "T3.001", Seats: 30, OwnRoom: false, Exahm: true, Seb: true}, // 0: booked EXaHM/SEB
		{Name: "R1.009", Seats: 8, OwnRoom: true, Seb: true},                // 1: R-Bau SEB (own)
		{Name: "R1.011", Seats: 1, OwnRoom: true, Exahm: true},              // 2: own EXaHM fallback
	}
	slots := []Slot{{Start: at(6, 9)}}
	exams := []Exam{
		{Ancode: 1, Slot: 0, Seb: true, NormalCount: 3, AllowedNormal: []int{0, 1}, AllowedAlone: []int{0, 1}},   // SEB
		{Ancode: 2, Slot: 0, Exahm: true, NormalCount: 1, AllowedNormal: []int{0, 2}, AllowedAlone: []int{0, 2}}, // EXaHM
	}
	seats := []Seat{
		{Exam: 0, Mtknr: "s0", Kind: Normal}, {Exam: 0, Mtknr: "s1", Kind: Normal}, {Exam: 0, Mtknr: "s2", Kind: Normal},
		{Exam: 1, Mtknr: "e0", Kind: Normal},
	}
	p := NewProblem(slots, rooms, exams, seats, DefaultWeights())
	opts := optimize.DefaultOptions()
	opts.Iterations = 20000
	opts.Seed = 5
	st, _ := Solve(p, opts, false)

	for _, a := range st.Assignments() {
		if a.Ancode == 1 && a.Room != "T3.001" {
			t.Errorf("SEB exam went into the R-Bau room %s although the booked T3.001 has room", a.Room)
		}
		if a.Ancode == 2 && a.Room != "T3.001" {
			t.Errorf("EXaHM exam used the own fallback room %s instead of the booked T3.001", a.Room)
		}
	}
	// incremental cost must still equal the full recompute with the preference terms active.
	if got, want := st.Cost(), recomputeSoftCost(p, st); math.Abs(got-want) > 1e-6 {
		t.Fatalf("incremental cost %.4f != recompute %.4f", got, want)
	}
}

// TestSebYieldsTbauToExahm: when the booked T-building room is needed for an EXaHM exam, the
// SEB exam moves to the R-building SEB room — preferring the T-building never costs EXaHM a seat.
func TestSebYieldsTbauToExahm(t *testing.T) {
	rooms := []Room{
		{Name: "T3.001", Seats: 6, OwnRoom: false, Exahm: true, Seb: true}, // 0: booked EXaHM/SEB
		{Name: "R1.009", Seats: 8, OwnRoom: true, Seb: true},               // 1: R-Bau SEB (own)
	}
	exams := []Exam{
		{Ancode: 1, Slot: 0, Seb: true, NormalCount: 3, AllowedNormal: []int{0, 1}, AllowedAlone: []int{0, 1}}, // SEB
		{Ancode: 2, Slot: 0, Exahm: true, NormalCount: 5, AllowedNormal: []int{0}, AllowedAlone: []int{0}},     // EXaHM
	}
	var seats []Seat
	for k := 0; k < 3; k++ {
		seats = append(seats, Seat{Exam: 0, Mtknr: fmt.Sprintf("s%d", k), Kind: Normal})
	}
	for k := 0; k < 5; k++ {
		seats = append(seats, Seat{Exam: 1, Mtknr: fmt.Sprintf("e%d", k), Kind: Normal})
	}
	p := NewProblem([]Slot{{Start: at(6, 9)}}, rooms, exams, seats, DefaultWeights())
	for _, seed := range []int64{1, 2, 3} {
		opts := optimize.DefaultOptions()
		opts.Iterations = 20000
		opts.Seed = seed
		st, _ := Solve(p, opts, false)
		if st.UnplacedCount() != 0 {
			t.Fatalf("seed %d: %d seats unplaced", seed, st.UnplacedCount())
		}
		for _, a := range st.Assignments() {
			if a.Ancode == 1 && a.Room != "R1.009" {
				t.Errorf("seed %d: SEB exam in %s, want R1.009 (T3.001 is needed for EXaHM)", seed, a.Room)
			}
		}
	}
}

// An EXaHM NTA who sits alone goes into the booked 1-seat room (T3.021), not into an empty
// booked 30-seat room, and not into the own fallback R1.011 — in the construction (no SA
// iterations) as well as after solving. Without a booked 1-seat room, an empty booked
// T-room still beats the own fallback.
func TestNtaAlonePrefersSmallestRoom(t *testing.T) {
	build := func(withT3021 bool) *Problem {
		rooms := []Room{
			{Name: "T3.023", Seats: 30, Exahm: true, Seb: true},    // 0: booked, otherwise empty
			{Name: "R1.011", Seats: 1, OwnRoom: true, Exahm: true}, // 1: own fallback
			{Name: "T3.015", Seats: 30, Exahm: true, Seb: true},    // 2: booked, holds the exam
		}
		alone := []int{0, 1, 2}
		if withT3021 {
			rooms = append(rooms, Room{Name: "T3.021", Seats: 1, Exahm: true, Seb: true}) // 3
			alone = append(alone, 3)
		}
		exams := []Exam{{Ancode: 390, Slot: 0, Exahm: true, NormalCount: 20, AllowedNormal: []int{2}, AllowedAlone: alone}}
		var seats []Seat
		for k := 0; k < 20; k++ {
			seats = append(seats, Seat{Exam: 0, Mtknr: mtk(0, k), Kind: Normal})
		}
		seats = append(seats, Seat{Exam: 0, Mtknr: "NTA", Kind: NTAAlone})
		return NewProblem([]Slot{{Start: at(6, 9)}}, rooms, exams, seats, DefaultWeights())
	}
	aloneRoom := func(st *State) string {
		for _, a := range st.Assignments() {
			if a.Alone {
				return a.Room
			}
		}
		return ""
	}

	for _, tc := range []struct {
		withT3021 bool
		want      string
	}{{true, "T3.021"}, {false, "T3.023"}} {
		for _, iters := range []int{0, 20000} {
			opts := optimize.DefaultOptions()
			opts.Iterations = iters
			opts.Seed = 3
			st, _ := Solve(build(tc.withT3021), opts, false)
			if got := aloneRoom(st); got != tc.want {
				t.Errorf("T3.021 booked=%v, %d iterations: NTA alone in %q, want %q", tc.withT3021, iters, got, tc.want)
			}
			if got, want := st.Cost(), recomputeSoftCost(st.P, st); math.Abs(got-want) > 1e-6 {
				t.Fatalf("incremental cost %.4f != recompute %.4f", got, want)
			}
		}
	}
}

func TestRegistryDescribeCoversAll(t *testing.T) {
	p := buildScenario(true)
	infos := p.Registry().Describe()
	if len(infos) != 18 { // 7 hard + 11 soft
		t.Fatalf("expected 18 constraints, got %d", len(infos))
	}
	seen := map[string]bool{}
	for _, in := range infos {
		if in.Name == "" || in.Title == "" || in.Description == "" {
			t.Errorf("constraint %+v missing name/title/description", in)
		}
		if seen[in.Name] {
			t.Errorf("duplicate constraint name %q", in.Name)
		}
		seen[in.Name] = true
	}
}

// Three ordinary exams in one slot (46, 10 and 8 students) and eight own rooms of 20–27
// seats — the 10:00 slot reported from production, where the solver had spread the exams
// over 7, 3 and 3 rooms. Each exam must end up in the fewest rooms it needs (46 + buffer
// → 2 rooms, the small ones → 1 room each).
func TestSolveKeepsExamsTogether(t *testing.T) {
	rooms := []Room{
		{Name: "R0.007", Seats: 24, OwnRoom: true}, {Name: "R0.009", Seats: 25, OwnRoom: true},
		{Name: "R0.010", Seats: 23, OwnRoom: true}, {Name: "R0.011", Seats: 25, OwnRoom: true},
		{Name: "R0.012", Seats: 20, OwnRoom: true}, {Name: "R1.007", Seats: 23, OwnRoom: true},
		{Name: "R1.008", Seats: 26, OwnRoom: true}, {Name: "R2.007", Seats: 27, OwnRoom: true},
	}
	all := []int{0, 1, 2, 3, 4, 5, 6, 7}
	counts := []int{46, 10, 8}
	var exams []Exam
	var seats []Seat
	for e, n := range counts {
		exams = append(exams, Exam{Ancode: 313 + e, Slot: 0, NormalCount: n, AllowedNormal: all, AllowedAlone: all})
		for k := 0; k < n; k++ {
			seats = append(seats, Seat{Exam: e, Mtknr: fmt.Sprintf("%d-%d", e, k), Kind: Normal})
		}
	}
	p := NewProblem([]Slot{{Start: at(6, 10)}}, rooms, exams, seats, DefaultWeights())
	for _, seed := range []int64{1, 2, 3} {
		opts := optimize.DefaultOptions()
		opts.Seed = seed
		opts.Iterations = 200_000
		st, _ := Solve(p, opts, false)
		want := []int{2, 1, 1}
		for e := range exams {
			if got := st.examRooms[e]; got != want[e] {
				t.Errorf("seed %d: exam %d (%d students) in %d rooms, want %d", seed, exams[e].Ancode, counts[e], got, want[e])
			}
		}
	}
}

// TestSolveGivesExamsOwnRooms reproduces a production slot: three exams of ~50 students
// at the same time with rooms just sufficient. The old construction interleaved them
// round-robin over the same six rooms, and SA could not untangle that (every single-seat
// swap is cost-neutral). Each exam must end up in rooms of its own.
func TestSolveGivesExamsOwnRooms(t *testing.T) {
	rooms := []Room{
		{Name: "R0.007", Seats: 24, OwnRoom: true}, {Name: "R0.009", Seats: 25, OwnRoom: true},
		{Name: "R0.010", Seats: 23, OwnRoom: true}, {Name: "R0.011", Seats: 25, OwnRoom: true},
		{Name: "R1.008", Seats: 26, OwnRoom: true}, {Name: "R2.007", Seats: 27, OwnRoom: true},
		{Name: "R1.007", Seats: 23, OwnRoom: true}, {Name: "R0.012", Seats: 20, OwnRoom: true},
	}
	// 193 seats for 153 students: enough for own rooms including every free-seat buffer
	// (e.g. 26+27 | 25+25+20 | 24+23+23), but no room to spare beyond that.
	all := []int{0, 1, 2, 3, 4, 5, 6, 7}
	counts := []int{51, 49, 53}
	var exams []Exam
	var seats []Seat
	for e, n := range counts {
		exams = append(exams, Exam{Ancode: 120 + e, Slot: 0, NormalCount: n, AllowedNormal: all, AllowedAlone: all})
		for k := 0; k < n; k++ {
			seats = append(seats, Seat{Exam: e, Mtknr: fmt.Sprintf("%d-%d", e, k), Kind: Normal})
		}
	}
	p := NewProblem([]Slot{{Start: at(6, 15)}}, rooms, exams, seats, DefaultWeights())
	for _, seed := range []int64{1, 2, 3} {
		opts := optimize.DefaultOptions()
		opts.Seed = seed
		opts.Iterations = 200_000
		st, _ := Solve(p, opts, false)
		if st.UnplacedCount() != 0 {
			t.Fatalf("seed %d: %d seats unplaced", seed, st.UnplacedCount())
		}
		if st.shared != 0 {
			t.Errorf("seed %d: %d exams share a room, want 0", seed, st.shared)
		}
	}
}

// TestAssignmentsCountBufferSeats: the free-seat-buffer placeholders (Normal seats without a
// Mtknr) take seats but are no students; Assignments drops them from Mtknrs and counts them
// per room, so the plan can show the buffer.
func TestAssignmentsCountBufferSeats(t *testing.T) {
	rooms := []Room{{Name: "R0.010", Seats: 23, OwnRoom: true}}
	exams := []Exam{{Ancode: 383, Slot: 0, NormalCount: 5, AllowedNormal: []int{0}, AllowedAlone: []int{0}}}
	seats := []Seat{
		{Exam: 0, Mtknr: "a", Kind: Normal}, {Exam: 0, Mtknr: "b", Kind: Normal},
		{Exam: 0, Mtknr: "c", Kind: Normal}, {Exam: 0, Mtknr: "d", Kind: Normal},
		{Exam: 0, Kind: Normal}, // Platz-Puffer
	}
	p := NewProblem([]Slot{{Start: at(6, 15)}}, rooms, exams, seats, DefaultWeights())
	st := construct(p)
	as := st.Assignments()
	if len(as) != 1 {
		t.Fatalf("got %d assignments, want 1", len(as))
	}
	if len(as[0].Mtknrs) != 4 || as[0].BufferSeats != 1 {
		t.Errorf("got %d students + %d buffer seats, want 4 + 1", len(as[0].Mtknrs), as[0].BufferSeats)
	}
}

// TestProposeBufferRoom: in the first slot 50 students fill two 25-seat rooms exactly, so
// the construction leaves no free seat. The buffer move must open the third room for the
// exam -- on the production data the random single-seat moves never found that step, and
// the buffer only ever came from rooms shared with other exams. The Solve check guards
// the end-to-end result.
func TestProposeBufferRoom(t *testing.T) {
	rooms := []Room{
		{Name: "R0.009", Seats: 25, OwnRoom: true}, {Name: "R0.011", Seats: 25, OwnRoom: true},
		{Name: "R1.007", Seats: 23, OwnRoom: true}, {Name: "R2.007", Seats: 60, OwnRoom: true},
	}
	var slots []Slot
	var exams []Exam
	var seats []Seat
	addExam := func(ancode, slot, n int, allowed []int) {
		e := len(exams)
		exams = append(exams, Exam{Ancode: ancode, Slot: slot, NormalCount: n, AllowedNormal: allowed, AllowedAlone: allowed})
		for k := 0; k < n; k++ {
			seats = append(seats, Seat{Exam: e, Mtknr: fmt.Sprintf("%d-%d", ancode, k), Kind: Normal})
		}
	}
	for s := 0; s < 41; s++ {
		slots = append(slots, Slot{Start: time.Date(2027, 1, 18+s/3, 8+3*(s%3), 30, 0, 0, time.Local)})
	}
	addExam(186, 0, 50, []int{0, 1, 2})
	for s := 1; s < 41; s++ {
		addExam(1000+s, s, 50, []int{0, 1, 2, 3}) // fits the 60-seat room with buffer
	}
	p := NewProblem(slots, rooms, exams, seats, DefaultWeights())
	st := construct(p)
	before := st.bufferPenaltyOf(0)
	if before == 0 {
		t.Fatalf("scenario broken: the construction already keeps the buffer")
	}
	if st.examRooms[0] != 2 {
		t.Fatalf("construction uses %d rooms, want 2", st.examRooms[0])
	}
	rng := rand.New(rand.NewSource(1))
	var undo func()
	for k := 0; k < 100 && undo == nil; k++ {
		undo = st.proposeBufferRoom(rng)
	}
	if undo == nil {
		t.Fatalf("no buffer move proposed")
	}
	if st.examRooms[0] != 3 || st.bufferPenaltyOf(0) != 0 {
		t.Errorf("after the move: %d rooms, buffer penalty %.0f; want 3 rooms, 0", st.examRooms[0], st.bufferPenaltyOf(0))
	}
	undo()
	if st.bufferPenaltyOf(0) != before {
		t.Errorf("undo did not restore the buffer penalty")
	}
	for _, seed := range []int64{1, 2, 3} {
		opts := optimize.DefaultOptions()
		opts.Seed = seed
		res, _ := Solve(p, opts, false)
		if pen := res.bufferPenaltyOf(0); pen != 0 {
			t.Errorf("seed %d: free-seat buffer still short (penalty %.0f)", seed, pen)
		}
	}
}

// TestSharedRoomNeedsTheSumOfBuffers: two exams of 14 in one 30-seat room leave 2 free
// seats. Each exam alone would count them as its buffer of 2; together they need 4, as
// the validation (ValidateRoomsEnoughSeats) demands.
func TestSharedRoomNeedsTheSumOfBuffers(t *testing.T) {
	for _, tc := range []struct {
		students int
		want     float64
	}{{14, 2 * 50}, {13, 0}} {
		slots := []Slot{{Start: time.Date(2027, 1, 18, 8, 30, 0, 0, time.Local)}}
		rooms := []Room{{Name: "R1.046", Seats: 30, OwnRoom: true}}
		var exams []Exam
		var seats []Seat
		for e, ancode := range []int{120, 128} {
			exams = append(exams, Exam{Ancode: ancode, Slot: 0, NormalCount: tc.students, AllowedNormal: []int{0}})
			for k := 0; k < tc.students; k++ {
				seats = append(seats, Seat{Exam: e, Mtknr: fmt.Sprintf("%d-%d", ancode, k), Kind: Normal})
			}
		}
		st := construct(NewProblem(slots, rooms, exams, seats, DefaultWeights()))
		if st.UnplacedCount() != 0 {
			t.Fatalf("%d students each: not everyone placed", tc.students)
		}
		if got := st.bufferPenaltyOf(0) + st.bufferPenaltyOf(1); got != 0 {
			t.Errorf("%d students each: per-exam buffer penalty %.0f, want 0", tc.students, got)
		}
		if got := st.sharedBufferPenaltyOf(0); got != tc.want {
			t.Errorf("%d students each: shared buffer penalty %.0f, want %.0f", tc.students, got, tc.want)
		}
	}
}

// A room is planned for the longest writing time of the students in it: an NTA in a room
// of its own does not prolong the exam's other rooms, one in an ordinary room does.
func TestAssignmentsDurationPerRoom(t *testing.T) {
	rooms := []Room{{Name: "big", Seats: 5}, {Name: "small", Seats: 5}, {Name: "nta", Seats: 1}}
	all := []int{0, 1, 2}
	exams := []Exam{{Ancode: 1, Duration: 135, NormalCount: 3, AllowedNormal: all, AllowedAlone: all}}
	pin := func(mtknr string, kind SeatKind, room, dur int) Seat {
		return Seat{Mtknr: mtknr, Kind: kind, Fixed: true, FixedRoom: room, Duration: dur}
	}
	seats := []Seat{
		pin("a", Normal, 0, 90), pin("b", Normal, 1, 90), pin("c", Normal, 1, 99),
		pin("d", NTAAlone, 2, 135),
	}
	st, _ := Solve(NewProblem([]Slot{{Start: at(6, 9)}}, rooms, exams, seats, DefaultWeights()), optimize.DefaultOptions(), false)
	got := map[string]int{}
	for _, a := range st.Assignments() {
		got[a.Room] = a.Duration
	}
	for room, want := range map[string]int{"big": 90, "small": 99, "nta": 135} {
		if got[room] != want {
			t.Errorf("%s: duration %d, want %d", room, got[room], want)
		}
	}
}
