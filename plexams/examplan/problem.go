// Package examplan generates the exam schedule (Terminplan): it assigns every exam
// (unit) to a time slot on top of the generic simulated-annealing core in
// plexams/optimize. It is deliberately DB-agnostic — the caller builds a *Problem
// from the domain data and maps the resulting slot assignment back to plan entries.
//
// The primary objective is to spread each student's exams as far apart as possible.
// Hard constraints: fixed placements stay put, a student never has two exams in the
// same slot (unless the pair is declared shareable), per-slot EXaHM and total seat
// capacities. Soft objective (weighted): the spread (sum over students + a convex
// worst-case term so no single student gets a bad schedule), "attract" pairs that
// should sit together (parallel sections / small exams of the same examer), and a
// slot-load term keeping the seats/rooms per slot moderate.
package examplan

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// SlotRef identifies a candidate placement in the exam period purely by its absolute
// start time. Temporal distance (same calendar day, directly-consecutive, weekend gaps)
// is derived from Start alone — the solver carries no day/slot ordinals; NewProblem
// precomputes the day grouping and within-day position from these times.
type SlotRef struct {
	Start time.Time
}

// Slot is a candidate slot with its capacities. Seats/ExahmSeats of 0 mean "no
// limit known" and are not enforced.
type Slot struct {
	SlotRef
	Seats      int // total room seats available this slot (global capacity)
	ExahmSeats int // booked (T-building) EXaHM seats this slot
	SebSeats   int // booked (T-building) SEB seats this slot
	// TbauSeats is the PHYSICAL number of usable booked T-building seats this slot, every
	// room counted once. A room that is both EXaHM- and SEB-capable is contained in
	// ExahmSeats AND SebSeats, so those two overlap by ExahmSeats+SebSeats-TbauSeats. Only
	// read when the problem runs with the shared pool (SetSharedTbau).
	TbauSeats int
	// BorrowSeats is the number of SEB seats this slot may take from the T-building
	// reserve (the seats kept free for broken computers) when that keeps the SEB exams out
	// of the R-building altogether. 0 = the reserve is never touched. Shared pool only;
	// see SebRbau.
	BorrowSeats int
	// Anchor marks a start time that exists only to carry a fixed exam of another faculty
	// at an off-grid time (e.g. 10:30 or 13:30). Only fixed units sit there; a movable unit
	// never may (see allows). It is not a planning slot: no seat load, no holes, no
	// position in its day. What it adds is distance: the conflicts of its exam count for
	// same-day and directly-consecutive placements like those of any other exam.
	Anchor bool
}

// Unit is one schedulable item. A "same slot" group is pre-merged into a single Unit
// (its Ancodes then holds all members). Fixed units (locked / external /
// notPlannedByMe) keep FixedSlot and are never moved.
type Unit struct {
	ID      int   // representative ancode
	Ancodes []int // all ancodes in this (same-slot) unit
	Seats   int   // students to seat this slot (sum over members)
	Exahm   bool
	Seb     bool
	Examer  int // main examer id, for same-examer clustering (0 = unknown)
	// Grading lists who grades how many of the unit's seats: one entry per member exam
	// (main examer, registrations). A same-slot group of two examers' exams is two
	// grading loads, not one. Empty = a single load {Examer, Seats}. Used by the
	// correction-load terms.
	Grading []Grading
	Module  string // for section clustering
	Program string

	Allowed   []int // allowed slot indices; empty = all slots allowed
	Fixed     bool
	FixedSlot int
	// StartSlot is the warm-start slot (this exam's current plan entry), -1 if none.
	// Used only when solving with warmStart to begin from the existing plan.
	StartSlot int
	// Location is the exam's campus (empty = default). Exams at different campuses need
	// travel time, so a same-day pair across campuses is penalized extra.
	Location string
	// Foreign: planned by another faculty (external / notPlannedByMe). A conflict
	// between two Foreign exams is neither optimizable nor our problem, so it is left
	// out of the objective and the diagnostics; our own fixed (pre-planned) exams are
	// NOT Foreign.
	Foreign bool

	allowedSet map[int]bool
}

// Grading is one examer's correction load within a unit.
type Grading struct {
	Examer int // main examer id (0 = unknown)
	Seats  int
}

// Pair is a conflict between two of a student's units (A<B), already weighted by the
// shared-student contribution and any per-student repeat discount. Pairs a student
// may legitimately never sit together (canShareSlot) are omitted at build time.
type Pair struct {
	A, B   int
	Weight float64
	// CrossLoc: the two exams are at different campuses (extra travel-gap penalty when
	// they end up on the same day).
	CrossLoc bool
}

// Student is one student's conflicting unit pairs, used for the spread objective.
type Student struct {
	ID    string
	Pairs []Pair
}

// AttractKind says why two units attract each other; it selects the weight that scales
// the pair's distance (Weights.Section or Weights.Attract).
type AttractKind int

