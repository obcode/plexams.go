package examplan

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/obcode/plexams.go/plexams/optimize"
)

// Correction load ("Korrekturlast"): an exam late in the period leaves its examer little
// time to grade before the grades are due. Spreading the exams for the students
// necessarily puts some exams at the end; these two soft terms decide WHICH ones, when
// that costs the students (almost) nothing:
//
//   - correction-end: a large exam in the last CorrectionEndDays exam days costs
//     CorrectionEnd · seats^1.5 · ramp, the ramp rising to 1 on the last exam day. The
//     power makes one 120-seat exam cost far more than four 30-seat ones, so the solver
//     prefers small exams at the end.
//   - correction-examer: per examer, the sum over pairs of their exams of
//     CorrectionPair · seats_a · seats_b · late_a · late_b, late = 0 on the first and 1
//     on the last exam day. If one exam of an examer sits at the very end, the cost is
//     proportional to how late the other is: it is pulled as early as possible. Two large
//     exams both late are the worst case; one early and one late cost (almost) nothing.
//
// Only our own exams count (foreign exams have other examers), fixed ones included: a
// fixed late exam pulls the examer's movable ones forward. The load is per member exam
// and its main examer (Unit.Grading): a same-slot group of two examers' exams is two
// loads, each with its own registrations.

// gradingLoad is one examer's share of a unit: examer index (-1 = unknown) and seats.
type gradingLoad struct {
	examer int
	seats  float64
}

// civilDay is the calendar day of t as a day count, for whole-day differences that do
// not depend on the time of day or on daylight saving time.
func civilDay(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Unix() / 86400)
}

// initCorrection derives the per-slot lateness and end ramp and the examer index of
// every unit. Called by NewProblem; reads W.CorrectionEndDays.
func (p *Problem) initCorrection() {
	p.slotLate = make([]float64, len(p.Slots))
	p.slotEnd = make([]float64, len(p.Slots))
	if len(p.days) > 0 {
		first := civilDay(p.Slots[p.days[0][0]].Start)
		last := civilDay(p.Slots[p.days[len(p.days)-1][0]].Start)
		k := p.W.CorrectionEndDays
		for s := range p.Slots {
			if span := last - first; span > 0 {
				x := float64(civilDay(p.Slots[s].Start)-first) / float64(span)
				p.slotLate[s] = math.Max(0, math.Min(1, x))
			}
			if k > 0 {
				fromEnd := len(p.days) - 1 - p.dayOfSlot[s]
				if fromEnd < 0 {
					fromEnd = 0 // an anchor on a date without grid slots
				}
				if fromEnd < k {
					p.slotEnd[s] = float64(k-fromEnd) / float64(k)
				}
			}
		}
	}

	p.unitLoads = make([][]gradingLoad, len(p.Units))
	idx := make(map[int]int)
	for u := range p.Units {
		un := &p.Units[u]
		if un.Foreign {
			continue
		}
		grading := un.Grading
		if len(grading) == 0 {
			grading = []Grading{{Examer: un.Examer, Seats: un.Seats}}
		}
		// one load per examer: two exams of the same examer in one unit are graded together
		for _, g := range grading {
			if g.Seats <= 0 {
				continue
			}
			e := -1
			if g.Examer != 0 {
				var ok bool
				if e, ok = idx[g.Examer]; !ok {
					e = len(idx)
					idx[g.Examer] = e
				}
			}
			merged := false
			for i := range p.unitLoads[u] {
				if e >= 0 && p.unitLoads[u][i].examer == e {
					p.unitLoads[u][i].seats += float64(g.Seats)
					merged = true
				}
			}
			if !merged {
				p.unitLoads[u] = append(p.unitLoads[u], gradingLoad{examer: e, seats: float64(g.Seats)})
			}
		}
	}
	p.nExamers = len(idx)
}

// endPenalty is the correction-end cost of unit u in slot s (0 unplaced, foreign or off):
// Σ over its grading loads of seats^1.5 · ramp.
func (p *Problem) endPenalty(u, s int) float64 {
	if p.W.CorrectionEnd == 0 || s < 0 || p.slotEnd[s] == 0 {
		return 0
	}
	var c float64
	for _, l := range p.unitLoads[u] {
		c += l.seats * math.Sqrt(l.seats)
	}
	return p.W.CorrectionEnd * c * p.slotEnd[s]
}

// lateness is the lateness of slot s, 0 for unplaced.
func (p *Problem) lateness(s int) float64 {
	if s < 0 {
		return 0
	}
	return p.slotLate[s]
}

// examerPairCost is the correction-examer cost of one examer from the sum S and the sum of
// squares Q of the lateValues of their exams: Σ_{a<b} v_a·v_b = (S² − Q)/2.
func (p *Problem) examerPairCost(sum, sq float64) float64 {
	if p.W.CorrectionPair == 0 {
		return 0
	}
	return p.W.CorrectionPair * (sum*sum - sq) / 2
}

// initCorrectionCost computes the correction totals from scratch.
func (st *State) initCorrectionCost() {
	p := st.P
	st.examerSum = make([]float64, p.nExamers)
	st.examerSq = make([]float64, p.nExamers)
	st.corrEndTotal = 0
	for u := range p.Units {
		s := st.SlotOf[u]
		st.corrEndTotal += p.endPenalty(u, s)
		for _, l := range p.unitLoads[u] {
			if l.examer >= 0 {
				v := l.seats * p.lateness(s)
				st.examerSum[l.examer] += v
				st.examerSq[l.examer] += v * v
			}
		}
	}
	st.corrPairTotal = 0
	for e := range st.examerSum {
		st.corrPairTotal += p.examerPairCost(st.examerSum[e], st.examerSq[e])
	}
}

