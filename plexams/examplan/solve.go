package examplan

import (
	"fmt"
	"sort"

	"github.com/obcode/plexams.go/plexams/optimize"
)

// Solve builds a start assignment and improves it with simulated annealing. With
// warmStart the start is the exams' current plan (Unit.StartSlot) so a re-run only
// improves and keeps churn low; otherwise it is a fresh most-constrained-first
// construction. The returned State is left at the best assignment found.
func Solve(p *Problem, opts optimize.Options, warmStart bool) (*State, optimize.Result) {
	var st *State
	if warmStart {
		st = constructWarm(p)
	} else {
		st = construct(p)
	}
	res := optimize.Anneal(st, opts)
	return st, res
}

// constructWarm starts from the exams' current plan: each movable unit is placed into
// its StartSlot if that is still hard-feasible (in a deterministic order, so a later
// unit yields to an already-placed one when a new constraint now forbids the pair). The
// remaining units (no start slot, or no longer feasible there) are filled in greedily,
// exactly like a cold construct. This keeps a re-run close to the previous plan.
func constructWarm(p *Problem) *State {
	st := newState(p)
	done := make([]bool, len(p.Units))
	for u := range p.Units {
		if p.Units[u].Fixed {
			done[u] = true
		}
	}
	for _, u := range p.movable { // deterministic order (unit index)
		if s := p.Units[u].StartSlot; s >= 0 && st.feasible(u, s) {
			st.setPhysical(u, s)
			done[u] = true
		}
	}
	fillRemaining(st, done)
	st.initCost()
	return st
}

// construct greedily places the movable units, most-constrained first (fewest
// feasible slots, then largest), each into the feasible slot that adds the least
// spread/attract/load cost. Units with no feasible slot are left unplaced for the SA.
func construct(p *Problem) *State {
	st := newState(p)
	done := make([]bool, len(p.Units))
	for u := range p.Units {
		if p.Units[u].Fixed {
			done[u] = true
		}
	}
	fillRemaining(st, done)
	st.initCost()
	return st
}

// fillRemaining greedily places every movable unit not yet marked done, most-
// constrained first (fewest feasible slots, then largest), each into the feasible slot
// that adds the least cost. Units with no feasible slot are left unplaced for the SA.
// done must already cover the fixed units (and, for a warm start, the ones kept at their
// current slot). It does not call initCost — the caller does.
func fillRemaining(st *State, done []bool) {
	p := st.P
	for {
		best, bestFeas := -1, []int(nil)
		for _, u := range p.movable {
			if done[u] {
				continue
			}
			feas := feasibleSlots(st, u)
			if best == -1 || moreConstrainedForPhase(st, u, feas, best, bestFeas) {
				best, bestFeas = u, feas
			}
		}
		if best == -1 {
			return // all movable units handled
		}
		done[best] = true
		if len(bestFeas) == 0 {
			continue // leave for the SA repair
		}
		st.setPhysical(best, chooseSlot(st, best, bestFeas))
	}
}

func feasibleSlots(st *State, u int) []int {
	feas := make([]int, 0, len(st.P.Slots))
	for s := range st.P.Slots {
		if st.SlotOf[u] == s {
			continue
		}
		if st.feasible(u, s) {
			feas = append(feas, s)
		}
	}
	return feas
}

// moreConstrainedForPhase decides the greedy placement order. In the EXaHM/SEB room phase
// (OverflowSeat > 0) the scarce resource is the booked T-building capacity, so units with
// the FEWEST booked-slot options go first (and, tied, the larger one) — big EXaHM/SEB exams
// claim the bookings before small ones spill to R-rooms. Otherwise it falls back to the
// generic "fewest feasible slots, then larger" order.
func moreConstrainedForPhase(st *State, u int, feasU []int, best int, feasBest []int) bool {
	p := st.P
	if p.W.OverflowSeat > 0 {
		// EXaHM before SEB: only the T-building can host EXaHM, SEB has the R-building too.
		if p.Units[u].Exahm != p.Units[best].Exahm {
			return p.Units[u].Exahm
		}
		bu, bb := bookedFeasCount(st, u, feasU), bookedFeasCount(st, best, feasBest)
		if bu != bb {
			return bu < bb
		}
		if p.Units[u].Seats != p.Units[best].Seats {
			return p.Units[u].Seats > p.Units[best].Seats
		}
		return p.Units[u].ID < p.Units[best].ID
	}
	return moreConstrained(p, u, len(feasU), best, len(feasBest))
}