const (
	// AttractSmallExamer: small exams of the same examer (a mild tie-breaker, Weights.Attract).
	AttractSmallExamer AttractKind = iota
	// AttractSection: parallel sections (Züge) of the same exam — same module in the same
	// program. They should run at the same time (Weights.Section).
	AttractSection
)

// AttractPair are two units that should sit close (ideally same slot): parallel
// sections of the same module, or small exams of the same examer. Weight is a
// per-pair multiplier on top of the kind's weight.
type AttractPair struct {
	A, B   int
	Weight float64
	Kind   AttractKind
}

// Weights scale the soft objective. Placeholder values — to be calibrated against
// real data (Test26SS).
type Weights struct {
	Adjacent     float64 // same day, adjacent slot (very bad)
	SameDay      float64 // same day, non-adjacent
	DayFactor    float64 // different days: DayFactor / calendarDaysBetween
	WorstCase    float64 // convex per-student term: + WorstCase * P_s^2
	RepeatFactor float64 // multiplier applied (at build time) to repeat-tolerable pairs
	Attract      float64 // per distance rank for small same-examer exams (want them close)
	// Section is the per-distance-rank weight for parallel sections (Züge) of the same
	// exam: 0 in the same slot, Section per position apart on the same day, and at least
	// 6·Section on different days. Strong enough to beat a mild spread trade-off, but
	// below a student's directly-consecutive pair, so it stays a preference.
	Section       float64
	SlotLoad      float64 // convex penalty per seat over LoadThreshold in a slot
	LoadThreshold int     // soft seat threshold per slot
	Unplaced      float64 // penalty per unplaced unit (dominant)
	// UnplacedExahm is added on top of Unplaced for an unplaced EXaHM unit. EXaHM exams can
	// only sit in the booked T-building rooms while SEB exams may also use R-building labs,
	// so when not everything fits the solver has to leave a SEB exam over, never an EXaHM
	// one. 0 = no preference (phase B).
	UnplacedExahm float64
	CrossCampus   float64 // extra penalty for a same-day student pair across campuses (travel gap)
	TbauFill      float64 // per unused booked T-building seat (EXaHM/SEB phase A: fill the rooms)
	// OverflowSeat penalizes, per seat, an EXaHM/SEB exam placed BEYOND the booked T-building
	// capacity of its slot (an R-building overflow). Being per-seat, it keeps large EXaHM/SEB
	// exams inside the bookings and lets only small ones overflow — and gives an otherwise
	// overflow-prone exam a gradient back toward the bookings (without it, an overflow costs
	// nothing, so its placement is arbitrary/seed-dependent). EXaHM/SEB phase A only; 0 = off.
	OverflowSeat float64
	Hole         float64 // per empty slot that lies between two occupied slots on the same day
	// TimeOfDay scales the start-time avoidance penalty: per seat, per hour a slot's start
	// time lies outside the wanted window (see Problem.TimeSeverity). 0 = off. The window
	// is semester-dependent (winter: avoid early starts; summer: avoid late starts) and is
	// baked into TimeSeverity by the caller, so the solver only needs the scalar weight.
	TimeOfDay float64
	// ClosenessFalloffMin selects how the same-day spread penalty depends on the time gap:
	//   0  = TIERED (default): the grid-equivalent step — Adjacent for a directly-
	//        consecutive start, SameDay otherwise. Reproduces the tuned behaviour exactly
	//        on the fixed start-time grid.
	//   >0 = CONTINUOUS: the penalty decays smoothly from Adjacent (gap → 0) to the SameDay
	//        floor with this time constant (minutes): SameDay + (Adjacent-SameDay)·e^(-gap/τ).
	//        Meaningful only with finer/free start times; the value is a calibration knob.
	// Across-day pairs always fall off with the real time gap (DayFactor·24/h) in both modes.
	ClosenessFalloffMin float64
	// CorrectionEnd scales the correction-end term: an own exam in the last
	// CorrectionEndDays exam days costs CorrectionEnd · seats^1.5 · ramp (ramp 1 on the last
	// day, 1/CorrectionEndDays on the first of them). 0 = off. See correction.go.
	CorrectionEnd float64
	// CorrectionEndDays is the number of exam days at the end of the period that count as
	// "late" for the correction-end term and the correction report. 0 = off.
	CorrectionEndDays int
	// CorrectionPair scales the correction-examer term: per examer, Σ over pairs of their
	// exams of seats_a·seats_b·late_a·late_b (late 0 on the first, 1 on the last exam day).
	// One exam at the end pulls the examer's other exams as early as possible. 0 = off.
	CorrectionPair float64
}

