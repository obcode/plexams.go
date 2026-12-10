package examplan

import (
	"testing"
	"time"
)

// anchorSlots: Mon 10:00/12:30/15:00, Tue 10:00/12:30/15:00 (grid) plus an anchor on
// Mon 13:30 for another faculty's exam.
func anchorSlots() []Slot {
	day := func(d, h, m int) time.Time { return time.Date(2027, 1, 25+d, h, m, 0, 0, time.Local) }
	return []Slot{
		{SlotRef: SlotRef{Start: day(0, 10, 0)}, Seats: 1000}, // 0
		{SlotRef: SlotRef{Start: day(0, 12, 30)}, Seats: 1000},
		{SlotRef: SlotRef{Start: day(0, 15, 0)}, Seats: 1000},
		{SlotRef: SlotRef{Start: day(1, 10, 0)}, Seats: 1000}, // 3
		{SlotRef: SlotRef{Start: day(1, 12, 30)}, Seats: 1000},
		{SlotRef: SlotRef{Start: day(1, 15, 0)}, Seats: 1000},
		{SlotRef: SlotRef{Start: day(0, 13, 30)}, Anchor: true}, // 6: Mon 13:30
	}
}

func TestAnchorPositionsInItsDay(t *testing.T) {
	p := NewProblem(anchorSlots(), []Unit{{ID: 1, Ancodes: []int{1}, Fixed: true, FixedSlot: 6, Foreign: true}}, nil, nil, DefaultWeights())
	if p.dayOfSlot[6] != p.dayOfSlot[0] {
		t.Fatalf("anchor on Monday must share Monday's day, got %d vs %d", p.dayOfSlot[6], p.dayOfSlot[0])
	}
	if len(p.days[p.dayOfSlot[0]]) != 3 {
		t.Errorf("the anchor must not become a grid position of its day: %v", p.days)
	}
	// 13:30 lies between 12:30 and 15:00
	if !p.consecutive(6, 1) || !p.consecutive(6, 2) || p.consecutive(6, 0) {
		t.Errorf("13:30 should be consecutive to 12:30 and 15:00 only")
	}
	if p.consecutive(6, 3) {
		t.Errorf("another day is never consecutive")
	}
	if p.closeness(6, 0) != p.W.SameDay || p.closeness(6, 2) != p.W.Adjacent {
		t.Errorf("closeness: 10:00 same day, 15:00 adjacent; got %v / %v", p.closeness(6, 0), p.closeness(6, 2))
	}
}

// A movable exam sharing many students with another faculty's exam at an off-grid time
// leaves that day, and is never placed onto the anchor itself.
func TestMovableAvoidsTheDayOfAnAnchoredForeignExam(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 20},                                          // ours, movable
		{ID: 2, Ancodes: []int{2}, Seats: 0, Fixed: true, FixedSlot: 6, Foreign: true}, // other FK, Mon 13:30
	}
	students := make([]Student, 17)
	for i := range students {
		students[i] = Student{ID: string(rune('a' + i)), Pairs: []Pair{{A: 0, B: 1, Weight: 1}}}
	}
	p := NewProblem(anchorSlots(), units, students, nil, DefaultWeights())
	for seed := int64(1); seed <= 5; seed++ {
		o := fastOpts()
		o.Seed = seed
		st, _ := Solve(p, o, false)
		s := st.SlotOf[0]
		if s < 0 || s == 6 {
			t.Fatalf("seed %d: our exam must be placed on a grid slot, got %d", seed, s)
		}
		if p.dayOfSlot[s] == p.dayOfSlot[6] {
			t.Errorf("seed %d: our exam stayed on the foreign exam's day (slot %d)", seed, s)
		}
		if d := st.Diagnostics(); d.SameDay+d.Adjacent != 0 {
			t.Errorf("seed %d: diagnostics still count %d same-day pairs", seed, d.SameDay+d.Adjacent)
		}
	}
}

// Warm start: an exam kept on the foreign exam's day is moved away by the improvement.
func TestWarmStartLeavesTheDayOfAnAnchoredForeignExam(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 20, StartSlot: 0},
		{ID: 2, Ancodes: []int{2}, Fixed: true, FixedSlot: 6, Foreign: true},
	}
	students := []Student{{ID: "a", Pairs: []Pair{{A: 0, B: 1, Weight: 1}}}}
	p := NewProblem(anchorSlots(), units, students, nil, DefaultWeights())
	o := fastOpts()
	o.StrictImprove = true
	st, _ := Solve(p, o, true)
	if s := st.SlotOf[0]; s < 0 || p.dayOfSlot[s] == p.dayOfSlot[6] {
		t.Errorf("warm start kept the exam on the foreign exam's day: slot %d", s)
	}
}