// bookedFeasCount counts the unit's currently-feasible slots that have a matching booked
// T-building capacity (EXaHM/SEB) — i.e. how many bookings it could still go into.
func bookedFeasCount(st *State, u int, feas []int) int {
	p := st.P
	n := 0
	for _, s := range feas {
		booked := 0
		if p.Units[u].Exahm && p.Slots[s].ExahmSeats > booked {
			booked = p.Slots[s].ExahmSeats
		}
		if p.Units[u].Seb && p.Slots[s].SebSeats > booked {
			booked = p.Slots[s].SebSeats
		}
		if booked > 0 {
			n++
		}
	}
	return n
}

// moreConstrained reports whether unit u (with fu feasible slots) should be placed
// before the current best (with fb feasible slots): fewer options first, then larger
// (more seats), then smaller id.
func moreConstrained(p *Problem, u, fu, best, fb int) bool {
	if fu != fb {
		return fu < fb
	}
	if p.Units[u].Seats != p.Units[best].Seats {
		return p.Units[u].Seats > p.Units[best].Seats
	}
	return p.Units[u].ID < p.Units[best].ID
}

// chooseSlot picks the feasible slot that adds the least cost, tie-broken by most
// free capacity (lowest current seat load).
func chooseSlot(st *State, u int, feas []int) int {
	best, bestCost := feas[0], 0.0
	first := true
	for _, s := range feas {
		c := addedCost(st, u, s)
		if first || c < bestCost || (c == bestCost && st.slotSeats[s] < st.slotSeats[best]) {
			best, bestCost, first = s, c, false
		}
	}
	return best
}

// addedCost is the cost of placing unit u in slot s given the current assignment:
// spread against already-placed conflict partners, attract farness, and the marginal
// slot-load penalty.
func addedCost(st *State, u, s int) float64 {
	p := st.P
	var c float64
	for _, v := range p.hardConfSorted[u] { // conflict partners (same slot is infeasible anyway)
		if sv := st.SlotOf[v]; sv >= 0 && sv != s {
			c += p.closeness(s, sv) // approx: unit-level, unweighted by student count
		}
	}
	for _, ap := range p.Attract {
		var other int
		switch {
		case ap.A == u:
			other = ap.B
		case ap.B == u:
			other = ap.A
		default:
			continue
		}
		if so := st.SlotOf[other]; so >= 0 {
			c += p.attractWeight(ap) * p.farness(s, so)
		}
	}
	seats := p.Units[u].Seats
	over := st.slotSeats[s] + seats - p.W.LoadThreshold
	if over > 0 {
		c += p.W.SlotLoad * float64(over) * float64(over)
	}
	// marginal R-building overflow of putting this EXaHM/SEB exam here, so the greedy
	// constructor already prefers the bookings and does not dump a big exam into a
	// no-booking slot (which the SA would then have to repair).
	if p.W.OverflowSeat > 0 {
		e, sb := st.slotExahm[s], st.slotSeb[s]
		before := p.overflowPenalty(s, e, sb)
		if p.Units[u].Seb {
			sb += seats
		}
		if p.Units[u].Exahm {
			e += seats
		}
		c += p.overflowPenalty(s, e, sb) - before
	}
	c += p.timePenalty(u, s)
	c += st.correctionAddedCost(u, s)
	return c
}

// marginalOverflow is the extra seats-over-booked-capacity that adding `add` seats to a slot
// already holding `before` seats (booked capacity `cap`) introduces.
func marginalOverflow(before, add, cap int) int {
	newOver := before + add - cap
	if newOver < 0 {
		newOver = 0
	}
	oldOver := before - cap
	if oldOver < 0 {
		oldOver = 0
	}
	return newOver - oldOver
}

// Registry returns the self-describing hard/soft constraints for reporting and the
// read-only "which constraints are applied" view.
func (p *Problem) Registry() optimize.Registry[*State] {
	return optimize.Registry[*State]{
		Hard: []optimize.HardConstraint[*State]{
			fixedC{}, allowedC{}, sameStudentC{}, capacityC{},
		},
		Soft: []optimize.SoftConstraint[*State]{
			spreadC{p.W}, sectionC{p.W}, attractC{p.W}, slotLoadC{p.W}, holeC{p.W}, tbauFillC{p.W}, overflowC{p.W}, timeOfDayC{p.W}, correctionEndC{p.W}, correctionExamerC{p.W}, placementC{p.W},
		},
	}
}