// DefaultWeights returns the calibrated weights (tuned against real data, Test26SS,
// 2026-07-02: Adjacent/SameDay high enough to push directly-consecutive to 0 and
// same-day exams down markedly, with a mild worst-case term protecting the least
// well-spread students). Ordered so the spread dominates and clustering / slot-load
// are tie-breakers; Unplaced dominates everything so the solver places all exams first.
func DefaultWeights() Weights {
	return Weights{
		Adjacent:      2500,
		SameDay:       900,
		DayFactor:     200,
		WorstCase:     0.05,
		RepeatFactor:  0.3,
		Attract:       50,
		Section:       400, // parallel sections: next start time 400, another day >= 2400
		SlotLoad:      2,   // even distribution over slots (deviation from ideal load)²
		LoadThreshold: 200,
		Unplaced:      1_000_000,
		CrossCampus:   3000,
		TbauFill:      0,    // off by default (Phase B); the EXaHM/SEB phase A sets it high
		OverflowSeat:  0,    // off by default (Phase B); the EXaHM/SEB phase A sets it high
		Hole:          1500, // an empty slot mid-day is bad for invigilation planning; drive it to the day edge (or fill it). Below Adjacent (2500) so it never creates a directly-consecutive pair just to close a hole; above SameDay (900) so it may accept a mild same-day proximity.
		TimeOfDay:     0,    // off by default; the caller sets it (and TimeSeverity) per semester
		// ClosenessFalloffMin 0 = tiered/grid-equivalent by default; set >0 (e.g. 120) to
		// switch the same-day spread cost to a continuous time-gap falloff for finer start
		// times (a calibration knob, tuned per semester against real data).
		ClosenessFalloffMin: 0,
		// Correction load, calibrated 2026-12-13 on the 2026-WS plan (three seeds, cold
		// runs): the student spread stays within seed noise, the per-examer pair score drops
		// by about a third. Two 100-seat exams of one examer on the last day cost
		// 3·100·100 = 30000; one 120-seat exam on the last day 3·120^1.5 ≈ 3900.
		CorrectionEnd:     3.0,
		CorrectionEndDays: 5,
		CorrectionPair:    3.0,
	}
}

// SetSharedTbau switches the T-building capacity to the shared (physical) pool: EXaHM and
// SEB exams of one slot compete for the same booked rooms (Slot.TbauSeats), EXaHM first,
// and SEB seats that do not fit overflow into the R-building labs -- of which there are
// only rbauSebSeats, so a larger overflow is a hard violation. Without this call the two
// kinds are counted against ExahmSeats and SebSeats independently and SEB is uncapped
// (the pre-2026-12 model, kept for phase B and for callers that have no room data).
func (p *Problem) SetSharedTbau(rbauSebSeats int) {
	p.sharedTbau = true
	p.rbauSebSeats = rbauSebSeats
}

// SharedTbau reports whether the shared T-building pool is active, and the R-building SEB
// overflow capacity that goes with it.
func (p *Problem) SharedTbau() (bool, int) { return p.sharedTbau, p.rbauSebSeats }

// SebTbauCap is the number of booked T-building seats left for SEB exams in a slot once
// exahmUsed EXaHM seats are taken. EXaHM fills the EXaHM-only rooms first and only then
// the rooms SEB could use as well. Without the shared pool it is simply SebSeats.
func (p *Problem) SebTbauCap(slotIdx, exahmUsed int) int {
	sl := p.Slots[slotIdx]
	if !p.sharedTbau {
		return sl.SebSeats
	}
	both := sl.ExahmSeats + sl.SebSeats - sl.TbauSeats
	if both < 0 {
		both = 0
	}
	if both > sl.SebSeats {
		both = sl.SebSeats
	}
	exahmOnly := sl.ExahmSeats - both
	inBoth := exahmUsed - exahmOnly
	if inBoth < 0 {
		inBoth = 0
	}
	if inBoth > both {
		inBoth = both
	}
	return sl.SebSeats - inBoth
}

// SebOverflow is the number of SEB seats of a slot that do not fit into the booked
// T-building rooms and therefore have to go to the R-building labs.
func (p *Problem) SebOverflow(slotIdx, exahmUsed, sebUsed int) int {
	if d := sebUsed - p.SebTbauCap(slotIdx, exahmUsed); d > 0 {
		return d
	}
	return 0
}

// SebRbau is the part of a slot's SEB overflow that really goes to the R-building labs.
// An overflow of up to Slot.BorrowSeats stays in the T-building and takes seats from the
// reserve instead: opening a second building (rooms, invigilators, an examiner in two
// places) for a handful of students costs more than a few reserve computers. All or
// nothing -- a larger overflow goes to the R-building completely, because once the labs
// are open anyway the reserve is better left alone.
func (p *Problem) SebRbau(slotIdx, exahmUsed, sebUsed int) int {
	over := p.SebOverflow(slotIdx, exahmUsed, sebUsed)
	if p.sharedTbau && over <= p.Slots[slotIdx].BorrowSeats {
		return 0
	}
	return over
}

// sebOverflowOK is the hard side of the shared pool: what a slot sends to the R-building
// labs must fit there. Always true without the shared pool.
func (p *Problem) sebOverflowOK(slotIdx, exahmUsed, sebUsed int) bool {
	if !p.sharedTbau {
		return true
	}
	return p.SebRbau(slotIdx, exahmUsed, sebUsed) <= p.rbauSebSeats
}

