package examplan

import (
	"fmt"
	"math/rand"

	"github.com/obcode/plexams.go/plexams/optimize"
)

// State is the mutable assignment: SlotOf maps each unit to a slot index (-1 =
// unplaced). It implements optimize.Model (+ Converger + Detailer).
//
// The soft objective is maintained incrementally: slotSeats/slotExahm and the running
// cost totals (spread, attract, slot-load, unplaced) are updated per move, so Cost()
// is O(1) and a full pass over all conflict pairs is only needed once (initCost) and
// for reporting. pS[s] holds a student's current spread penalty P_s.
type State struct {
	P         *Problem
	SlotOf    []int
	slotSeats []int // total seats per slot (incl. foreign exams) — capacity & load
	slotOwn   []int // seats of OUR exams only (foreign/notPlannedByMe excluded) — used
	// for the interior-hole term: a slot holding only foreign exams is, for our
	// invigilation planning, effectively free.
	slotExahm []int
	slotSeb   []int
	// slotExahmOverrun[s] = EXaHM seats of units placed in EARLIER slots whose extended
	// Nachlauf keeps their T-building rooms occupied into slot s (see Problem.overrun). It
	// is added to slotExahm in the EXaHM capacity check so an overrunning exam still counts
	// against the booked seats of the slot(s) it reaches into. Stays all-zero for plans
	// without an extended Nachlauf, leaving the capacity check bit-for-bit unchanged.
	slotExahmOverrun []int

	pS            []float64
	spreadTotal   float64
	attractTotal  float64
	slotLoadTotal float64
	tbauFillTotal float64
	holeTotal     float64
	timeTotal     float64
	nUnplaced     int
	// overflowTotal is the R-building overflow penalty (see Problem.overflowPenalty) and
	// nUnplacedExahm the number of unplaced EXaHM units (see Weights.UnplacedExahm). Both
	// are part of Cost(), so the annealing sees them and not only the greedy start.
	overflowTotal  float64
	nUnplacedExahm int
	// correction load (see correction.go): per examer the sum and the sum of squares of
	// seats·lateness of their placed exams, and the two running totals.
	examerSum     []float64
	examerSq      []float64
	corrEndTotal  float64
	corrPairTotal float64
}

func newState(p *Problem) *State {
	st := &State{
		P:                p,
		SlotOf:           make([]int, len(p.Units)),
		slotSeats:        make([]int, len(p.Slots)),
		slotOwn:          make([]int, len(p.Slots)),
		slotExahm:        make([]int, len(p.Slots)),
		slotSeb:          make([]int, len(p.Slots)),
		slotExahmOverrun: make([]int, len(p.Slots)),
		pS:               make([]float64, len(p.Students)),
		examerSum:        make([]float64, p.nExamers),
		examerSq:         make([]float64, p.nExamers),
	}
	for i := range st.SlotOf {
		st.SlotOf[i] = -1
	}
	for u := range p.Units {
		if p.Units[u].Fixed {
			st.setPhysical(u, p.Units[u].FixedSlot)
		}
	}
	return st
}

// setPhysical moves unit u to slot s (s = -1 unplaces it), updating only SlotOf and
// the seat arrays. Cost totals are maintained separately (moveUnit) or recomputed
// (initCost).
func (st *State) setPhysical(u, s int) {
	seats := st.P.Units[u].Seats
	exahm := st.P.Units[u].Exahm
	seb := st.P.Units[u].Seb
	own := !st.P.Units[u].Foreign
	if old := st.SlotOf[u]; old >= 0 {
		st.slotSeats[old] -= seats
		if own {
			st.slotOwn[old] -= seats
		}
		if exahm {
			st.slotExahm[old] -= seats
			for _, t := range st.P.overrunTargets(u, old) {
				st.slotExahmOverrun[t] -= seats
			}
		}
		if seb {
			st.slotSeb[old] -= seats
		}
	}
	st.SlotOf[u] = s
	if s >= 0 {
		st.slotSeats[s] += seats
		if own {
			st.slotOwn[s] += seats
		}
		if exahm {
			st.slotExahm[s] += seats
			for _, t := range st.P.overrunTargets(u, s) {
				st.slotExahmOverrun[t] += seats
			}
		}
		if seb {
			st.slotSeb[s] += seats
		}
	}
}