type fixedC struct{}

func (fixedC) Info() optimize.Info {
	return optimize.Info{Name: "fixed", Title: "Feste Termine unverändert", Kind: optimize.KindHard, Tier: 1,
		Description: "Prüfungen mit im Prüfungsplan fixiertem Termin, fixierte EXaHM/SEB-Prüfungen und die Prüfungen anderer FKs behalten ihren Termin."}
}
func (fixedC) Check(st *State) []optimize.Violation {
	var vs []optimize.Violation
	for u := range st.P.Units {
		if st.P.Units[u].Fixed && st.SlotOf[u] != st.P.Units[u].FixedSlot {
			vs = append(vs, optimize.Violation{Constraint: "fixed", Message: "feste Prüfung verschoben", Refs: st.P.Units[u].Ancodes})
		}
	}
	return vs
}

type allowedC struct{}

func (allowedC) Info() optimize.Info {
	return optimize.Info{Name: "allowed-slots", Title: "Nur erlaubte Termine", Kind: optimize.KindHard, Tier: 2,
		Description: "Jede Prüfung liegt nur zu einem für sie erlaubten Termin (Vorgaben, Sperrtage, reservierte Zeiten gemeinsamer Studiengänge)."}
}
func (allowedC) Check(st *State) []optimize.Violation {
	var vs []optimize.Violation
	for u := range st.P.Units {
		if s := st.SlotOf[u]; s >= 0 && !st.P.allows(u, s) {
			vs = append(vs, optimize.Violation{Constraint: "allowed-slots", Message: "Prüfung zu einer nicht erlaubten Zeit", Refs: st.P.Units[u].Ancodes})
		}
	}
	return vs
}

type sameStudentC struct{}

func (sameStudentC) Info() optimize.Info {
	return optimize.Info{Name: "student-clash", Title: "Keine Überschneidung für Studierende", Kind: optimize.KindHard, Tier: 3,
		Description: "Zwei Prüfungen eines/einer Studierenden dürfen sich zeitlich nicht überlappen — inkl. der (ggf. per NTA verlängerten) Prüfungsdauer plus Puffer für Wechsel/Weg (außer das Paar ist als gleichzeitig erlaubt markiert)."}
}
func (sameStudentC) Check(st *State) []optimize.Violation {
	var vs []optimize.Violation
	for si := range st.P.Students {
		for _, pr := range st.P.Students[si].Pairs {
			a, b := st.SlotOf[pr.A], st.SlotOf[pr.B]
			if a >= 0 && b >= 0 && st.P.overlaps(pr.A, a, pr.B, b) {
				vs = append(vs, optimize.Violation{Constraint: "student-clash", Message: "zwei Prüfungen überlappen zeitlich (zu wenig Zwischenzeit)", Refs: []int{st.P.Units[pr.A].ID, st.P.Units[pr.B].ID}})
			}
		}
	}
	return vs
}

type capacityC struct{}

func (capacityC) Info() optimize.Info {
	return optimize.Info{Name: "capacity", Title: "Plätze je Startzeit", Kind: optimize.KindHard, Tier: 4,
		Description: "Je Startzeit: nicht mehr EXaHM-Plätze als gebucht; liegen mehrere Prüfungen gleichzeitig, zusammen nicht mehr Plätze als erlaubt (eine einzelne große Prüfung darf darüber liegen und hat die Startzeit dann für sich)."}
}
func (capacityC) Check(st *State) []optimize.Violation {
	var vs []optimize.Violation
	for s := range st.P.Slots {
		// The general seat cap limits COMBINING exams only: a single exam (or sameSlot unit)
		// may exceed it and occupy the slot alone, so an over-cap slot is a violation only
		// when it holds two or more seat-consuming exams (see feasible/canSwap).
		if cap := st.P.Slots[s].Seats; cap > 0 && st.slotSeats[s] > cap && st.seatUnitsInSlot(s) >= 2 {
			vs = append(vs, optimize.Violation{Constraint: "capacity", Message: "mehr Studierende zur selben Startzeit als „Max. Plätze pro Startzeit“ erlaubt", Refs: st.P.slotDayRef(s)})
		}
		if st.slotExahm[s] > st.P.Slots[s].ExahmSeats {
			vs = append(vs, optimize.Violation{Constraint: "capacity", Message: "mehr EXaHM-Plätze belegt als in Anny gebucht", Refs: st.P.slotDayRef(s)})
		}
		if !st.P.sebOverflowOK(s, st.slotExahm[s]+st.slotExahmOverrun[s], st.slotSeb[s]) {
			vs = append(vs, optimize.Violation{Constraint: "capacity", Message: "mehr SEB-Plätze belegt, als im T-Bau gebucht und im R-Bau vorhanden sind", Refs: st.P.slotDayRef(s)})
		}
	}
	return vs
}