// tbauPenalty is the T-building fill penalty for a slot given the EXaHM/SEB seats
// currently placed there: unused booked seats (EXaHM + SEB) times TbauFill. Minimizing
// it fills the booked rooms; SEB overflow (used > booked) is allowed (goes to R-rooms).
func (p *Problem) tbauPenalty(slotIdx, exahmUsed, sebUsed int) float64 {
	if p.W.TbauFill == 0 {
		return 0
	}
	unused := 0
	if p.sharedTbau {
		// physical seats: a room both kinds can use is one room, not two
		e := exahmUsed
		if e > p.Slots[slotIdx].ExahmSeats {
			e = p.Slots[slotIdx].ExahmSeats
		}
		sb := sebUsed
		if c := p.SebTbauCap(slotIdx, exahmUsed); sb > c {
			sb = c
		}
		if d := p.Slots[slotIdx].TbauSeats - e - sb; d > 0 {
			unused = d
		}
		return p.W.TbauFill * float64(unused)
	}
	if d := p.Slots[slotIdx].ExahmSeats - exahmUsed; d > 0 {
		unused += d
	}
	if d := p.Slots[slotIdx].SebSeats - sebUsed; d > 0 {
		unused += d
	}
	return p.W.TbauFill * float64(unused)
}

// overflowPenalty is the R-building overflow penalty for a slot given the EXaHM/SEB seats
// placed there: seats used BEYOND the booked T-building capacity (EXaHM + SEB) times
// OverflowSeat. Per-seat, so a big exam overflowing costs more than a small one — keeping
// large EXaHM/SEB exams in the bookings and spilling only small ones to R-rooms. A seat
// taken from the reserve (SebRbau) costs the same as one in the R-building: the solver
// still looks for a start time where everything fits, and the reserve is only what
// happens to a small rest when there is none.
func (p *Problem) overflowPenalty(slotIdx, exahmUsed, sebUsed int) float64 {
	if p.W.OverflowSeat == 0 {
		return 0
	}
	over := 0
	if d := exahmUsed - p.Slots[slotIdx].ExahmSeats; d > 0 {
		over += d
	}
	over += p.SebOverflow(slotIdx, exahmUsed, sebUsed)
	return p.W.OverflowSeat * float64(over)
}

// TimeWindowMode is the semester behaviour of the start-time window, used only for the
// solver's violation messages (the numeric penalty comes from TimeSeverity).
type TimeWindowMode int

const (
	TimeWindowOff    TimeWindowMode = iota // no window
	TimeWindowWinter                       // exams must not start before the morning limit
	TimeWindowSummer                       // exams must not start after the afternoon limit
)

// SetTimeSeverity installs the per-slot start-time avoidance severity (see
// Problem.TimeSeverity). len(sev) must equal len(Slots); a shorter/nil slice or a zero
// W.TimeOfDay simply disables the penalty. Call before Solve.
func (p *Problem) SetTimeSeverity(sev []float64) {
	p.TimeSeverity = sev
}

// SetTimeWindow records the semester window (mode + morning/afternoon clock-minute limits)
// for the violation messages of the time-of-day soft constraint. Purely descriptive — the
// penalty itself is driven by TimeSeverity/W.TimeOfDay.
func (p *Problem) SetTimeWindow(mode TimeWindowMode, earliestMin, latestMin int) {
	p.timeMode = mode
	p.timeEarliestMin = earliestMin
	p.timeLatestMin = latestMin
}

// timeExempt reports whether unit u is exempt from the start-time window: EXaHM/SEB exams
// run in booked, climate-controlled T-building rooms, so they may sit outside the window.
func (p *Problem) timeExempt(u int) bool {
	return p.Units[u].Exahm || p.Units[u].Seb
}

// timePenalty is the start-time avoidance penalty for placing unit u into slot slotIdx:
// W.TimeOfDay * severity(slot) * u.seats, or 0 when u is exempt (EXaHM/SEB), unplaced
// (slotIdx < 0) or the term is off.
func (p *Problem) timePenalty(u, slotIdx int) float64 {
	if p.W.TimeOfDay == 0 || slotIdx < 0 || slotIdx >= len(p.TimeSeverity) || p.timeExempt(u) {
		return 0
	}
	return p.W.TimeOfDay * p.TimeSeverity[slotIdx] * float64(p.Units[u].Seats)
}

// windowBreachMessage is the violation text for an exam placed outside the semester window.
func (p *Problem) windowBreachMessage() string {
	switch p.timeMode {
	case TimeWindowWinter:
		return "Prüfung beginnt vor " + clockMinutes(p.timeEarliestMin)
	case TimeWindowSummer:
		return "Prüfung beginnt nach " + clockMinutes(p.timeLatestMin)
	}
	return "Prüfung außerhalb des erlaubten Zeitfensters"
}