// seatUnitsInSlot counts the seat-consuming exams (Units[u].Seats > 0) currently placed in
// slot s. Used by the general-capacity check to tell a single over-cap exam (allowed, occupies
// the slot alone) from an over-cap COMBINATION (a violation). Only called for the rare
// over-cap slots during validation, so the O(units) scan is cheap.
func (st *State) seatUnitsInSlot(s int) int {
	n := 0
	for u := range st.P.Units {
		if st.SlotOf[u] == s && st.P.Units[u].Seats > 0 {
			n++
		}
	}
	return n
}

// initCost computes the running cost totals and per-student penalties from scratch;
// call once after the constructive start, before annealing.
func (st *State) initCost() {
	p := st.P
	st.spreadTotal = 0
	for si := range p.Students {
		ps := st.studentPenalty(si)
		st.pS[si] = ps
		st.spreadTotal += ps + p.W.WorstCase*ps*ps
	}
	st.attractTotal = 0
	for _, ap := range p.Attract {
		a, b := st.SlotOf[ap.A], st.SlotOf[ap.B]
		if a >= 0 && b >= 0 {
			st.attractTotal += p.attractWeight(ap) * p.farness(a, b)
		}
	}
	st.slotLoadTotal = 0
	st.tbauFillTotal = 0
	st.overflowTotal = 0
	for s := range p.Slots {
		if p.isAnchor(s) {
			continue // no planning slot: no load, no T-building
		}
		st.slotLoadTotal += p.loadPenalty(st.slotSeats[s])
		st.tbauFillTotal += p.tbauPenalty(s, st.slotExahm[s], st.slotSeb[s])
		st.overflowTotal += p.overflowPenalty(s, st.slotExahm[s], st.slotSeb[s])
	}
	st.holeTotal = 0
	for d := range p.days {
		st.holeTotal += p.W.Hole * float64(st.dayHoleCount(d))
	}
	st.timeTotal = 0
	for u := range p.Units {
		if s := st.SlotOf[u]; s >= 0 {
			st.timeTotal += p.timePenalty(u, s)
		}
	}
	st.initCorrectionCost()
	st.nUnplaced = 0
	st.nUnplacedExahm = 0
	for _, u := range p.movable {
		if st.SlotOf[u] < 0 {
			st.nUnplaced++
			if p.Units[u].Exahm {
				st.nUnplacedExahm++
			}
		}
	}
}

// studentPenalty is P_s: the sum over the student's placed pairs of weight * closeness.
func (st *State) studentPenalty(si int) float64 {
	p := st.P
	var ps float64
	for _, pr := range p.Students[si].Pairs {
		a, b := st.SlotOf[pr.A], st.SlotOf[pr.B]
		if a < 0 || b < 0 || a == b {
			continue
		}
		c := p.closeness(a, b)
		if pr.CrossLoc && p.dayOfSlot[a] == p.dayOfSlot[b] {
			c += p.W.CrossCampus // different campuses on the same day: no travel time
		}
		ps += pr.Weight * c
	}
	return ps
}

