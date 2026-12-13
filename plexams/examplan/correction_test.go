package examplan

import (
	"math/rand"
	"testing"
	"time"
)

// daySlots returns one slot per day on n consecutive weekdays-or-not calendar days,
// each with room for capSeats.
func daySlots(n, capSeats int) []Slot {
	t0 := time.Date(2027, 1, 18, 10, 0, 0, 0, time.UTC)
	slots := make([]Slot, n)
	for i := range slots {
		slots[i] = Slot{SlotRef: SlotRef{Start: t0.AddDate(0, 0, i)}, Seats: capSeats}
	}
	return slots
}

func onlyCorrection() Weights {
	w := DefaultWeights()
	w.SlotLoad = 0
	w.Hole = 0
	w.CorrectionEnd = 0
	return w
}

func TestCorrectionLatenessAndEndRamp(t *testing.T) {
	w := DefaultWeights()
	w.CorrectionEndDays = 2
	p := NewProblem(daySlots(5, 1000), []Unit{{ID: 1, Ancodes: []int{1}, Seats: 100, Examer: 7}}, nil, nil, w)
	wantLate := []float64{0, 0.25, 0.5, 0.75, 1}
	wantEnd := []float64{0, 0, 0, 0.5, 1}
	for s := range p.Slots {
		if p.slotLate[s] != wantLate[s] || p.slotEnd[s] != wantEnd[s] {
			t.Errorf("slot %d: late %.2f end %.2f, want %.2f %.2f", s, p.slotLate[s], p.slotEnd[s], wantLate[s], wantEnd[s])
		}
	}
	if got := p.endPenalty(0, 4); got != 3000 { // 3 · 100^1.5 · 1
		t.Errorf("endPenalty on the last day = %.1f, want 3000", got)
	}
}

// One exam of an examer is fixed on the last day: the other is pulled to the first day,
// as far forward as possible.
func TestCorrectionExamerPullsTheOtherExamForward(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 100, Examer: 7, Fixed: true, FixedSlot: 4},
		{ID: 2, Ancodes: []int{2}, Seats: 90, Examer: 7, StartSlot: 3},
		{ID: 3, Ancodes: []int{3}, Seats: 90, Examer: 8}, // another examer: free to go anywhere
	}
	p := NewProblem(daySlots(5, 1000), units, nil, nil, onlyCorrection())
	st, _ := Solve(p, fastOpts(), false)
	if st.SlotOf[1] != 0 {
		t.Errorf("the examer's second exam should go to the first day, got slot %d", st.SlotOf[1])
	}
	if c, _ := correctionExamerCost(st); c != 0 {
		t.Errorf("correction-examer cost %.1f, want 0", c)
	}
}

// Two large exams of one examer and two small ones of others, one exam per day: the large
// ones are not both late, and the last day gets a small exam.
func TestCorrectionPutsSmallExamsAtTheEnd(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 120, Examer: 7},
		{ID: 2, Ancodes: []int{2}, Seats: 110, Examer: 7},
		{ID: 3, Ancodes: []int{3}, Seats: 15, Examer: 8},
		{ID: 4, Ancodes: []int{4}, Seats: 12, Examer: 9},
	}
	// 4 slots on 4 days, each with room for one large exam only.
	p := NewProblem(daySlots(4, 125), units, nil, nil, DefaultWeights())
	st, _ := Solve(p, fastOpts(), false)
	if last := st.SlotOf; last[0] == 3 || last[1] == 3 {
		t.Errorf("a large exam sits on the last day: %v", st.SlotOf)
	}
	if st.SlotOf[0] > 1 && st.SlotOf[1] > 1 {
		t.Errorf("both large exams of the examer in the second half: %v", st.SlotOf)
	}
}