type spreadC struct{ w Weights }

func (c spreadC) Info() optimize.Info {
	return optimize.Info{Name: "spread", Title: "Spreizung der Prüfungen", Kind: optimize.KindSoft, Weight: c.w.Adjacent, Tier: 10,
		Description: "Prüfungen eines Studierenden möglichst weit auseinander (Summe + konvexer Worst-Case je Studierendem); direkt nacheinander/selber Tag kostet am meisten, Wiederholungen mit Rabatt."}
}
func (spreadC) Cost(st *State) (float64, []optimize.Violation) { return spreadCost(st) }

type attractC struct{ w Weights }

func (c attractC) Info() optimize.Info {
	return optimize.Info{Name: "attract", Title: "Kleine Prüfungen zusammen legen", Kind: optimize.KindSoft, Weight: c.w.Attract, Tier: 20,
		Description: "Kleine Prüfungen derselben Prüferin bzw. desselben Prüfers möglichst zur selben Zeit."}
}
func (attractC) Cost(st *State) (float64, []optimize.Violation) {
	return attractCostOf(st, AttractSmallExamer)
}

type sectionC struct{ w Weights }

func (c sectionC) Info() optimize.Info {
	return optimize.Info{Name: "parallel-sections", Title: "Parallelzüge zusammen", Kind: optimize.KindSoft, Weight: c.w.Section, Tier: 15,
		Description: "Parallelzüge derselben Prüfung (gleiches Modul im selben Studiengang) möglichst zur selben Zeit, sonst möglichst nah am selben Tag."}
}
func (sectionC) Cost(st *State) (float64, []optimize.Violation) {
	return attractCostOf(st, AttractSection)
}

type slotLoadC struct{ w Weights }

func (c slotLoadC) Info() optimize.Info {
	return optimize.Info{Name: "slot-load", Title: "Gleichmäßige Auslastung der Startzeiten", Kind: optimize.KindSoft, Weight: c.w.SlotLoad, Tier: 30,
		Description: "Prüfungen möglichst gleichmäßig über die Startzeiten verteilen: sehr leere und sehr volle Startzeiten kosten Strafpunkte."}
}
func (slotLoadC) Cost(st *State) (float64, []optimize.Violation) { return slotLoadCost(st) }

type holeC struct{ w Weights }

func (c holeC) Info() optimize.Info {
	return optimize.Info{Name: "slot-hole", Title: "Keine Lücke mitten am Tag", Kind: optimize.KindSoft, Weight: c.w.Hole, Tier: 31,
		Description: "Bleibt an einem Tag eine Startzeit leer, dann möglichst am Rand des Tages und nicht zwischen belegten (schlecht für die Aufsichtenplanung)."}
}
func (holeC) Cost(st *State) (float64, []optimize.Violation) { return holeCost(st) }

type tbauFillC struct{ w Weights }

func (c tbauFillC) Info() optimize.Info {
	return optimize.Info{Name: "tbau-fill", Title: "T-Bau-Räume ausnutzen (EXaHM/SEB)", Kind: optimize.KindSoft, Weight: c.w.TbauFill, Tier: 15,
		Description: "Phase EXaHM/SEB: die gebuchten T-Bau-Räume möglichst voll mit EXaHM/SEB-Prüfungen belegen (ungenutzte gebuchte Sitze werden bestraft)."}
}
func (tbauFillC) Cost(st *State) (float64, []optimize.Violation) { return tbauFillCost(st) }

type overflowC struct{ w Weights }

