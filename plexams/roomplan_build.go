package plexams

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/optimize"
	"github.com/obcode/plexams.go/plexams/roomcalc"
	"github.com/obcode/plexams.go/plexams/roomplan"
	"github.com/rs/zerolog/log"
)

// RoomPlanResult summarizes a solver-based room-generation run.
type RoomPlanResult struct {
	Exams            int
	PlacedSeats      int
	UnplacedSeats    int
	Rooms            int // distinct rooms used
	HardViolations   []string
	Cost             float64
	CostByConstraint map[string]float64
	// CostTitles maps a CostByConstraint key to its German label.
	CostTitles    map[string]string
	Iterations    int
	StoppedEarly  bool
	Written       bool
	Seed          int
	UnplacedExams []*model.UnplacedExam
}

// buildRoomPlanProblem assembles the room-allocation optimization problem from the current
// data: every planned exam (with its registrations/NTAs and per-exam room constraints), the
// concrete rooms with their per-slot availability, the manually pre-planned rooms (fixed),
// and — for the summer heat constraints — each room's floor/heat level. The exam times are
// fixed (Terminplan); the solver only decides the rooms.
func (p *Plexams) buildRoomPlanProblem(ctx context.Context) (*roomplan.Problem, error) {
	sc := p.semesterConfig
	if sc == nil {
		return nil, apierr.New(apierr.CodeInvalidInput, "Für dieses Semester ist keine Semester-Konfiguration gespeichert. Erst dort Prüfungszeitraum und Startzeiten festlegen.")
	}

	// --- rooms (all of them, so pre-planned/deactivated rooms can still be referenced) ---
	allRooms, err := p.dbClient.Rooms(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(allRooms, func(i, j int) bool { return allRooms[i].Name < allRooms[j].Name })
	roomInfo := make(map[string]*model.Room, len(allRooms))
	roomIdx := make(map[string]int, len(allRooms))
	rooms := make([]roomplan.Room, len(allRooms))
	// T-building rooms are never planned full: a share of their computers does not work.
	// The same setting the EXaHM/SEB phase used, so its room proposal still fits here.
	reductionPct := p.tbauReductionPercent(ctx)
	for i, r := range allRooms {
		roomInfo[r.Name] = r
		roomIdx[r.Name] = i
		own := r.RequestWith == model.RoomRequestTypeNone
		seats := r.Seats
		if r.RequestWith == model.RoomRequestTypeAnny {
			seats = tbauUsableSeats(seats, reductionPct)
		}
		rooms[i] = roomplan.Room{
			Name: r.Name, Seats: seats, OwnRoom: own, HeatLevel: heatLevelOf(r),
			Exahm: r.Exahm, Seb: r.Seb, Lab: r.Lab, Handicap: r.Handicap, PlacesWithSocket: r.PlacesWithSocket,
		}
	}

	// --- slots + allowed rooms per slot ---
	slots := make([]roomplan.Slot, len(sc.Slots))
	slotIdxByStart := make(map[time.Time]int, len(sc.Slots))
	for i, s := range sc.Slots {
		slots[i] = roomplan.Slot{Start: s.Starttime}
		slotIdxByStart[s.Starttime] = i
	}
	roomsForSlots, err := p.roomsForSlotsMap(ctx)
	if err != nil {
		return nil, err
	}
	// allowedInSlot[slotIdx] = set of room indices available in that slot.
	allowedInSlot := make([]map[int]bool, len(slots))
	for i := range allowedInSlot {
		allowedInSlot[i] = make(map[int]bool)
	}
	for start, names := range roomsForSlots {
		si, ok := slotIdxByStart[start]
		if !ok {
			continue
		}
		for _, name := range names {
			if ri, ok := roomIdx[name]; ok {
				allowedInSlot[si][ri] = true
			}
		}
	}

	prePlanned := p.prePlannedRooms(ctx, roomInfo) // ancode -> []*PrePlannedRoom (sorted)

	// Followers are read from the live constraints, not from the assembled-exam cache:
	// a stale cache must not seat a follower, whose rooms withFollowerRooms copies.
	liveConstraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return nil, err
	}

	// --- exams + seats ---
	var exams []roomplan.Exam
	var seats []roomplan.Seat
	examIdxByAncode := make(map[int]int)

	for si, s := range sc.Slots {
		examsAt, err := p.dbClient.ExamsAt(ctx, s.Starttime)
		if err != nil {
			return nil, err
		}
		sort.Slice(examsAt, func(i, j int) bool { return examsAt[i].Ancode < examsAt[j].Ancode })
		for _, exam := range examsAt {
			c := exam.Constraints
			if c != nil && c.NotPlannedByMe {
				continue
			}
			if _, ok := followedHost(liveConstraints[exam.Ancode]); ok {
				continue // takes over its host's rooms after solving (withFollowerRooms)
			}
			normalRegs, ntasNormal, ntasAlone := roomcalc.ExamRegsAndNTAs(exam)
			extra := 0
			if c != nil && c.RoomConstraints != nil && c.RoomConstraints.AdditionalSeats != nil {
				extra = *c.RoomConstraints.AdditionalSeats
			}
			normalCount := len(normalRegs) + len(ntasNormal) + extra
			if normalCount == 0 && len(ntasAlone) == 0 {
				continue // nothing to seat
			}
			exahm := c != nil && c.RoomConstraints != nil && c.RoomConstraints.Exahm
			seb := c != nil && c.RoomConstraints != nil && c.RoomConstraints.Seb
			preExtra, postExtra := bufferExtras(c, exahm || seb)

			e := roomplan.Exam{
				Ancode: exam.Ancode, Slot: si, Duration: exam.MaxDuration, Exahm: exahm, Seb: seb,
				PreExtra: preExtra, PostExtra: postExtra,
				NormalCount:   normalCount,
				AllowedNormal: allowedRoomsFor(rooms, allowedInSlot[si], c, false),
				AllowedAlone:  allowedRoomsFor(rooms, allowedInSlot[si], c, true),
			}
			eIdx := len(exams)
			examIdxByAncode[exam.Ancode] = eIdx
			exams = append(exams, e)

			// seats: normal regs, NTA-in-normal (folded as Normal), additionalSeats dummies,
			// then NTA-alone.
			base := 0 // unknown: the solver falls back to the exam's longest duration
			if exam.ZpaExam != nil {
				base = exam.ZpaExam.Duration
			}
			for _, mtknr := range normalRegs {
				seats = append(seats, roomplan.Seat{Exam: eIdx, Mtknr: mtknr, Kind: roomplan.Normal, Duration: base})
			}
			for _, nta := range ntasNormal {
				seats = append(seats, roomplan.Seat{Exam: eIdx, Mtknr: nta.Mtknr, Kind: roomplan.Normal, Duration: ntaMinutes(base, nta)})
			}
			for k := 0; k < extra; k++ {
				seats = append(seats, roomplan.Seat{Exam: eIdx, Kind: roomplan.Normal, Duration: base}) // dummy (Mtknr "")
			}
			for _, nta := range ntasAlone {
				seats = append(seats, roomplan.Seat{Exam: eIdx, Mtknr: nta.Mtknr, Kind: roomplan.NTAAlone, Duration: ntaMinutes(base, nta)})
			}
		}
	}

	// The room proposal of the EXaHM/SEB phase belongs to the time the exam had then. If the
	// exam was moved since, the proposed room may not be booked at its new time -- such a
	// row is dropped here instead of pinning students into a room we do not have.
	for ancode, pps := range prePlanned {
		eIdx, ok := examIdxByAncode[ancode]
		if !ok {
			continue
		}
		kept := pps[:0:0]
		for _, pp := range pps {
			if ri, known := roomIdx[pp.RoomName]; pp.Generated && known && !allowedInSlot[exams[eIdx].Slot][ri] {
				log.Warn().Int("ancode", ancode).Str("room", pp.RoomName).
					Msg("generated room proposal ignored: room not available at the exam's current time")
				continue
			}
			kept = append(kept, pp)
		}
		prePlanned[ancode] = kept
	}

	// --- honor pre-planned rooms as fixed seats ---
	applyPrePlannedRooms(seats, examIdxByAncode, roomIdx, roomInfo, prePlanned)

	genCfg, err := p.GenerationConfig(ctx)
	if err != nil {
		return nil, err
	}
	prob := roomplan.NewProblem(slots, rooms, exams, seats, roomPlanWeights(genCfg))
	prob.ExtraSeats = reserveSeatsForPins(seats, exams, rooms, allRooms)
	prob.Summer = p.resolveRoomHeat(genCfg)
	prob.TimelagMin = p.generationTimelagMin(ctx)
	return prob, nil
}