// clockMinutes formats minutes-since-midnight as "HH:MM".
func clockMinutes(min int) string {
	return fmt.Sprintf("%02d:%02d", min/60, min%60)
}

// outsideWindow reports whether slot slotIdx's start time lies outside the semester window
// (winter: before the morning limit; summer: after the afternoon limit). Used to emit a
// precise violation only for a genuine window breach (SOFT mode), not for the mild summer
// gradient inside the window.
func (p *Problem) outsideWindow(slotIdx int) bool {
	if slotIdx < 0 || slotIdx >= len(p.Slots) {
		return false
	}
	startMin := p.Slots[slotIdx].Start.Hour()*60 + p.Slots[slotIdx].Start.Minute()
	switch p.timeMode {
	case TimeWindowWinter:
		return startMin < p.timeEarliestMin
	case TimeWindowSummer:
		return startMin > p.timeLatestMin
	}
	return false
}

// Problem is the immutable input to the solver.
type Problem struct {
	Slots    []Slot
	Units    []Unit
	Students []Student
	Attract  []AttractPair
	W        Weights

	// TimeSeverity is the per-slot start-time avoidance severity (index-aligned with
	// Slots): how far, in hours, the slot's start time lies outside the wanted window
	// (0 = inside / no penalty). Semester-dependent and set by the caller via
	// SetTimeSeverity; combined with W.TimeOfDay and a unit's seats into timePenalty.
	// nil (or W.TimeOfDay == 0) disables the term.
	TimeSeverity []float64
	// timeMode / timeEarliestMin / timeLatestMin describe the semester start-time window
	// for the violation messages only (winter: start ≥ earliest; summer: start ≤ latest).
	// Set via SetTimeWindow; the numeric penalty is driven by TimeSeverity.
	timeMode        TimeWindowMode
	timeEarliestMin int
	timeLatestMin   int

	// sharedTbau / rbauSebSeats: see SetSharedTbau.
	sharedTbau   bool
	rbauSebSeats int

	// derived
	movable        []int
	hardConf       []map[int]bool // unit -> units that must not overlap it in time
	hardConfSorted [][]int        // deterministic (sorted) view of hardConf for float sums
	// hardSep[u][v] = minimum minutes from u's start until v may start, i.e. u's occupied
	// time (its duration, extended for the worst shared student's NTA) plus the travel/
	// break buffer. Two conflicting exams must not overlap: v is only allowed at or after
	// u.start+hardSep[u][v], or u at or after v.start+hardSep[v][u]. Missing entry ⇒ the
	// minimal separation (same start time forbidden, any different time allowed). Set via
	// SetHardSeparations; on the fixed grid this reproduces the old same-slot + NTA-overrun
	// behaviour, but it is correct at any start-time granularity.
	hardSep []map[int]int
	// overrun[u][s] lists the slot indices an EXaHM unit u, placed at slot s, keeps its
	// (T-building) rooms occupied into — i.e. later slots whose exam window it reaches with
	// an extended Nachlauf. Those slots' booked EXaHM seats are then also consumed by u, so
	// the capacity check (feasible/canSwap) counts u against them too -- as long as an EXaHM
	// exam sits there; an empty later slot, booked or not, does not limit u. Empty for every
	// unit on the ordinary turnaround, so default plans are unaffected. Set via
	// SetOverrunTargets.
	overrun      []map[int][]int
	unitStudents [][]int        // unit -> student indices that have a pair with it
	unitAttract  [][]attractRef // unit -> its attract partners
	targetLoad   float64        // ideal seats per slot = total seats / number of slots
	// day grouping for the interior-hole and same-day penalties, derived purely from each
	// slot's absolute Start time (no slot-ordinal input): days[d] is the slot indices of
	// one calendar day, sorted chronologically; dayOfSlot maps a slot index back to its day
	// group, and slotDayPos to its 0-based position within that day (chronological). Two
	// slots are "directly consecutive" iff their positions differ by 1 — the granularity-
	// independent replacement for the former slot-ordinal ±1 test.
	days       [][]int
	dayOfSlot  []int
	slotDayPos []int
	// correction load (see correction.go): slotLate is 0 on the first and 1 on the last
	// exam day, slotEnd the ramp over the last W.CorrectionEndDays exam days, unitExamer the
	// grading loads of an own unit (examer index -1 = unknown examer; none for a foreign unit),
	// nExamers the number of examers.
	slotLate  []float64
	slotEnd   []float64
	unitLoads [][]gradingLoad
	nExamers  int
	// anchorGap is, for an anchor slot, the number of grid slots of its day that start
	// before it: the anchor sits in the gap between grid positions anchorGap-1 and
	// anchorGap. Unused (0) for grid slots.
	anchorGap []int
}

type attractRef struct {
	other  int
	weight float64 // effective weight (kind weight · pair multiplier)
}