// moveCorrection updates the correction totals for unit u moving from old to newSlot and
// returns the undo.
func (st *State) moveCorrection(u, old, newSlot int) func() {
	p := st.P
	savedEnd, savedPair := st.corrEndTotal, st.corrPairTotal
	st.corrEndTotal += p.endPenalty(u, newSlot) - p.endPenalty(u, old)
	loads := p.unitLoads[u]
	savedSum := make([]float64, len(loads))
	savedSq := make([]float64, len(loads))
	lo, ln := p.lateness(old), p.lateness(newSlot)
	for i, l := range loads {
		if l.examer < 0 {
			continue
		}
		e := l.examer
		savedSum[i], savedSq[i] = st.examerSum[e], st.examerSq[e]
		before := p.examerPairCost(st.examerSum[e], st.examerSq[e])
		vo, vn := l.seats*lo, l.seats*ln
		st.examerSum[e] += vn - vo
		st.examerSq[e] += vn*vn - vo*vo
		st.corrPairTotal += p.examerPairCost(st.examerSum[e], st.examerSq[e]) - before
	}
	return func() {
		st.corrEndTotal, st.corrPairTotal = savedEnd, savedPair
		for i := len(loads) - 1; i >= 0; i-- { // reverse: loads are distinct examers, but be safe
			if e := loads[i].examer; e >= 0 {
				st.examerSum[e], st.examerSq[e] = savedSum[i], savedSq[i]
			}
		}
	}
}

// correctionAddedCost is the marginal correction cost of placing the currently unplaced
// (or elsewhere placed) unit u into slot s, for the constructive start.
func (st *State) correctionAddedCost(u, s int) float64 {
	p := st.P
	c := p.endPenalty(u, s)
	if p.W.CorrectionPair == 0 {
		return c
	}
	cur := p.lateness(st.SlotOf[u])
	for _, l := range p.unitLoads[u] {
		if l.examer >= 0 {
			others := st.examerSum[l.examer] - l.seats*cur
			c += p.W.CorrectionPair * l.seats * p.lateness(s) * others
		}
	}
	return c
}

// correctionEndCost is the full recompute of the correction-end term (reporting).
func correctionEndCost(st *State) (float64, []optimize.Violation) {
	var total float64
	for u := range st.P.Units {
		total += st.P.endPenalty(u, st.SlotOf[u])
	}
	return total, nil
}

// correctionExamerCost is the full recompute of the correction-examer term (reporting).
// It reports every examer with two or more exams in the last CorrectionEndDays exam days.
func correctionExamerCost(st *State) (float64, []optimize.Violation) {
	p := st.P
	sum := make([]float64, p.nExamers)
	sq := make([]float64, p.nExamers)
	late := make(map[int][]int)
	lateSeats := make(map[int]float64)
	for u := range p.Units {
		s := st.SlotOf[u]
		if s < 0 {
			continue
		}
		for _, l := range p.unitLoads[u] {
			if l.examer < 0 {
				continue
			}
			v := l.seats * p.slotLate[s]
			sum[l.examer] += v
			sq[l.examer] += v * v
			if p.slotEnd[s] > 0 {
				late[l.examer] = append(late[l.examer], u)
				lateSeats[l.examer] += l.seats
			}
		}
	}
	var total float64
	for e := range sum {
		total += p.examerPairCost(sum[e], sq[e])
	}
	examers := make([]int, 0, len(late))
	for e, us := range late {
		if len(us) >= 2 {
			examers = append(examers, e)
		}
	}
	sort.Ints(examers)
	var vs []optimize.Violation
	for _, e := range examers {
		var refs []int
		for _, u := range late[e] {
			refs = append(refs, p.Units[u].Ancodes...)
		}
		sort.Ints(refs)
		vs = append(vs, optimize.Violation{Constraint: "correction-examer",
			Message: fmt.Sprintf("%d Prüfungen desselben Prüfers mit zusammen %.0f Anmeldungen in den letzten %d Prüfungstagen", len(late[e]), lateSeats[e], p.W.CorrectionEndDays),
			Refs:    refs})
	}
	return total, vs
}

// CorrectionDiagnostics summarises the end of the period for the generation log: the
// largest own exam in the last CorrectionEndDays exam days and the examers with two or
// more exams there.
type CorrectionDiagnostics struct {
	EndDays         int
	EndExams        int // own exams in the last EndDays exam days
	EndSeats        int // their registrations
	LargestEndSeats int // the largest of them
	LargestEndID    int // its representative ancode
	ExamersTwoLate  int // examers with >= 2 exams in the last EndDays exam days
}

// CorrectionDiagnostics computes the correction report for the current assignment.
func (st *State) CorrectionDiagnostics() CorrectionDiagnostics {
	p := st.P
	d := CorrectionDiagnostics{EndDays: p.W.CorrectionEndDays}
	perExamer := make(map[int]int)
	for u := range p.Units {
		s := st.SlotOf[u]
		if s < 0 || p.Units[u].Foreign || p.slotEnd[s] == 0 {
			continue
		}
		d.EndExams++
		d.EndSeats += p.Units[u].Seats
		if p.Units[u].Seats > d.LargestEndSeats {
			d.LargestEndSeats = p.Units[u].Seats
			d.LargestEndID = p.Units[u].ID
		}
		for _, l := range p.unitLoads[u] {
			if l.examer >= 0 {
				perExamer[l.examer]++
			}
		}
	}
	for _, n := range perExamer {
		if n >= 2 {
			d.ExamersTwoLate++
		}
	}
	return d
}