// heatLevelOf is a room's summer heat level: 0 for booked/requested rooms (always fine), else
// the explicit Hitzewert override, else the R-building floor parsed from the name.
func heatLevelOf(r *model.Room) int {
	if r.RequestWith != model.RoomRequestTypeNone {
		return 0
	}
	if r.Hitzewert != nil {
		return *r.Hitzewert
	}
	return roomplan.FloorFromName(r.Name)
}

// roomPlanWeights maps the generation config to the roomplan solver weights.
func roomPlanWeights(cfg *model.GenerationConfig) roomplan.Weights {
	w := roomplan.DefaultWeights()
	if cfg == nil {
		return w
	}
	w.Unplaced = cfg.RoomUnplaced
	w.Buffer = cfg.RoomBuffer
	w.Split = cfg.RoomSplit
	w.Compaction = cfg.RoomCompaction
	w.HeatFloor = cfg.RoomHeatFloor
	w.Churn = cfg.RoomChurn
	w.HeatBaselineHour = cfg.RoomHeatBaselineHour
	return w
}

// resolveRoomHeat reports whether the summer heat constraints are active this run, from the
// configured mode (AUTO/SUMMER/OFF): AUTO follows the semester (active in SS), SUMMER forces on.
func (p *Plexams) resolveRoomHeat(cfg *model.GenerationConfig) bool {
	mode := model.RoomHeatConstraintModeAuto
	if cfg != nil && cfg.RoomHeatMode != "" {
		mode = cfg.RoomHeatMode
	}
	switch mode {
	case model.RoomHeatConstraintModeOff:
		return false
	case model.RoomHeatConstraintModeSummer:
		return true
	default: // AUTO
		return p.isSummerSemester()
	}
}