// attractWeight is the effective weight of an attract pair: its multiplier times the
// weight of its kind.
func (p *Problem) attractWeight(ap AttractPair) float64 {
	if ap.Kind == AttractSection {
		return ap.Weight * p.W.Section
	}
	return ap.Weight * p.W.Attract
}

// NewProblem validates the input and precomputes derived structures.
func NewProblem(slots []Slot, units []Unit, students []Student, attract []AttractPair, w Weights) *Problem {
	p := &Problem{Slots: slots, Units: units, Students: students, Attract: attract, W: w}

	for i := range p.Units {
		u := &p.Units[i]
		if len(u.Allowed) > 0 {
			u.allowedSet = make(map[int]bool, len(u.Allowed))
			for _, s := range u.Allowed {
				u.allowedSet[s] = true
			}
		}
		if !u.Fixed {
			p.movable = append(p.movable, i)
		}
	}

	if n := p.gridSlotCount(); n > 0 {
		totalSeats := 0
		for i := range p.Units {
			if p.Units[i].Fixed && p.isAnchor(p.Units[i].FixedSlot) {
				continue // sits on an anchor, outside the slot load
			}
			totalSeats += p.Units[i].Seats
		}
		p.targetLoad = float64(totalSeats) / float64(n)
	}

	// units that must not share a slot: every counted student pair (canShareSlot pairs
	// are already omitted from Student.Pairs at build time).
	p.hardConf = make([]map[int]bool, len(p.Units))
	p.unitStudents = make([][]int, len(p.Units))
	for si := range p.Students {
		units := make(map[int]bool)
		for _, pr := range p.Students[si].Pairs {
			// two fixed exams can never be separated, so they need no same-slot veto
			// (this also keeps a pre-planned same-slot clash from blocking the write);
			// they still count in the diagnostics.
			if !p.Units[pr.A].Fixed || !p.Units[pr.B].Fixed {
				addConf(p.hardConf, pr.A, pr.B)
				addConf(p.hardConf, pr.B, pr.A)
			}
			units[pr.A] = true
			units[pr.B] = true
		}
		// each unit appears once in this student's set, so no duplicate student ids.
		for u := range units {
			p.unitStudents[u] = append(p.unitStudents[u], si)
		}
	}

	p.unitAttract = make([][]attractRef, len(p.Units))
	for _, ap := range p.Attract {
		w := p.attractWeight(ap)
		p.unitAttract[ap.A] = append(p.unitAttract[ap.A], attractRef{ap.B, w})
		p.unitAttract[ap.B] = append(p.unitAttract[ap.B], attractRef{ap.A, w})
	}

	// day grouping (for the interior-hole and same-day penalties): collect slot indices per
	// CALENDAR day derived from each slot's Start (no slot-ordinal input), each sorted
	// chronologically, days themselves in ascending date order.
	byDay := make(map[int][]int)
	dayKeys := make([]int, 0)
	for i := range p.Slots {
		if p.Slots[i].Anchor {
			continue // anchors are placed into their day below, without a position
		}
		d := dayKey(p.Slots[i].Start)
		if _, ok := byDay[d]; !ok {
			dayKeys = append(dayKeys, d)
		}
		byDay[d] = append(byDay[d], i)
	}
	sort.Ints(dayKeys)
	p.dayOfSlot = make([]int, len(p.Slots))
	p.slotDayPos = make([]int, len(p.Slots))
	p.days = make([][]int, 0, len(dayKeys))
	for di, d := range dayKeys {
		slots := byDay[d]
		sort.Slice(slots, func(a, b int) bool { return p.Slots[slots[a]].Start.Before(p.Slots[slots[b]].Start) })
		for pos, s := range slots {
			p.dayOfSlot[s] = di
			p.slotDayPos[s] = pos
		}
		p.days = append(p.days, slots)
	}
	// anchors: same day as the grid slots of their date (a date without grid slots gets
	// its own day number beyond p.days, shared by the anchors of that date), and the gap
	// between grid positions they fall into.
	p.anchorGap = make([]int, len(p.Slots))
	dayIdx := make(map[int]int, len(dayKeys))
	for di, d := range dayKeys {
		dayIdx[d] = di
	}
	extraDays := make(map[int]int)
	for i := range p.Slots {
		if !p.Slots[i].Anchor {
			continue
		}
		d := dayKey(p.Slots[i].Start)
		di, ok := dayIdx[d]
		if !ok {
			if di, ok = extraDays[d]; !ok {
				di = len(p.days) + len(extraDays)
				extraDays[d] = di
			}
			p.dayOfSlot[i] = di
			continue
		}
		p.dayOfSlot[i] = di
		gap := 0
		for _, g := range p.days[di] {
			if p.Slots[g].Start.Before(p.Slots[i].Start) {
				gap++
			}
		}
		p.anchorGap[i] = gap
	}

	p.sortHardConf()
	p.initCorrection()
	return p
}

