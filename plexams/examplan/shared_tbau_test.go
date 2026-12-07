package examplan

import (
	"math/rand"
	"testing"
	"time"
)

// sharedSlots builds n slots on consecutive days, each with one booked T-building pool of
// `seats` seats that EXaHM and SEB share (every room can host both kinds).
func sharedSlots(n, seats int) []Slot {
	base := time.Date(2027, 1, 18, 10, 0, 0, 0, time.UTC)
	out := make([]Slot, n)
	for i := range out {
		out[i] = Slot{SlotRef: SlotRef{Start: base.AddDate(0, 0, i)}, ExahmSeats: seats, SebSeats: seats, TbauSeats: seats}
	}
	return out
}

func phaseAWeights() Weights {
	w := DefaultWeights()
	w.TbauFill, w.SlotLoad, w.Hole, w.OverflowSeat = 10000, 0, 0, 10000
	w.UnplacedExahm = 9 * w.Unplaced
	return w
}

// One room is one room: with the shared pool, EXaHM and SEB seats of a start time may not
// add up to more than is booked plus what the R-building can take.
func TestSharedTbauCountsARoomOnce(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 40, Exahm: true},
		{ID: 2, Ancodes: []int{2}, Seats: 100, Seb: true},
	}
	p := NewProblem(sharedSlots(1, 120), units, nil, nil, phaseAWeights())
	p.SetSharedTbau(10)
	st, _ := Solve(p, fastOpts(), false)
	// 40 EXaHM leave 80 for SEB; 100 SEB would overflow 20 > 10 R-building seats.
	if st.SlotOf[0] != 0 {
		t.Fatalf("the EXaHM exam must be placed, got slot %d", st.SlotOf[0])
	}
	if st.SlotOf[1] != -1 {
		t.Fatalf("the SEB exam does not fit next to it and must stay unplaced, got slot %d", st.SlotOf[1])
	}
	if vs := p.Registry().HardViolations(st); len(vs) != 0 {
		t.Fatalf("unexpected hard violations: %v", vs)
	}
}

// When not everything fits, the SEB exam stays over, not the EXaHM one -- even though the
// SEB exam is the larger one and would be placed first by size.
func TestSharedTbauLeavesSebOverNotExahm(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 60, Exahm: true},
		{ID: 2, Ancodes: []int{2}, Seats: 110, Seb: true},
	}
	p := NewProblem(sharedSlots(1, 120), units, nil, nil, phaseAWeights())
	p.SetSharedTbau(0)
	st, _ := Solve(p, fastOpts(), false)
	if st.SlotOf[0] != 0 || st.SlotOf[1] != -1 {
		t.Fatalf("want EXaHM placed and SEB left over, got %v", st.SlotOf)
	}
}

// A SEB exam already sitting in the only slot an EXaHM exam may use is taken out again.
func TestEjectMakesRoomForExahm(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 60, Exahm: true, Allowed: []int{0}},
		{ID: 2, Ancodes: []int{2}, Seats: 110, Seb: true},
	}
	p := NewProblem(sharedSlots(2, 120), units, nil, nil, phaseAWeights())
	p.SetSharedTbau(0)
	st := newState(p)
	st.setPhysical(1, 0) // the SEB exam blocks slot 0
	st.initCost()
	if st.feasible(0, 0) {
		t.Fatal("setup: the EXaHM exam must not fit while the SEB exam is there")
	}
	rng := rand.New(rand.NewSource(1))
	var undo func()
	for i := 0; i < 200 && undo == nil; i++ {
		undo = st.proposeEject(rng)
	}
	if undo == nil {
		t.Fatal("the eject move never applied")
	}
	if st.SlotOf[0] != 0 || st.SlotOf[1] != -1 {
		t.Fatalf("want EXaHM in slot 0 and the SEB exam taken out, got %v", st.SlotOf)
	}
	before := st.Cost()
	undo()
	if st.SlotOf[0] != -1 || st.SlotOf[1] != 0 {
		t.Fatalf("undo must restore the placement, got %v", st.SlotOf)
	}
	if st.Cost() <= before {
		t.Fatalf("an unplaced EXaHM exam must cost more than an unplaced SEB exam (%v vs %v)", st.Cost(), before)
	}
}

// SEB overflow into the R-building is allowed up to its capacity and shows in the usage.
func TestSharedTbauOverflowWithinRbau(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 29, Exahm: true, Fixed: true, FixedSlot: 0},
		{ID: 2, Ancodes: []int{2}, Seats: 96, Seb: true},
	}
	p := NewProblem(sharedSlots(1, 108), units, nil, nil, phaseAWeights())
	p.SetSharedTbau(121)
	st, _ := Solve(p, fastOpts(), false)
	if st.SlotOf[1] != 0 {
		t.Fatalf("SEB exam fits with overflow, got slot %d", st.SlotOf[1])
	}
	u := st.SlotUsage(0)
	if u.Exahm != 29 || u.SebTbau != 79 || u.SebRbau != 17 {
		t.Fatalf("usage = %+v, want EXaHM 29, SEB 79 in the T-building and 17 in the R-building", u)
	}
}

// A SEB rest within Slot.BorrowSeats stays in the T-building (reserve) -- even when the
// R-building has no SEB seats at all -- while a larger one needs the R-building.
func TestSharedTbauSmallOverflowUsesReserve(t *testing.T) {
	build := func(sebSeats int) (*Problem, *State) {
		units := []Unit{
			{ID: 1, Ancodes: []int{1}, Seats: 29, Exahm: true, Fixed: true, FixedSlot: 0},
			{ID: 2, Ancodes: []int{2}, Seats: sebSeats, Seb: true},
		}
		slots := sharedSlots(1, 108)
		slots[0].BorrowSeats = 3
		p := NewProblem(slots, units, nil, nil, phaseAWeights())
		p.SetSharedTbau(0)
		st, _ := Solve(p, fastOpts(), false)
		return p, st
	}
	p, st := build(80) // 109 on 108 usable seats
	if st.SlotOf[1] != 0 {
		t.Fatalf("one seat over must not leave the SEB exam unplaced, got slot %d", st.SlotOf[1])
	}
	if u := st.SlotUsage(0); u.Exahm != 29 || u.SebTbau != 79 || u.SebReserve != 1 || u.SebRbau != 0 {
		t.Fatalf("usage = %+v, want EXaHM 29, SEB 79 usable + 1 reserve, nothing in the R-building", u)
	}
	if vs := p.Registry().HardViolations(st); len(vs) != 0 {
		t.Fatalf("unexpected hard violations: %v", vs)
	}
	if _, st = build(83); st.SlotOf[1] != -1 { // 4 over, limit 3, no R-building seats
		t.Fatalf("four seats over exceed the limit and there is no R-building: must stay unplaced, got slot %d", st.SlotOf[1])
	}
}

// Beyond the limit the whole overflow goes to the R-building; the reserve stays intact.
func TestSharedTbauLargerOverflowKeepsReserve(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 29, Exahm: true, Fixed: true, FixedSlot: 0},
		{ID: 2, Ancodes: []int{2}, Seats: 96, Seb: true},
	}
	slots := sharedSlots(1, 108)
	slots[0].BorrowSeats = 3
	p := NewProblem(slots, units, nil, nil, phaseAWeights())
	p.SetSharedTbau(121)
	st, _ := Solve(p, fastOpts(), false)
	if u := st.SlotUsage(0); u.SebTbau != 79 || u.SebReserve != 0 || u.SebRbau != 17 {
		t.Fatalf("usage = %+v, want 79 in the T-building, no reserve, 17 in the R-building", u)
	}
}