// allowedRoomsFor returns the room indices an exam's Normal (alone=false) or NTA-alone
// (alone=true) seats may use: available in the slot, feature-satisfying
// (roomcalc.SatisfiesConstraints), and — for Normal seats — not a handicap room (those are
// reserved for NTAs).
func allowedRoomsFor(rooms []roomplan.Room, avail map[int]bool, c *model.Constraints, alone bool) []int {
	var out []int
	for ri := range avail {
		room := &model.Room{
			Name: rooms[ri].Name, Seats: rooms[ri].Seats, Exahm: rooms[ri].Exahm,
			Seb: rooms[ri].Seb, Lab: rooms[ri].Lab, Handicap: rooms[ri].Handicap,
			PlacesWithSocket: rooms[ri].PlacesWithSocket,
		}
		if !roomcalc.SatisfiesConstraints(room, c) {
			continue
		}
		if !alone && rooms[ri].Handicap {
			continue // handicap rooms only for NTA-alone
		}
		out = append(out, ri)
	}
	sort.Ints(out)
	return out
}

// bufferExtras returns the exam's Vor-/Nachlauf minutes BEYOND the ordinary room turnaround
// (roomRequestBuffer, 15 min): 0 for an exam on the default buffer, e.g. 15 for an EXaHM/SEB
// exam (30-min default), or the per-exam RoomConstraints override. These widen the required
// turnaround to a neighbouring use of the same room (State.turnaroundConflict), mirroring the
// pre/postExtra in the room-distance validation.
func bufferExtras(c *model.Constraints, exahmOrSeb bool) (preExtra, postExtra int) {
	var pre, post time.Duration
	if exahmOrSeb {
		pre, post = exahmRoomBuffers(c)
	} else {
		pre, post = roomBuffers(c)
	}
	if e := int((pre - roomRequestBuffer).Minutes()); e > 0 {
		preExtra = e
	}
	if e := int((post - roomRequestBuffer).Minutes()); e > 0 {
		postExtra = e
	}
	return preExtra, postExtra
}

// reserveSeatsForPins lets pre-planned seats reach into the reserve of a T-building room.
// Such a room counts only its usable seats (rooms[i].Seats, after the reduction), so a
// room proposal of the EXaHM/SEB phase that seats a small SEB rest in the reserve -- or a
// planner who pinned one seat more by hand -- would otherwise be a capacity violation
// that blocks the whole room plan. The result raises the capacity of exactly those
// (room, slot) cells to what is pinned there, never beyond the physical seats; seats the
// solver places itself still stop at the usable ones.
func reserveSeatsForPins(seats []roomplan.Seat, exams []roomplan.Exam, rooms []roomplan.Room, allRooms []*model.Room) map[[2]int]int {
	pinned := make(map[[2]int]int)
	for i := range seats {
		if seats[i].Fixed {
			pinned[[2]int{seats[i].FixedRoom, exams[seats[i].Exam].Slot}]++
		}
	}
	extra := make(map[[2]int]int)
	for cell, n := range pinned {
		usable, physical := rooms[cell[0]].Seats, allRooms[cell[0]].Seats
		if n > usable && physical > usable {
			extra[cell] = min(n, physical) - usable
		}
	}
	return extra
}