// sortHardConf builds the deterministic (sorted) view of hardConf: iterating a Go map has
// random order, so summing floats over it (constructive addedCost) would make runs
// non-reproducible.
func (p *Problem) sortHardConf() {
	p.hardConfSorted = make([][]int, len(p.Units))
	for u := range p.hardConf {
		if len(p.hardConf[u]) == 0 {
			continue
		}
		lst := make([]int, 0, len(p.hardConf[u]))
		for v := range p.hardConf[u] {
			lst = append(lst, v)
		}
		sort.Ints(lst)
		p.hardConfSorted[u] = lst
	}
}

// AddHardConflicts makes further pairs of units hard conflicts although no student writes
// both, e.g. because one person is needed at both. Such a pair must not overlap in time
// (see SetHardSeparations for the distance) but costs nothing otherwise. Pairs of two
// fixed units are ignored, as for students.
func (p *Problem) AddHardConflicts(pairs [][2]int) {
	for _, pr := range pairs {
		u, v := pr[0], pr[1]
		if u < 0 || v < 0 || u >= len(p.Units) || v >= len(p.Units) || u == v {
			continue
		}
		if p.Units[u].Fixed && p.Units[v].Fixed {
			continue
		}
		addConf(p.hardConf, u, v)
		addConf(p.hardConf, v, u)
	}
	p.sortHardConf()
}

// SetHardSeparations installs the per-pair minimum time separations used by the
// time-overlap hard constraint. sep[[2]int{u,v}] is the number of minutes from u's start
// until v may start (u's occupied time — its duration, extended for the worst shared
// student's NTA — plus the travel/break buffer). Only entries whose units are conflict
// partners (present in hardConf) take effect; a both-fixed pair is ignored (neither can
// move to satisfy it). Idempotent; replaces any previously installed separations.
func (p *Problem) SetHardSeparations(sep map[[2]int]int) {
	p.hardSep = make([]map[int]int, len(p.Units))
	for key, minutes := range sep {
		u, v := key[0], key[1]
		if u < 0 || v < 0 || u >= len(p.Units) || v >= len(p.Units) || u == v {
			continue
		}
		if p.Units[u].Fixed && p.Units[v].Fixed {
			continue
		}
		if p.hardSep[u] == nil {
			p.hardSep[u] = make(map[int]int)
		}
		p.hardSep[u][v] = minutes
	}
}

// SetOverrunTargets installs, per (unit, slot), the later slots the unit's extended
// Nachlauf keeps its EXaHM rooms occupied into (see the overrun field). targets keyed by
// [2]int{unit, slot}. Only EXaHM units with an extended Nachlauf have entries; all others
// stay absent, so the capacity check is unchanged for them. Idempotent.
func (p *Problem) SetOverrunTargets(targets map[[2]int][]int) {
	p.overrun = make([]map[int][]int, len(p.Units))
	for key, slots := range targets {
		u, s := key[0], key[1]
		if u < 0 || u >= len(p.Units) || len(slots) == 0 {
			continue
		}
		if p.overrun[u] == nil {
			p.overrun[u] = make(map[int][]int)
		}
		p.overrun[u][s] = slots
	}
}

// overrunTargets returns the later slots unit u (placed at slot s) keeps its EXaHM rooms
// occupied into, or nil when u is on the ordinary turnaround.
func (p *Problem) overrunTargets(u, s int) []int {
	if p.overrun == nil || p.overrun[u] == nil {
		return nil
	}
	return p.overrun[u][s]
}

// sepMinutes returns the required minutes from u's start until v may start: the installed
// separation, or 1 (only the same start time is forbidden) when none is set.
func (p *Problem) sepMinutes(u, v int) int {
	if p.hardSep != nil && p.hardSep[u] != nil {
		if m, ok := p.hardSep[u][v]; ok {
			return m
		}
	}
	return 1
}

// NumHardSeparations returns the number of installed pair separations (both directions).
func (p *Problem) NumHardSeparations() int {
	n := 0
	for _, m := range p.hardSep {
		n += len(m)
	}
	return n
}

// overlaps reports whether units u and v, placed in slots su and sv, would overlap in
// time — i.e. leave less than the required separation between them (same start time, or
// the earlier exam's occupied time + buffer reaching into the later one). Symmetric.
func (p *Problem) overlaps(u, su, v, sv int) bool {
	d := int(p.Slots[sv].Start.Sub(p.Slots[su].Start).Minutes()) // minutes v starts after u
	if d >= 0 {
		return d < p.sepMinutes(u, v)
	}
	return -d < p.sepMinutes(v, u)
}

// loadPenalty is the even-distribution penalty for a slot holding `seats` seats: the
// squared deviation from the ideal load (total seats / number of slots), so both empty
// and very full slots are penalized and the solver spreads exams evenly over the slots.
func (p *Problem) loadPenalty(seats int) float64 {
	d := float64(seats) - p.targetLoad
	return p.W.SlotLoad * d * d
}

func addConf(m []map[int]bool, a, b int) {
	if m[a] == nil {
		m[a] = make(map[int]bool)
	}
	m[a][b] = true
}