// Foreign exams and exams without examer are left out of the examer term.
func TestCorrectionIgnoresForeignExams(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 100, Examer: 7, Fixed: true, FixedSlot: 4, Foreign: true},
		{ID: 2, Ancodes: []int{2}, Seats: 100, Examer: 7, Fixed: true, FixedSlot: 4},
		{ID: 3, Ancodes: []int{3}, Seats: 100, Fixed: true, FixedSlot: 4},
	}
	p := NewProblem(daySlots(5, 1000), units, nil, nil, DefaultWeights())
	st, _ := Solve(p, fastOpts(), false)
	if c, _ := correctionExamerCost(st); c != 0 {
		t.Errorf("correction-examer cost %.1f, want 0 (only one own exam per examer)", c)
	}
	if len(p.unitLoads[0]) != 0 || p.unitLoads[2][0].examer != -1 {
		t.Errorf("unitLoads = %v, want none for the foreign exam and examer -1 for the one without examer", p.unitLoads)
	}
}

func TestCorrectionIncrementalMatchesFull(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1}, Seats: 100, Examer: 7},
		{ID: 2, Ancodes: []int{2}, Seats: 60, Examer: 7},
		{ID: 3, Ancodes: []int{3}, Seats: 40, Examer: 7},
		{ID: 4, Ancodes: []int{4}, Seats: 80, Examer: 8},
		{ID: 5, Ancodes: []int{5}, Seats: 30, Examer: 8, Fixed: true, FixedSlot: 5},
		{ID: 6, Ancodes: []int{6}, Seats: 20},
		// a same-slot group of two examers' exams: two loads
		{ID: 7, Ancodes: []int{7, 8}, Seats: 90, Examer: 7, Grading: []Grading{{Examer: 7, Seats: 50}, {Examer: 9, Seats: 40}}},
		{ID: 9, Ancodes: []int{9}, Seats: 70, Examer: 9},
	}
	students := []Student{{ID: "a", Pairs: []Pair{{A: 0, B: 3, Weight: 1}, {A: 1, B: 4, Weight: 1}}}}
	p := NewProblem(daySlots(6, 1000), units, students, nil, DefaultWeights())
	st := construct(p)
	rng := rand.New(rand.NewSource(3))
	check := func(when string, i int) {
		end, _ := correctionEndCost(st)
		pair, _ := correctionExamerCost(st)
		if d := st.corrEndTotal - end; d > 1e-6 || d < -1e-6 {
			t.Fatalf("corrEndTotal %.4f != %.4f %s move %d", st.corrEndTotal, end, when, i)
		}
		if d := st.corrPairTotal - pair; d > 1e-6 || d < -1e-6 {
			t.Fatalf("corrPairTotal %.4f != %.4f %s move %d", st.corrPairTotal, pair, when, i)
		}
	}
	check("start", -1)
	for i := 0; i < 3000; i++ {
		undo := st.Propose(rng)
		if undo == nil {
			continue
		}
		check("after", i)
		if i%3 == 0 {
			undo()
			check("after undo", i)
		}
	}
	snap := st.Snapshot()
	st.Propose(rng)
	st.Restore(snap)
	check("after restore", -1)
}

// A same-slot group of two examers' exams counts for both examers with their own seats:
// the second examer's other exam is pulled forward as well.
func TestCorrectionCountsEachExamerOfASameSlotGroup(t *testing.T) {
	units := []Unit{
		{ID: 1, Ancodes: []int{1, 2}, Seats: 171, Examer: 7, Fixed: true, FixedSlot: 4,
			Grading: []Grading{{Examer: 7, Seats: 99}, {Examer: 8, Seats: 72}}},
		{ID: 3, Ancodes: []int{3}, Seats: 69, Examer: 7, StartSlot: 3},
		{ID: 4, Ancodes: []int{4}, Seats: 55, Examer: 8, StartSlot: 3},
	}
	p := NewProblem(daySlots(5, 1000), units, nil, nil, onlyCorrection())
	if len(p.unitLoads[0]) != 2 || p.unitLoads[0][0].seats != 99 || p.unitLoads[0][1].seats != 72 {
		t.Fatalf("loads of the group = %+v, want 99 and 72 for two examers", p.unitLoads[0])
	}
	st, _ := Solve(p, fastOpts(), false)
	if st.SlotOf[1] != 0 || st.SlotOf[2] != 0 {
		t.Errorf("both examers' other exams should go to the first day, got %v", st.SlotOf)
	}
}