// applyPrePlannedRooms pins seats onto manually pre-planned rooms. A room with a specific
// Mtknr fixes that student's seat; a room without one fixes as many of the exam's still-free
// normal seats as fit (its exact Seats override, else the room capacity). Reserve pre-planned
// rooms are left to a later iteration (they hold no students).
func applyPrePlannedRooms(seats []roomplan.Seat, examIdxByAncode map[int]int, roomIdx map[string]int, roomInfo map[string]*model.Room, prePlanned map[int][]*model.PrePlannedRoom) {
	// seatsByExam for the room-level (no-Mtknr) fixing.
	seatsByExam := make(map[int][]int)
	for i := range seats {
		seatsByExam[seats[i].Exam] = append(seatsByExam[seats[i].Exam], i)
	}
	for ancode, pps := range prePlanned {
		eIdx, ok := examIdxByAncode[ancode]
		if !ok {
			continue
		}
		for _, pp := range pps {
			ri, ok := roomIdx[pp.RoomName]
			if !ok {
				log.Warn().Str("room", pp.RoomName).Int("ancode", ancode).Msg("pre-planned room unknown; skipped")
				continue
			}
			if pp.Reserve {
				continue // reserve rooms carry no students (v1)
			}
			if pp.Mtknr != nil {
				for _, i := range seatsByExam[eIdx] {
					if seats[i].Mtknr == *pp.Mtknr && !seats[i].Fixed {
						seats[i].Fixed = true
						seats[i].FixedRoom = ri
						break
					}
				}
				continue
			}
			// room-level: fix up to `count` still-free normal seats onto this room.
			count := roomInfo[pp.RoomName].Seats
			if pp.Seats != nil {
				count = *pp.Seats
			}
			for _, i := range seatsByExam[eIdx] {
				if count <= 0 {
					break
				}
				if seats[i].Kind == roomplan.Normal && !seats[i].Fixed {
					seats[i].Fixed = true
					seats[i].FixedRoom = ri
					count--
				}
			}
		}
	}
}