// allows reports whether slot index s is in unit u's domain. An anchor slot is only
// ever the fixed slot of the exam it was made for, never a candidate for a movable unit.
func (p *Problem) allows(u, s int) bool {
	if p.isAnchor(s) && !p.Units[u].Fixed {
		return false
	}
	set := p.Units[u].allowedSet
	return set == nil || set[s]
}

// closeness is the spread penalty for a counted pair placed in slots a and b (both
// placed, a != b for a counted pair). Decreasing with temporal distance. Same-day pairs
// use the fixed Adjacent/SameDay tiers; across days it falls off with the REAL time gap
// (in hours), so an exam at 16:30 followed by one the next morning at 08:30 (16 h) costs
// more than 08:30 → next 16:30 (32 h), and a weekend gap (many hours) is naturally cheap.
func (p *Problem) closeness(a, b int) float64 {
	if p.dayOfSlot[a] == p.dayOfSlot[b] {
		if p.W.ClosenessFalloffMin > 0 {
			// continuous: decay from Adjacent (gap → 0) to the SameDay floor.
			gapMin := math.Abs(p.Slots[a].Start.Sub(p.Slots[b].Start).Minutes())
			return p.W.SameDay + (p.W.Adjacent-p.W.SameDay)*math.Exp(-gapMin/p.W.ClosenessFalloffMin)
		}
		// tiered (grid-equivalent): directly-consecutive vs elsewhere-same-day.
		if p.consecutive(a, b) {
			return p.W.Adjacent
		}
		return p.W.SameDay
	}
	hours := math.Abs(p.Slots[a].Start.Sub(p.Slots[b].Start).Hours())
	if hours < 1 {
		hours = 1
	}
	return p.W.DayFactor * 24.0 / hours
}

// farness is the unitless attract distance (we want the pair close): 0 in the same slot,
// then growing with distance so the solver pulls them together. The caller scales it by
// the pair's weight (attractWeight).
func (p *Problem) farness(a, b int) float64 {
	if a == b {
		return 0
	}
	if p.dayOfSlot[a] == p.dayOfSlot[b] {
		if p.W.ClosenessFalloffMin > 0 || p.isAnchor(a) || p.isAnchor(b) {
			// continuous: distance grows with the real time gap (hours). An anchor has no
			// position in its day, so it always uses the time gap.
			return math.Abs(p.Slots[a].Start.Sub(p.Slots[b].Start).Hours())
		}
		return float64(abs(p.slotDayPos[a] - p.slotDayPos[b]))
	}
	return float64(calDays(p.Slots[a].Start, p.Slots[b].Start) + 5) // different day: at least beyond any intra-day distance
}

// isAnchor reports whether slot index s is an anchor (see Slot.Anchor).
func (p *Problem) isAnchor(s int) bool {
	return s >= 0 && s < len(p.Slots) && p.Slots[s].Anchor
}

// gridSlotCount is the number of real planning slots (anchors excluded).
func (p *Problem) gridSlotCount() int {
	n := 0
	for i := range p.Slots {
		if !p.Slots[i].Anchor {
			n++
		}
	}
	return n
}

// consecutive reports whether two different slots of the same day follow each other
// directly, i.e. no grid slot of that day lies between them. For two grid slots that is
// "positions differ by 1"; an anchor sits in the gap anchorGap, between the grid
// positions anchorGap-1 and anchorGap, so it is consecutive to exactly those two.
func (p *Problem) consecutive(a, b int) bool {
	if p.dayOfSlot[a] != p.dayOfSlot[b] {
		return false
	}
	aa, ba := p.isAnchor(a), p.isAnchor(b)
	switch {
	case !aa && !ba:
		return abs(p.slotDayPos[a]-p.slotDayPos[b]) == 1
	case aa && ba:
		return p.anchorGap[a] == p.anchorGap[b]
	case aa:
		g, q := p.anchorGap[a], p.slotDayPos[b]
		return q == g-1 || q == g
	default:
		g, q := p.anchorGap[b], p.slotDayPos[a]
		return q == g-1 || q == g
	}
}

// slotDayRef returns a human-readable reference for slot index s as a derived
// (day, within-day position) 1-based pair, for violation messages. Both are computed
// from Start (dayOfSlot/slotDayPos), so no slot ordinals are stored on the slot.
func (p *Problem) slotDayRef(s int) []int {
	return []int{p.dayOfSlot[s] + 1, p.slotDayPos[s] + 1}
}

// dayKey maps an absolute time to a calendar-day ordinal (YYYYMMDD in local time) used
// to group slots into exam days without any slot-number input.
func dayKey(t time.Time) int {
	y, m, d := t.Date()
	return y*10000 + int(m)*100 + d
}

func calDays(a, b time.Time) int {
	d := a.Sub(b)
	if d < 0 {
		d = -d
	}
	days := int(math.Round(d.Hours() / 24))
	if days < 1 {
		days = 1
	}
	return days
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