func (c overflowC) Info() optimize.Info {
	return optimize.Info{Name: "tbau-overflow", Title: "R-Bau-Überlauf vermeiden (EXaHM/SEB)", Kind: optimize.KindSoft, Weight: c.w.OverflowSeat, Tier: 16,
		Description: "Phase EXaHM/SEB: EXaHM/SEB-Prüfungen möglichst in die gebuchten T-Bau-Räume legen; jeder Sitz, der über die gebuchte Kapazität hinaus (in R-Bau-Räume) überläuft, wird bestraft. Pro Sitz, damit große Prüfungen in den Buchungen bleiben und nur kleine überlaufen."}
}
func (overflowC) Cost(st *State) (float64, []optimize.Violation) { return overflowCost(st) }

type timeOfDayC struct{ w Weights }

func (c timeOfDayC) Info() optimize.Info {
	return optimize.Info{Name: "time-of-day", Title: "Tageszeit der Prüfungen", Kind: optimize.KindSoft, Weight: c.w.TimeOfDay, Tier: 32,
		Description: "Semesterabhängiges Zeitfenster für den Prüfungsbeginn: im Winter nicht vor der Morgen-Grenze (z.B. 10:00), im Sommer nicht nach der Nachmittags-Grenze (z.B. 14:00, sonst zu heiße Räume); im Sommer zusätzlich ein milder Sog, große Prüfungen früher zu legen. Standardmäßig als harte Domänen-Einschränkung erzwungen (Prüfung sonst ungeplant); optional als Strafe (SOFT), dann sind Abweichungen möglich und werden als Verletzung gemeldet. Gebuchte, klimatisierte T-Bau-Räume (EXaHM/SEB) sind ausgenommen."}
}
func (c timeOfDayC) Cost(st *State) (float64, []optimize.Violation) { return timeOfDayCost(st) }

type correctionEndC struct{ w Weights }

func (c correctionEndC) Info() optimize.Info {
	return optimize.Info{Name: "correction-end", Title: "Große Prüfungen nicht ganz ans Ende", Kind: optimize.KindSoft, Weight: c.w.CorrectionEnd, Tier: 33,
		Description: fmt.Sprintf("Korrekturzeit: eine Prüfung in den letzten %d Prüfungstagen kostet umso mehr, je später sie liegt und je mehr Anmeldungen sie hat (überproportional). Ans Ende kommen so lieber kleine Prüfungen; die Verteilung für die Studierenden hat Vorrang.", c.w.CorrectionEndDays)}
}
func (correctionEndC) Cost(st *State) (float64, []optimize.Violation) { return correctionEndCost(st) }

type correctionExamerC struct{ w Weights }

func (c correctionExamerC) Info() optimize.Info {
	return optimize.Info{Name: "correction-examer", Title: "Korrekturlast je Prüfer", Kind: optimize.KindSoft, Weight: c.w.CorrectionPair, Tier: 34,
		Description: "Korrekturlast je Prüfer: hat ein Prüfer mehrere große Prüfungen und liegt eine davon spät, soll die andere möglichst früh liegen. Je Paar von Prüfungen desselben Prüfers kostet das Produkt aus beiden Anmeldezahlen und beiden Spätlagen (erster Prüfungstag 0, letzter 1). Die Verteilung für die Studierenden hat Vorrang."}
}
func (correctionExamerC) Cost(st *State) (float64, []optimize.Violation) {
	return correctionExamerCost(st)
}

type placementC struct{ w Weights }

func (c placementC) Info() optimize.Info {
	return optimize.Info{Name: "placement", Title: "Alle Prüfungen geplant", Kind: optimize.KindSoft, Weight: c.w.Unplaced, Tier: 0,
		Description: "Jede zu planende Prüfung soll einen Termin bekommen; eine Prüfung ohne Termin kostet sehr viele Strafpunkte."}
}
func (placementC) Cost(st *State) (float64, []optimize.Violation) { return unplacedCost(st) }

// UnplacedAncodes returns the ancodes of units left without a slot (for reporting).
func (st *State) UnplacedAncodes() []int {
	var out []int
	for _, u := range st.P.movable {
		if st.SlotOf[u] < 0 {
			out = append(out, st.P.Units[u].ID)
		}
	}
	sort.Ints(out)
	return out
}