// GenerateRoomPlan builds and solves the room plan with the constraint solver, streaming
// progress to the reporter. With dryRun it only reports (nothing written); otherwise it
// writes planned_rooms + rooms_unplaced and marks the room-assignment condition. It refuses
// to write when there are hard violations. keepAssigned warm-starts from the saved plan.
func (p *Plexams) GenerateRoomPlan(ctx context.Context, dryRun bool, seed int64, iterations int, keepAssigned bool, reporter Reporter) (*RoomPlanResult, error) {
	if err := p.generationAllowed(ctx, model.PlanningGateRooms); err != nil {
		return nil, err
	}
	reporter.Step("Prüfungen, Studierende und Räume werden zusammengestellt …")
	p.warnIfAssembledExamsStale(ctx, reporter)
	prob, err := p.buildRoomPlanProblem(ctx)
	if err != nil {
		reporter.StopProgressFail("Die Daten für die Raumplanung konnten nicht zusammengestellt werden.")
		return nil, wrapGerman(err, "Die Daten für die Raumplanung konnten nicht zusammengestellt werden")
	}
	totalSeats := len(prob.Seats)
	reporter.Println(fmt.Sprintf("%d Prüfungen, %d Plätze zu vergeben, %d Räume, %d Startzeiten%s",
		len(prob.Exams), totalSeats, len(prob.Rooms), len(prob.Slots), summerNote(prob.Summer)))

	opts := optimize.DefaultOptions()
	opts.Seed = seed
	opts.StrictImprove = keepAssigned
	if iterations > 0 {
		opts.Iterations = iterations
	}
	opts.ProgressEvery = maxInt(1, opts.Iterations/200)
	opts.OnProgress = func(pr optimize.Progress) {
		reporter.Step(fmt.Sprintf("Durchlauf %d von %d, Strafpunkte %.0f, %s", pr.Iteration, pr.Total, pr.BestCost, pr.Detail))
	}
	st, res := roomplan.Solve(prob, opts, keepAssigned)

	reg := prob.Registry()
	total, byC, _ := reg.Cost(st)
	hardVs := reg.HardViolations(st)
	hard := []string{}
	if len(hardVs) > 0 {
		hard = roomHardViolationTexts(hardVs, p.newExamNamer(ctx, nil))
	}

	assignments := st.Assignments()
	unplacedExams := groupUnplaced(st.Unplaced())
	result := &RoomPlanResult{
		Exams: len(prob.Exams), PlacedSeats: totalSeats - st.UnplacedCount(), UnplacedSeats: st.UnplacedCount(),
		Rooms: distinctRooms(assignments), HardViolations: hard, Cost: total, CostByConstraint: byC, CostTitles: constraintTitles(reg.Describe()),
		Iterations: res.Iterations, StoppedEarly: res.StoppedEarly, Seed: int(seed), UnplacedExams: unplacedExams,
	}

	reporter.Println(fmt.Sprintf("%d Plätze vergeben, %d Plätze ohne Raum, %d Räume genutzt, %d verletzte harte Regeln",
		result.PlacedSeats, result.UnplacedSeats, result.Rooms, len(hard)))
	for _, h := range hard {
		reporter.Println("  verletzte Regel: " + h)
		log.Warn().Str("violation", h).Msg("room plan hard violation")
	}

	if dryRun {
		reporter.StopProgress("Probelauf: nichts gespeichert")
		return result, nil
	}
	if len(hard) > 0 {
		reporter.StopProgressFail(fmt.Sprintf("%d harte Regeln verletzt: nichts gespeichert", len(hard)))
		return result, fmt.Errorf("Der Raumplan verletzt %d harte Regeln und wurde deshalb nicht gespeichert. Die verletzten Regeln stehen oben; die genannten Prüfungen und Räume auf „Raumplanung“ prüfen, vor allem vorgeplante Räume (📌), dann noch einmal generieren", len(hard))
	}

	plannedRooms := p.assignmentsToPlannedRooms(assignments, roomInfoMap(prob), prePlannedSet(ctx, p))
	plannedRooms, err = p.withFollowerRooms(ctx, plannedRooms)
	if err != nil {
		reporter.StopProgressFail("Die Räume der angehängten Prüfungen konnten nicht übernommen werden.")
		return result, wrapGerman(err, "Die Räume der angehängten Prüfungen konnten nicht übernommen werden")
	}
	if err := p.dbClient.ReplacePlannedRooms(ctx, plannedRooms); err != nil {
		reporter.StopProgressFail("Der Raumplan konnte nicht gespeichert werden.")
		return result, wrapGerman(err, "Der Raumplan konnte nicht gespeichert werden")
	}
	if err := p.dbClient.ReplaceUnplacedExams(ctx, unplacedExams); err != nil {
		reporter.StopProgressFail("Die Liste der Studierenden ohne Raum konnte nicht gespeichert werden.")
		return result, wrapGerman(err, "Die Liste der Studierenden ohne Raum konnte nicht gespeichert werden")
	}
	result.Written = true
	p.markCondition(ctx, condRoomsAssigned)
	reporter.StopProgress(fmt.Sprintf("gespeichert: %d Raumzuteilungen, %d Plätze ohne Raum", len(plannedRooms), result.UnplacedSeats))
	return result, nil
}

// assignmentsToPlannedRooms maps solver room assignments to persisted model.PlannedRoom.
func (p *Plexams) assignmentsToPlannedRooms(assignments []roomplan.RoomAssignment, roomInfo map[string]*model.Room, prePlanned map[[2]string]bool) []*model.PlannedRoom {
	out := make([]*model.PlannedRoom, 0, len(assignments))
	for _, a := range assignments {
		start := a.Start
		pr := &model.PlannedRoom{
			Starttime: &start, RoomName: a.Room, Ancode: a.Ancode, Duration: a.Duration,
			StudentsInRoom: a.Mtknrs, HandicapRoomAlone: a.Alone, BufferSeats: a.BufferSeats,
			PrePlanned: prePlanned[[2]string{fmt.Sprint(a.Ancode), a.Room}],
		}
		if room := roomInfo[a.Room]; room != nil {
			pr.Handicap = room.Handicap
		}
		if a.Alone && a.NtaMtknr != "" {
			nta := a.NtaMtknr
			pr.NtaMtknr = &nta
		}
		if pr.StudentsInRoom == nil {
			pr.StudentsInRoom = []string{}
		}
		out = append(out, pr)
	}
	return out
}