// dayHoleCount counts the interior holes of day group d: slots without any of OUR exams
// that lie between the first and the last own-occupied slot of that day. Occupancy is
// measured in own seats (slotOwn), so a slot holding only foreign / not-planned-by-me
// exams counts as free — for our invigilation planning it is. A day whose free slots are
// all at the edges (or that is fully packed / fully empty) has 0 — good for invigilation.
func (st *State) dayHoleCount(d int) int {
	slots := st.P.days[d]
	first, last := -1, -1
	for i, s := range slots {
		if st.slotOwn[s] > 0 {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return 0
	}
	holes := 0
	for i := first + 1; i < last; i++ {
		if st.slotOwn[slots[i]] == 0 {
			holes++
		}
	}
	return holes
}

// holeOfDays is the weighted interior-hole penalty summed over the (at most two) given
// day groups; -1 entries and duplicates are ignored.
func (st *State) holeOfDays(d1, d2 int) float64 {
	if st.P.W.Hole == 0 {
		return 0
	}
	total := 0
	if d1 >= 0 {
		total += st.dayHoleCount(d1)
	}
	if d2 >= 0 && d2 != d1 {
		total += st.dayHoleCount(d2)
	}
	return st.P.W.Hole * float64(total)
}

// attractOfUnit is the attract cost contributed by unit u's attract pairs.
func (st *State) attractOfUnit(u int) float64 {
	if st.SlotOf[u] < 0 {
		return 0
	}
	p := st.P
	var c float64
	for _, ar := range p.unitAttract[u] {
		if so := st.SlotOf[ar.other]; so >= 0 {
			c += ar.weight * p.farness(st.SlotOf[u], so)
		}
	}
	return c
}

// moveUnit moves unit u to newSlot (!= its current slot), maintaining all cost totals
// incrementally, and returns an undo closure. The caller guarantees hard-feasibility.
func (st *State) moveUnit(u, newSlot int) func() {
	p := st.P
	old := st.SlotOf[u]
	affected := p.unitStudents[u]

	savedPS := make([]float64, len(affected))
	for i, s := range affected {
		savedPS[i] = st.pS[s]
	}
	savedSpread := st.spreadTotal
	savedAttract := st.attractTotal
	savedLoad := st.slotLoadTotal
	savedFill := st.tbauFillTotal
	savedHole := st.holeTotal
	savedTime := st.timeTotal
	savedUnplaced := st.nUnplaced
	savedOverflow := st.overflowTotal
	savedUnplacedExahm := st.nUnplacedExahm

	// start-time avoidance delta: depends only on the moved unit's slot (and its seats)
	st.timeTotal += p.timePenalty(u, newSlot) - p.timePenalty(u, old)
	undoCorrection := st.moveCorrection(u, old, newSlot)

	// slot-load + T-building-fill deltas over the (at most two) touched slots
	loadBefore, fillBefore, overBefore := 0.0, 0.0, 0.0
	if old >= 0 {
		loadBefore += p.loadPenalty(st.slotSeats[old])
		fillBefore += p.tbauPenalty(old, st.slotExahm[old], st.slotSeb[old])
		overBefore += p.overflowPenalty(old, st.slotExahm[old], st.slotSeb[old])
	}
	if newSlot >= 0 {
		loadBefore += p.loadPenalty(st.slotSeats[newSlot])
		fillBefore += p.tbauPenalty(newSlot, st.slotExahm[newSlot], st.slotSeb[newSlot])
		overBefore += p.overflowPenalty(newSlot, st.slotExahm[newSlot], st.slotSeb[newSlot])
	}
	oldAttractU := st.attractOfUnit(u)
	// interior-hole delta over the (at most two) days whose occupancy this move changes
	dOld, dNew := -1, -1
	if old >= 0 {
		dOld = p.dayOfSlot[old]
	}
	if newSlot >= 0 {
		dNew = p.dayOfSlot[newSlot]
	}
	holeBefore := st.holeOfDays(dOld, dNew)

	st.setPhysical(u, newSlot)

	loadAfter, fillAfter, overAfter := 0.0, 0.0, 0.0
	if old >= 0 {
		loadAfter += p.loadPenalty(st.slotSeats[old])
		fillAfter += p.tbauPenalty(old, st.slotExahm[old], st.slotSeb[old])
		overAfter += p.overflowPenalty(old, st.slotExahm[old], st.slotSeb[old])
	}
	if newSlot >= 0 {
		loadAfter += p.loadPenalty(st.slotSeats[newSlot])
		fillAfter += p.tbauPenalty(newSlot, st.slotExahm[newSlot], st.slotSeb[newSlot])
		overAfter += p.overflowPenalty(newSlot, st.slotExahm[newSlot], st.slotSeb[newSlot])
	}
	st.slotLoadTotal += loadAfter - loadBefore
	st.tbauFillTotal += fillAfter - fillBefore
	st.overflowTotal += overAfter - overBefore
	st.holeTotal += st.holeOfDays(dOld, dNew) - holeBefore
	st.attractTotal += st.attractOfUnit(u) - oldAttractU
	exahmDelta := 0
	if p.Units[u].Exahm {
		exahmDelta = 1
	}
	if old < 0 && newSlot >= 0 {
		st.nUnplaced--
		st.nUnplacedExahm -= exahmDelta
	} else if old >= 0 && newSlot < 0 {
		st.nUnplaced++
		st.nUnplacedExahm += exahmDelta
	}
	for _, s := range affected {
		st.recomputeStudentSpread(s)
	}

	return func() {
		st.setPhysical(u, old)
		for i, s := range affected {
			st.pS[s] = savedPS[i]
		}
		st.spreadTotal = savedSpread
		st.attractTotal = savedAttract
		st.slotLoadTotal = savedLoad
		st.tbauFillTotal = savedFill
		st.holeTotal = savedHole
		st.timeTotal = savedTime
		st.nUnplaced = savedUnplaced
		st.overflowTotal = savedOverflow
		st.nUnplacedExahm = savedUnplacedExahm
		undoCorrection()
	}
}

// recomputeStudentSpread recomputes P_s for one student and updates spreadTotal.
func (st *State) recomputeStudentSpread(si int) {
	p := st.P
	newPS := st.studentPenalty(si)
	old := st.pS[si]
	st.spreadTotal += (newPS + p.W.WorstCase*newPS*newPS) - (old + p.W.WorstCase*old*old)
	st.pS[si] = newPS
}

// feasible reports whether unit u may occupy slot s given the current assignment
// (u assumed currently NOT in s): domain, no hard-conflict unit already there, and
// EXaHM / total seat capacity.
func (st *State) feasible(u, s int) bool {
	p := st.P
	if !p.allows(u, s) {
		return false
	}
	// no conflict partner may overlap u in time (same start, or too little gap between
	// them incl. NTA) — subsumes the former same-slot and NTA-overrun constraints.
	for v := range p.hardConf[u] {
		if sv := st.SlotOf[v]; sv >= 0 && p.overlaps(u, s, v, sv) {
			return false
		}
	}
	seats := p.Units[u].Seats
	// General per-slot seat cap (MaxSeatsPerSlot): a SINGLE exam (or sameSlot unit) is never
	// blocked by it — every exam must be schedulable, even with more registrations than the
	// cap (it then occupies its slot alone). The cap only limits COMBINING exams: u may join
	// a slot that already holds seats of ours only if the combined total stays within the cap.
	// slotSeats counts only our seats (foreign obstacles are 0), so slotSeats == 0 means u
	// would be the sole seat-consuming exam and is admitted at any size.
	if cap := p.Slots[s].Seats; cap > 0 && st.slotSeats[s] > 0 && st.slotSeats[s]+seats > cap {
		return false
	}
	// EXaHM exams may only go where enough EXaHM seats are booked; 0 booked means
	// "not an EXaHM slot" (forbidden), unlike the global seat cap where 0 = unknown. The
	// booked seats also have to cover any exam overrunning into s (slotExahmOverrun) and,
	// if u has an extended Nachlauf, the later slots u itself keeps its rooms occupied into.
	if p.Units[u].Exahm {
		if st.slotExahm[s]+st.slotExahmOverrun[s]+seats > p.Slots[s].ExahmSeats {
			return false
		}
		// A later slot only limits u while an EXaHM exam sits there: its booked seats are
		// what those exams and u compete for. With nobody there, there is nothing to compete
		// for -- that u's own rooms are booked for its whole window (Nachlauf included) is
		// decided by the booking-window gate when the problem is built, not here. Without
		// this distinction an exam with an extended Nachlauf could only be placed where the
		// NEXT start time is booked as well, and nowhere if the booking ends with its own
		// Nachlauf -- while the same exam, locked to that time, was accepted.
		for _, t := range p.overrunTargets(u, s) {
			if st.slotExahm[t] > 0 && st.slotExahm[t]+st.slotExahmOverrun[t]+seats > p.Slots[t].ExahmSeats {
				return false
			}
		}
	}
	// Shared T-building pool: EXaHM and SEB sit in the same booked rooms, so what one kind
	// takes is gone for the other, and the SEB seats that no longer fit must still find a
	// place in the R-building labs.
	if p.sharedTbau && (p.Units[u].Exahm || p.Units[u].Seb) {
		e, sb := st.slotExahm[s]+st.slotExahmOverrun[s], st.slotSeb[s]
		if p.Units[u].Exahm {
			e += seats
		}
		if p.Units[u].Seb {
			sb += seats
		}
		if !p.sebOverflowOK(s, e, sb) {
			return false
		}
		if p.Units[u].Exahm {
			for _, t := range p.overrunTargets(u, s) {
				if !p.sebOverflowOK(t, st.slotExahm[t]+st.slotExahmOverrun[t]+seats, st.slotSeb[t]) {
					return false
				}
			}
		}
	}
	return true
}

// canSwap reports whether units u and v may exchange their slots without a hard
// violation (excluding each other from the conflict/capacity checks).
func (st *State) canSwap(u, v int) bool {
	p := st.P
	su, sv := st.SlotOf[u], st.SlotOf[v]
	if su < 0 || sv < 0 || su == sv {
		return false
	}
	if !p.allows(u, sv) || !p.allows(v, su) {
		return false
	}
	// after the swap u sits in sv and v in su: no conflict partner may overlap them in
	// time (subsumes the former same-slot and NTA-overrun swap checks).
	for w := range p.hardConf[u] {
		if w != v {
			if sw := st.SlotOf[w]; sw >= 0 && p.overlaps(u, sv, w, sw) {
				return false
			}
		}
	}
	for w := range p.hardConf[v] {
		if w != u {
			if sw := st.SlotOf[w]; sw >= 0 && p.overlaps(v, su, w, sw) {
				return false
			}
		}
	}
	// General per-slot seat cap only limits COMBINING exams (see feasible): a slot that ends
	// up with a single seat-consuming exam is exempt at any size. A swap keeps each slot's
	// exam count, so the destination stays single-exam iff the unit leaving was its only
	// seat-consumer (slotSeats == that unit's seats; foreign obstacles contribute 0).
	su2 := st.slotSeats[sv] - p.Units[v].Seats + p.Units[u].Seats
	if cap := p.Slots[sv].Seats; cap > 0 && st.slotSeats[sv] != p.Units[v].Seats && su2 > cap {
		return false
	}
	sv2 := st.slotSeats[su] - p.Units[u].Seats + p.Units[v].Seats
	if cap := p.Slots[su].Seats; cap > 0 && st.slotSeats[su] != p.Units[u].Seats && sv2 > cap {
		return false
	}
	// Swapping a unit whose extended Nachlauf overruns into other slots would have to move
	// its overrun contribution as well; that bookkeeping is skipped for so rare a case (the
	// fully overrun-aware relocate move still explores these units). Empty for all units on
	// the ordinary turnaround, so default plans keep exploring every swap.
	if p.mayOverrun(u) || p.mayOverrun(v) {
		return false
	}
	if p.Units[u].Exahm && st.slotExahm[sv]+st.slotExahmOverrun[sv]-boolSeats(p, v)+p.Units[u].Seats > p.Slots[sv].ExahmSeats {
		return false
	}
	if p.Units[v].Exahm && st.slotExahm[su]+st.slotExahmOverrun[su]-boolSeats(p, u)+p.Units[v].Seats > p.Slots[su].ExahmSeats {
		return false
	}
	if p.sharedTbau {
		// after the swap: u in sv, v in su
		if !p.sebOverflowOK(sv, st.slotExahm[sv]+st.slotExahmOverrun[sv]-boolSeats(p, v)+boolSeats(p, u), st.slotSeb[sv]-sebSeats(p, v)+sebSeats(p, u)) {
			return false
		}
		if !p.sebOverflowOK(su, st.slotExahm[su]+st.slotExahmOverrun[su]-boolSeats(p, u)+boolSeats(p, v), st.slotSeb[su]-sebSeats(p, u)+sebSeats(p, v)) {
			return false
		}
	}
	return true
}

// sebSeats returns a unit's seats if it is a SEB exam, else 0 (its contribution to slotSeb).
func sebSeats(p *Problem, u int) int {
	if p.Units[u].Seb {
		return p.Units[u].Seats
	}
	return 0
}

// mayOverrun reports whether unit u has an extended Nachlauf that overruns into a later
// slot in at least one placement (i.e. carries overrun targets). False for every unit on
// the ordinary turnaround.
func (p *Problem) mayOverrun(u int) bool {
	return p.overrun != nil && p.overrun[u] != nil
}

// boolSeats returns a unit's seats if it is an EXaHM exam, else 0 (its contribution
// to slotExahm).
func boolSeats(p *Problem, u int) int {
	if p.Units[u].Exahm {
		return p.Units[u].Seats
	}
	return 0
}

// Propose applies a random hard-feasible move (relocate 70%, swap 30%) and returns
// its undo, or nil to skip this step.
func (st *State) Propose(rng *rand.Rand) func() {
	if len(st.P.movable) == 0 || len(st.P.Slots) == 0 {
		return nil
	}
	if st.nUnplacedExahm > 0 && rng.Float64() < 0.2 {
		return st.proposeEject(rng)
	}
	if rng.Float64() < 0.7 || len(st.P.movable) < 2 {
		u := st.P.movable[rng.Intn(len(st.P.movable))]
		s := rng.Intn(len(st.P.Slots))
		if s == st.SlotOf[u] || !st.feasible(u, s) {
			return nil
		}
		return st.moveUnit(u, s)
	}
	u := st.P.movable[rng.Intn(len(st.P.movable))]
	v := st.P.movable[rng.Intn(len(st.P.movable))]
	if u == v || !st.canSwap(u, v) {
		return nil
	}
	su, sv := st.SlotOf[u], st.SlotOf[v]
	undoU := st.moveUnit(u, sv)
	undoV := st.moveUnit(v, su)
	return func() {
		undoV()
		undoU()
	}
}

// proposeEject tries to place an unplaced EXaHM unit by taking movable SEB units out of
// its way: first those that share students with it at the chosen time, then SEB units of
// that slot until the seats fit. Relocate and swap never unplace anything, so without
// this move a SEB exam the greedy start put down first blocks the EXaHM exam for good --
// although SEB could also sit in the R-building and EXaHM cannot. The ejected units are
// left unplaced for the ordinary relocate move to put somewhere else; whether the trade is
// kept is the annealing's decision (an unplaced EXaHM unit costs more than a SEB one).
func (st *State) proposeEject(rng *rand.Rand) func() {
	p := st.P
	var cand []int
	for _, u := range p.movable {
		if st.SlotOf[u] < 0 && p.Units[u].Exahm {
			cand = append(cand, u)
		}
	}
	if len(cand) == 0 {
		return nil
	}
	u := cand[rng.Intn(len(cand))]
	s := rng.Intn(len(p.Slots))
	if !p.allows(u, s) {
		return nil
	}
	var undos []func()
	undoAll := func() {
		for i := len(undos) - 1; i >= 0; i-- {
			undos[i]()
		}
	}
	ejectable := func(v int) bool {
		return !p.Units[v].Fixed && !p.Units[v].Exahm && p.Units[v].Seb && st.SlotOf[v] >= 0
	}
	for _, v := range p.hardConfSorted[u] {
		sv := st.SlotOf[v]
		if sv < 0 || !p.overlaps(u, s, v, sv) {
			continue
		}
		if !ejectable(v) {
			undoAll()
			return nil
		}
		undos = append(undos, st.moveUnit(v, -1))
	}
	for !st.feasible(u, s) {
		victim := -1
		for _, v := range p.movable {
			if ejectable(v) && st.SlotOf[v] == s && (victim < 0 || p.Units[v].Seats < p.Units[victim].Seats) {
				victim = v
			}
		}
		if victim < 0 {
			undoAll()
			return nil
		}
		undos = append(undos, st.moveUnit(victim, -1))
	}
	undos = append(undos, st.moveUnit(u, s))
	return undoAll
}

// Cost is the maintained total soft objective (O(1)).
func (st *State) Cost() float64 {
	return st.spreadTotal + st.attractTotal + st.slotLoadTotal + st.tbauFillTotal + st.overflowTotal + st.holeTotal + st.timeTotal +
		st.corrEndTotal + st.corrPairTotal +
		st.P.W.Unplaced*float64(st.nUnplaced) + st.P.W.UnplacedExahm*float64(st.nUnplacedExahm)
}

func (st *State) Snapshot() any {
	return snapshot{
		slotOf: cp(st.SlotOf), slotSeats: cp(st.slotSeats), slotOwn: cp(st.slotOwn), slotExahm: cp(st.slotExahm), slotSeb: cp(st.slotSeb), slotExahmOverrun: cp(st.slotExahmOverrun),
		pS: cpF(st.pS), spread: st.spreadTotal, attract: st.attractTotal, load: st.slotLoadTotal, fill: st.tbauFillTotal, hole: st.holeTotal, time: st.timeTotal, nUnplaced: st.nUnplaced,
		overflow: st.overflowTotal, nUnplacedExahm: st.nUnplacedExahm,
		examerSum: cpF(st.examerSum), examerSq: cpF(st.examerSq), corrEnd: st.corrEndTotal, corrPair: st.corrPairTotal,
	}
}

func (st *State) Restore(a any) {
	sn := a.(snapshot)
	copy(st.SlotOf, sn.slotOf)
	copy(st.slotSeats, sn.slotSeats)
	copy(st.slotOwn, sn.slotOwn)
	copy(st.slotExahm, sn.slotExahm)
	copy(st.slotSeb, sn.slotSeb)
	copy(st.slotExahmOverrun, sn.slotExahmOverrun)
	copy(st.pS, sn.pS)
	st.spreadTotal = sn.spread
	st.attractTotal = sn.attract
	st.slotLoadTotal = sn.load
	st.tbauFillTotal = sn.fill
	st.holeTotal = sn.hole
	st.timeTotal = sn.time
	st.nUnplaced = sn.nUnplaced
	st.overflowTotal = sn.overflow
	st.nUnplacedExahm = sn.nUnplacedExahm
	copy(st.examerSum, sn.examerSum)
	copy(st.examerSq, sn.examerSq)
	st.corrEndTotal = sn.corrEnd
	st.corrPairTotal = sn.corrPair
}

type snapshot struct {
	slotOf, slotSeats, slotOwn, slotExahm, slotSeb, slotExahmOverrun []int
	pS                                                               []float64
	spread, attract, load, fill, hole, time, overflow                float64
	nUnplaced, nUnplacedExahm                                        int
	examerSum, examerSq                                              []float64
	corrEnd, corrPair                                                float64
}

func cp(s []int) []int {
	out := make([]int, len(s))
	copy(out, s)
	return out
}

func cpF(s []float64) []float64 {
	out := make([]float64, len(s))
	copy(out, s)
	return out
}

// Converged reports whether every movable unit is placed (the schedule is complete).
func (st *State) Converged() bool {
	return st.nUnplaced == 0
}

func (st *State) Detail() string {
	if st.nUnplaced > 0 {
		return fmt.Sprintf("%d Prüfungen noch ungeplant", st.nUnplaced)
	}
	return "alle Prüfungen geplant"
}

func (st *State) unplacedCount() int {
	n := 0
	for _, u := range st.P.movable {
		if st.SlotOf[u] < 0 {
			n++
		}
	}
	return n
}

// --- full-recompute soft cost terms (for the reporting Registry; the annealing loop
// uses the incrementally maintained totals above) ---

func spreadCost(st *State) (float64, []optimize.Violation) {
	p := st.P
	var total float64
	for si := range p.Students {
		ps := st.studentPenalty(si)
		total += ps + p.W.WorstCase*ps*ps
	}
	return total, nil
}

// attractCost is the full attract cost over all pairs (both kinds) — the reference for
// the incrementally maintained attractTotal.
func attractCost(st *State) (float64, []optimize.Violation) {
	small, _ := attractCostOf(st, AttractSmallExamer)
	section, vs := attractCostOf(st, AttractSection)
	return small + section, vs
}

// attractCostOf is the attract cost of the pairs of one kind. For parallel sections it
// also reports every pair that did not end up in the same slot.
func attractCostOf(st *State, kind AttractKind) (float64, []optimize.Violation) {
	p := st.P
	var total float64
	var vs []optimize.Violation
	for _, ap := range p.Attract {
		if ap.Kind != kind {
			continue
		}
		a, b := st.SlotOf[ap.A], st.SlotOf[ap.B]
		if a < 0 || b < 0 {
			continue
		}
		c := p.attractWeight(ap) * p.farness(a, b)
		total += c
		if kind == AttractSection && a != b {
			refs := append(append([]int{}, p.Units[ap.A].Ancodes...), p.Units[ap.B].Ancodes...)
			msg := "Parallelzüge nicht zur selben Zeit"
			if p.dayOfSlot[a] != p.dayOfSlot[b] {
				msg = "Parallelzüge an verschiedenen Tagen"
			}
			vs = append(vs, optimize.Violation{Constraint: "parallel-sections", Message: msg, Refs: refs, Penalty: c})
		}
	}
	return total, vs
}

func slotLoadCost(st *State) (float64, []optimize.Violation) {
	p := st.P
	var total float64
	for s := range p.Slots {
		if p.isAnchor(s) {
			continue
		}
		total += p.loadPenalty(st.slotSeats[s])
	}
	return total, nil
}

// TbauUsage reports how many of the booked T-building EXaHM/SEB seats are used (capped
// at the booking; SEB overflow to R-rooms does not count).
func (st *State) TbauUsage() (bookedExahm, usedExahm, bookedSeb, usedSeb int) {
	for s := range st.P.Slots {
		be, bs := st.P.Slots[s].ExahmSeats, st.P.Slots[s].SebSeats
		bookedExahm += be
		bookedSeb += bs
		usedExahm += minInt(st.slotExahm[s], be)
		usedSeb += minInt(st.slotSeb[s], bs)
	}
	return
}

// SlotUsage is what the EXaHM/SEB exams of one slot take: EXaHM seats (including those of
// earlier exams still holding their rooms), SEB seats inside the usable booked T-building
// seats, SEB seats taken from the T-building reserve (a small overflow, see
// Problem.SebRbau) and SEB seats that overflow into the R-building. Uncapped, so an
// over-booked slot shows.
type SlotUsage struct {
	Exahm, SebTbau, SebReserve, SebRbau int
}

// SlotUsage returns the usage of slot s under the capacity model of the problem.
func (st *State) SlotUsage(s int) SlotUsage {
	e := st.slotExahm[s] + st.slotExahmOverrun[s]
	over := st.P.SebOverflow(s, e, st.slotSeb[s])
	rbau := st.P.SebRbau(s, e, st.slotSeb[s])
	return SlotUsage{Exahm: e, SebTbau: st.slotSeb[s] - over, SebReserve: over - rbau, SebRbau: rbau}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func tbauFillCost(st *State) (float64, []optimize.Violation) {
	p := st.P
	var total float64
	for s := range p.Slots {
		if p.isAnchor(s) {
			continue
		}
		total += p.tbauPenalty(s, st.slotExahm[s], st.slotSeb[s])
	}
	return total, nil
}

// overflowCost sums the R-building overflow penalty over all slots (EXaHM/SEB seats placed
// beyond the slot's booked T-building capacity) and reports each offending slot.
func overflowCost(st *State) (float64, []optimize.Violation) {
	p := st.P
	var total float64
	var vs []optimize.Violation
	for s := range p.Slots {
		if p.isAnchor(s) {
			continue
		}
		c := p.overflowPenalty(s, st.slotExahm[s], st.slotSeb[s])
		if c > 0 {
			total += c
			msg := "EXaHM/SEB-Prüfung außerhalb der gebuchten T-Bau-Kapazität (R-Bau-Überlauf)"
			if st.slotExahm[s] <= p.Slots[s].ExahmSeats && p.SebRbau(s, st.slotExahm[s], st.slotSeb[s]) == 0 {
				msg = "SEB-Prüfung nutzt Plätze aus der T-Bau-Reserve (kleiner Überlauf, kein R-Bau nötig)"
			}
			vs = append(vs, optimize.Violation{Constraint: "tbau-overflow", Message: msg, Refs: p.slotDayRef(s)})
		}
	}
	return total, vs
}

// holeCost sums the interior-hole penalty over all days and reports each offending slot
// (an empty slot with occupied slots both before and after it on the same day).
func holeCost(st *State) (float64, []optimize.Violation) {
	p := st.P
	var total float64
	var vs []optimize.Violation
	for d := range p.days {
		slots := p.days[d]
		first, last := -1, -1
		for i, s := range slots {
			if st.slotOwn[s] > 0 {
				if first < 0 {
					first = i
				}
				last = i
			}
		}
		if first < 0 {
			continue
		}
		for i := first + 1; i < last; i++ {
			if st.slotOwn[slots[i]] == 0 {
				total += p.W.Hole
				vs = append(vs, optimize.Violation{Constraint: "slot-hole", Message: "leere Startzeit zwischen belegten Startzeiten desselben Tages",
					Refs: p.slotDayRef(slots[i])})
			}
		}
	}
	return total, vs
}

// timeOfDayCost sums the start-time avoidance penalty over all placed units and reports a
// violation for each unit that genuinely sits OUTSIDE the semester window (a deliberate
// SOFT-mode deviation). The mild in-window summer gradient contributes to the cost but is
// not reported as a violation (it is a preference, not a breach).
func timeOfDayCost(st *State) (float64, []optimize.Violation) {
	p := st.P
	if p.W.TimeOfDay == 0 {
		return 0, nil
	}
	var total float64
	var vs []optimize.Violation
	for u := range p.Units {
		s := st.SlotOf[u]
		if s < 0 {
			continue
		}
		c := p.timePenalty(u, s)
		if c <= 0 {
			continue
		}
		total += c
		if p.outsideWindow(s) {
			vs = append(vs, optimize.Violation{Constraint: "time-of-day", Message: p.windowBreachMessage(), Refs: p.slotDayRef(s)})
		}
	}
	return total, vs
}

func unplacedCost(st *State) (float64, []optimize.Violation) {
	n := st.unplacedCount()
	var vs []optimize.Violation
	if n > 0 {
		vs = append(vs, optimize.Violation{Constraint: "placement", Message: fmt.Sprintf("%d Prüfungen ohne Termin", n)})
	}
	return st.P.W.Unplaced * float64(n), vs
}