// groupUnplaced groups the per-seat unplaced list into one model.UnplacedExam per ancode
// (NTA-alone unplaced seats become their own entry with NtaMtknr set).
func groupUnplaced(seats []roomplan.UnplacedSeat) []*model.UnplacedExam {
	byAncode := make(map[int]*model.UnplacedExam)
	var order []int
	for _, s := range seats {
		u := byAncode[s.Ancode]
		if u == nil {
			start := s.Start
			u = &model.UnplacedExam{Starttime: &start, Ancode: s.Ancode, Mtknrs: []string{}}
			byAncode[s.Ancode] = u
			order = append(order, s.Ancode)
		}
		if s.Mtknr != "" {
			u.Mtknrs = append(u.Mtknrs, s.Mtknr)
		}
		if s.NtaMtknr != "" {
			nta := s.NtaMtknr
			u.NtaMtknr = &nta
		}
	}
	sort.Ints(order)
	out := make([]*model.UnplacedExam, 0, len(order))
	for _, a := range order {
		out = append(out, byAncode[a])
	}
	return out
}

// roomHardViolationTexts turns the solver's hard violations into planner-facing lines: the
// message plus the affected exams by name. Violations reported per seat repeat the same
// text, so identical lines are merged and counted.
func roomHardViolationTexts(vs []optimize.Violation, names examNamer) []string {
	count := make(map[string]int, len(vs))
	var order []string
	for _, v := range vs {
		text := v.Message
		if len(v.Refs) > 0 {
			text += ": " + names.list(v.Refs)
		}
		if count[text] == 0 {
			order = append(order, text)
		}
		count[text]++
	}
	out := make([]string, 0, len(order))
	for _, text := range order {
		if n := count[text]; n > 1 {
			text = fmt.Sprintf("%s (%d-mal)", text, n)
		}
		out = append(out, text)
	}
	return out
}

func distinctRooms(assignments []roomplan.RoomAssignment) int {
	seen := make(map[string]bool)
	for _, a := range assignments {
		seen[a.Room] = true
	}
	return len(seen)
}

func roomInfoMap(prob *roomplan.Problem) map[string]*model.Room {
	m := make(map[string]*model.Room, len(prob.Rooms))
	for i := range prob.Rooms {
		m[prob.Rooms[i].Name] = &model.Room{Name: prob.Rooms[i].Name, Handicap: prob.Rooms[i].Handicap}
	}
	return m
}

// prePlannedSet returns the set of (ancode, room) pairs that were manually pre-planned, so the
// written PlannedRoom can carry the PrePlanned flag.
func prePlannedSet(ctx context.Context, p *Plexams) map[[2]string]bool {
	out := make(map[[2]string]bool)
	pps, err := p.dbClient.PrePlannedRooms(ctx)
	if err != nil {
		return out
	}
	for _, pp := range pps {
		out[[2]string{fmt.Sprint(pp.Ancode), pp.RoomName}] = true
	}
	return out
}

func summerNote(summer bool) string {
	if summer {
		return " (Sommer: Hitzeschutz aktiv)"
	}
	return ""
}

// RoomPlanConstraints returns the read-only description of the hard/soft constraints the
// room-plan generator applies.
func (p *Plexams) RoomPlanConstraints() []optimize.Info {
	prob := &roomplan.Problem{W: roomplan.DefaultWeights()}
	return prob.Registry().Describe()
}

// warnIfAssembledExamsStale warns when the room plan is about to be generated from stale
// assembled exams: it reads exams, registrations and constraints (e.g. a Platz-Puffer just
// entered) from that cache, so a change made since the last "Generieren" is silently missing.
func (p *Plexams) warnIfAssembledExamsStale(ctx context.Context, reporter Reporter) {
	state, err := p.AssembledExamsState(ctx)
	if err != nil || state == nil || !state.Dirty {
		return
	}
	reason := ""
	if state.Reason != nil && *state.Reason != "" {
		reason = fmt.Sprintf(" (zuletzt geändert: %s)", *state.Reason)
	}
	reporter.Warnf("Die aufbereiteten Prüfungen sind veraltet%s. Die Raumplanung arbeitet mit dem alten Stand; "+
		"Änderungen seitdem, z. B. ein neuer Platz-Puffer, fehlen in diesem Lauf. Erst unter "+
		"„Aufbereitete Prüfungen“ neu generieren, dann die Räume.", reason)
}
