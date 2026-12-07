package plexams

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/examplan"
	"github.com/rs/zerolog/log"
)

// tbauRoomOf turns a room record into the solver's view of a booked T-building room,
// with reductionPct of its seats kept free.
func tbauRoomOf(room *model.Room, reductionPct int) examplan.TbauRoom {
	tr := examplan.TbauRoom{
		Name:   room.Name,
		Seats:  room.Seats,
		Usable: tbauUsableSeats(room.Seats, reductionPct),
		Exahm:  room.Exahm,
		Seb:    room.Seb,
	}
	if room.Seb {
		sebSeats := room.Seats
		if room.SebSeats != nil && *room.SebSeats < sebSeats {
			sebSeats = *room.SebSeats
		}
		tr.SebUsable = tbauUsableSeats(sebSeats, reductionPct)
		tr.Borrow = tbauBorrowableSeats(room.Seats, tr.Usable, sebSeats, tr.SebUsable)
	}
	return tr
}

// noExahmBookingReason explains why an EXaHM unit has no start time at all. "No booking is
// long enough" alone sent the planner looking in the wrong place: usually bookings exist,
// just not at a time this exam may have -- or the one time that would work is taken by an
// exam with a fixed time that shares students with it. base are the slot indices the exam
// is allowed (constraints and fixed conflicting exams already applied); covered tells
// whether our T-building booking at a start time is long and large enough.
func (p *Plexams) noExahmBookingReason(ctx context.Context, exams []*model.AssembledExam, base []int, slots []examplan.Slot,
	placedFixed map[int]placedExamInfo, gapMin int, covered func(time.Time) bool) string {
	allowed := 0
	inBase := make(map[time.Time]bool, len(base))
	for _, idx := range base {
		if idx >= 0 && idx < len(slots) {
			allowed++
			inBase[slots[idx].Start] = true
		}
	}
	reason := fmt.Sprintf("an keinem der %d erlaubten Termine ist der T-Bau für uns lang genug (Prüfungsdauer samt Vor- und Nachlauf) und mit genug Plätzen gebucht", allowed)

	// start times that would work for the booking but are closed by a fixed conflicting exam
	blockedBy := make(map[time.Time]map[int]bool)
	for _, e := range exams {
		for _, s := range p.allowedSlotsFor(e, nil, gapMin) {
			if s == nil || inBase[s.Starttime] || !covered(s.Starttime) {
				continue
			}
			for _, c := range e.Conflicts {
				f, ok := placedFixed[c.Ancode]
				if !ok || c.NumberOfStuds == 0 {
					continue
				}
				mine := time.Duration(e.MaxDuration+gapMin) * time.Minute
				theirs := time.Duration(f.duration+gapMin) * time.Minute
				if s.Starttime.Before(f.start.Add(theirs)) && f.start.Before(s.Starttime.Add(mine)) {
					if blockedBy[s.Starttime] == nil {
						blockedBy[s.Starttime] = make(map[int]bool)
					}
					blockedBy[s.Starttime][c.Ancode] = true
				}
			}
		}
	}
	if len(blockedBy) == 0 {
		return reason
	}
	starts := make([]time.Time, 0, len(blockedBy))
	for s := range blockedBy {
		starts = append(starts, s)
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i].Before(starts[j]) })
	names := p.newExamNamer(ctx, nil)
	parts := make([]string, 0, len(starts))
	for _, s := range starts {
		ancodes := make([]int, 0, len(blockedBy[s]))
		for a := range blockedBy[s] {
			ancodes = append(ancodes, a)
		}
		sort.Ints(ancodes)
		parts = append(parts, fmt.Sprintf("%s (dort liegt mit festem Termin: %s)", slotLabelDE(s), names.list(ancodes)))
	}
	return reason + ". Gebucht und groß genug wäre " + strings.Join(parts, "; ") +
		" – wegen gemeinsamer Studierender geht das nicht gleichzeitig. Abhilfe: den T-Bau zu einem weiteren erlaubten Termin buchen oder die Prüfung mit festem Termin verlegen"
}

// roomsPhaseDetail turns a solved EXaHM/SEB phase into the detailed report: for every start
// time that matters, the booked T-building rooms and which exam sits where. It is built
// from the same allocation the room proposal is saved from, so what the planner reads is
// what room planning will get. The second result is that proposal (generated pre-planned
// rooms); the third lists EXaHM exams the allocation could not seat completely, which is a
// hard violation the solver's seat arithmetic should already have prevented.
func (p *Plexams) roomsPhaseDetail(ctx context.Context, prob *examplan.Problem, st *examplan.State, info *examPlanBuildInfo) (*model.ExamRoomsPhaseDetail, []*model.PrePlannedRoom, []string) {
	names := p.newExamNamer(ctx, nil)
	exams, err := p.AssembledExams(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot read exams for the EXaHM/SEB phase report")
	}
	examByAncode := make(map[int]*model.AssembledExam, len(exams))
	for _, e := range exams {
		examByAncode[e.Ancode] = e
	}

	// rooms the planner pinned by hand: honoured first, and never overwritten
	manual := make(map[int][]examplan.RoomSeats)
	if pre, err := p.dbClient.PrePlannedRooms(ctx); err == nil {
		for _, pp := range pre {
			if pp.Generated || pp.Reserve || pp.Mtknr != nil {
				continue
			}
			seats := 0
			if pp.Seats != nil {
				seats = *pp.Seats
			} else if r := p.roomInfo[pp.RoomName]; r != nil {
				seats = r.Seats
			}
			manual[pp.Ancode] = append(manual[pp.Ancode], examplan.RoomSeats{Room: pp.RoomName, Seats: seats})
		}
	} else {
		log.Error().Err(err).Msg("cannot read pre-planned rooms for the EXaHM/SEB phase report")
	}

	type slotExam struct {
		ancode      int
		carriedOver bool
	}
	bySlot := make(map[int][]slotExam)
	for u := range prob.Units {
		s := st.SlotOf[u]
		if s < 0 {
			continue
		}
		for _, a := range prob.Units[u].Ancodes {
			if _, ok := info.exams[a]; !ok {
				continue
			}
			bySlot[s] = append(bySlot[s], slotExam{ancode: a})
			for _, t := range info.overrun[[2]int{u, s}] {
				bySlot[t] = append(bySlot[t], slotExam{ancode: a, carriedOver: true})
			}
		}
	}

	slotIdxs := make([]int, 0, len(prob.Slots))
	for s := range prob.Slots {
		if len(bySlot[s]) > 0 || len(info.slotRooms[s]) > 0 {
			slotIdxs = append(slotIdxs, s)
		}
	}
	sort.Slice(slotIdxs, func(i, j int) bool { return prob.Slots[slotIdxs[i]].Start.Before(prob.Slots[slotIdxs[j]].Start) })

	detail := &model.ExamRoomsPhaseDetail{
		ReductionPercent: info.reductionPct,
		RbauSebSeats:     info.rbauSebSeats,
		BorrowSeats:      info.borrowSeats,
		Slots:            make([]*model.ExamRoomsPhaseSlot, 0, len(slotIdxs)),
		Warnings:         []string{},
	}
	// window is the time an exam needs its rooms, counted from its own start.
	window := func(ancode int, start time.Time) (time.Time, time.Time) {
		ei := info.exams[ancode]
		return start.Add(-ei.pre), start.Add(time.Duration(ei.durMin)*time.Minute + ei.post)
	}
	ownStart := make(map[int]time.Time)
	for u := range prob.Units {
		if s := st.SlotOf[u]; s >= 0 {
			for _, a := range prob.Units[u].Ancodes {
				ownStart[a] = prob.Slots[s].Start
			}
		}
	}
	var proposal []*model.PrePlannedRoom
	var problems []string
	ownRooms := make(map[int][]examplan.RoomSeats) // ancode -> rooms at its own start time

	for _, s := range slotIdxs {
		list := bySlot[s]
		sort.Slice(list, func(i, j int) bool { return list[i].ancode < list[j].ancode })
		rooms := info.slotRooms[s]
		if len(rooms) == 0 {
			// Only exams that started earlier and are still in their rooms, and nothing
			// booked for this start time: there is nothing to decide or to show here.
			onlyCarried := true
			for _, se := range list {
				onlyCarried = onlyCarried && se.carriedOver
			}
			if onlyCarried {
				continue
			}
		}
		in := make([]examplan.TbauExam, 0, len(list))
		for _, se := range list {
			ei := info.exams[se.ancode]
			te := examplan.TbauExam{Ancode: se.ancode, Seats: ei.seats, Exahm: ei.exahm}
			if se.carriedOver {
				te.Pinned = ownRooms[se.ancode] // it stays where it sat when it started
			} else {
				te.Pinned = manual[se.ancode]
				// Rooms whose booking covers the exam's whole window come first: a room
				// booked from 09:30 is no use to an exam that needs an hour of setup
				// before its 10:00 start.
				if ei.durMin > 0 && len(info.exahmIntervals) > 0 {
					from, until := window(se.ancode, prob.Slots[s].Start)
					te.Preferred = make(map[string]bool)
					for _, iv := range info.exahmIntervals {
						if !iv.from.After(from) && !iv.until.Before(until) {
							te.Preferred[iv.room] = true
						}
					}
				}
			}
			in = append(in, te)
		}
		placements := examplan.AllocateTbau(rooms, in, info.borrowSeats)

		slot := &model.ExamRoomsPhaseSlot{Starttime: prob.Slots[s].Start}
		roomOut := make(map[string]*model.ExamRoomsPhaseRoom, len(rooms))
		for _, r := range rooms {
			ro := &model.ExamRoomsPhaseRoom{Name: r.Name, Seats: r.Seats, UsableSeats: r.Usable, Exahm: r.Exahm, Seb: r.Seb, Exams: []*model.ExamRoomsPhaseSeats{}}
			roomOut[r.Name] = ro
			slot.Rooms = append(slot.Rooms, ro)
			slot.TbauUsable += r.Usable
		}
		if slot.Rooms == nil {
			slot.Rooms = []*model.ExamRoomsPhaseRoom{}
		}
		for i, se := range list {
			ei, pl := info.exams[se.ancode], placements[i]
			ex := &model.ExamRoomsPhaseExam{
				Ancode: se.ancode, Kind: "SEB", Seats: ei.seats, Fixed: ei.fixed, CarriedOver: se.carriedOver,
				Rooms: []*model.ExamRoomsPhaseRoomSeats{},
			}
			ex.RoomsFrom, ex.RoomsUntil = window(se.ancode, ownStart[se.ancode])
			if !se.carriedOver && in[i].Preferred != nil {
				short := make([]string, 0)
				for _, rs := range pl.Rooms {
					if !in[i].Preferred[rs.Room] {
						short = append(short, rs.Room)
					}
				}
				if len(short) > 0 {
					detail.Warnings = append(detail.Warnings, fmt.Sprintf("%s braucht die Räume von %s bis %s (mit Vor- und Nachlauf). Dafür nicht durchgehend gebucht: %s. Buchung verlängern oder Vor-/Nachlauf prüfen.",
						names.name(se.ancode), ex.RoomsFrom.Format("15:04"), ex.RoomsUntil.Format("15:04"), strings.Join(short, ", ")))
				}
			}
			if ei.exahm {
				ex.Kind = "EXAHM"
			}
			if e := examByAncode[se.ancode]; e != nil && e.ZpaExam != nil {
				ex.Module, ex.MainExamer = e.ZpaExam.Module, e.ZpaExam.MainExamer
			}
			for _, rs := range pl.Rooms {
				ex.Rooms = append(ex.Rooms, &model.ExamRoomsPhaseRoomSeats{Room: rs.Room, Seats: rs.Seats})
				if ro := roomOut[rs.Room]; ro != nil {
					ro.Used += rs.Seats
					ro.Exams = append(ro.Exams, &model.ExamRoomsPhaseSeats{Ancode: se.ancode, Seats: rs.Seats})
				}
				slot.TbauUsed += rs.Seats
				if ei.exahm {
					slot.ExahmUsed += rs.Seats
				} else {
					slot.SebTbauUsed += rs.Seats
				}
			}
			if se.carriedOver {
				// Started earlier and still in its rooms. Whether those are booked long
				// enough is the booking-window check of its own start time, not a seat
				// question of this one -- so nothing to report here.
				if len(ex.Rooms) == 0 {
					for _, rs := range ownRooms[se.ancode] {
						ex.Rooms = append(ex.Rooms, &model.ExamRoomsPhaseRoomSeats{Room: rs.Room, Seats: rs.Seats})
					}
				}
			} else if ei.exahm {
				if pl.Overflow > 0 {
					problems = append(problems, fmt.Sprintf("%s: für %s fehlen %d EXaHM-Plätze im T-Bau", slotLabelDE(prob.Slots[s].Start), names.name(se.ancode), pl.Overflow))
				}
			} else {
				ex.RbauSeats = pl.Overflow
				slot.RbauUsed += pl.Overflow
			}
			for _, rs := range pl.Reserve {
				ex.ReserveSeats += rs.Seats
				slot.ReserveUsed += rs.Seats
				if ro := roomOut[rs.Room]; ro != nil {
					ro.ReserveUsed += rs.Seats
				}
			}
			slot.Exams = append(slot.Exams, ex)

			if !se.carriedOver {
				ownRooms[se.ancode] = pl.Rooms
				pinned := make(map[string]bool, len(manual[se.ancode]))
				for _, m := range manual[se.ancode] {
					pinned[m.Room] = true
				}
				for _, rs := range pl.Rooms {
					if pinned[rs.Room] {
						continue // the planner's own entry already says so
					}
					seats := rs.Seats
					proposal = append(proposal, &model.PrePlannedRoom{Ancode: se.ancode, RoomName: rs.Room, Seats: &seats, Generated: true})
				}
			}
		}
		if slot.Exams == nil {
			slot.Exams = []*model.ExamRoomsPhaseExam{}
		}
		if slot.RbauUsed > info.rbauSebSeats {
			problems = append(problems, fmt.Sprintf("%s: %d SEB-Plätze müssten in den R-Bau, dort gibt es nur %d", slotLabelDE(prob.Slots[s].Start), slot.RbauUsed, info.rbauSebSeats))
		}
		detail.Slots = append(detail.Slots, slot)
	}

	detail.Assumptions = roomsPhaseAssumptions(info, names)
	return detail, proposal, problems
}

// roomsPhaseAssumptions spells out, for the planner, what the EXaHM/SEB phase took for
// granted. Shown next to the result, because a plan is only as good as these.
func roomsPhaseAssumptions(info *examPlanBuildInfo, names examNamer) []string {
	out := make([]string, 0, 8)
	if info.reductionPct > 0 {
		out = append(out, fmt.Sprintf("Von jedem T-Bau-Raum bleiben %d %% der Plätze frei (defekte Rechner); die Zahl „nutzbar“ ist bereits abgezogen und je Raum abgerundet.", info.reductionPct))
	} else {
		out = append(out, "Die T-Bau-Räume werden voll belegt (kein Abzug für defekte Rechner eingestellt).")
	}
	out = append(out,
		"Als T-Bau-Kapazität zählen nur unsere eigenen, bestätigten Anny-Buchungen, die den ganzen Termin abdecken.",
		"EXaHM-Prüfungen gehen nur in EXaHM-Räume im T-Bau und werden zuerst gesetzt. SEB-Prüfungen bekommen die Plätze, die danach im T-Bau frei sind.",
		fmt.Sprintf("SEB-Plätze, die nicht mehr in den T-Bau passen, gehen in die SEB-Räume im R-Bau – je Termin höchstens %d Plätze. Ob die R-Bau-Räume zu der Zeit frei sind, prüft erst die Raumplanung.", info.rbauSebSeats),
	)
	if info.borrowSeats > 0 && info.reductionPct > 0 {
		plural := "SEB-Plätze"
		if info.borrowSeats == 1 {
			plural = "SEB-Platz"
		}
		out = append(out, fmt.Sprintf("Ausnahme für einen kleinen Rest: Passen an einem Termin höchstens %d %s nicht mehr in den T-Bau, bleiben sie dort und nehmen Plätze, die sonst frei gehalten werden – je Raum höchstens die Hälfte davon. Für so wenige Studierende wird kein R-Bau-Raum geöffnet.", info.borrowSeats, plural))
	} else {
		out = append(out, "Auch ein einzelner SEB-Platz, der nicht mehr in den T-Bau passt, geht in den R-Bau (Einstellung „Kleiner Überlauf bleibt im T-Bau“ steht auf 0 oder es wird kein Platz frei gehalten).")
	}
	out = append(out,
		"Prüfungen dürfen sich einen Raum teilen. Vor- und Nachlauf sind je 30 Minuten, sofern bei der Prüfung nichts anderes eingetragen ist.",
		"Zeitverlängerung bei Nachteilsausgleich ist nicht eingerechnet; dafür in der Raumplanung einen eigenen Raum vorsehen.",
	)
	fixed := make([]int, 0)
	for a, ei := range info.exams {
		if ei.fixed {
			fixed = append(fixed, a)
		}
	}
	if len(fixed) > 0 {
		sort.Ints(fixed)
		out = append(out, "Mit festem Termin übernommen (nicht verschoben, Plätze mitgezählt): "+names.list(fixed)+".")
	}
	if len(info.offGridFixed) > 0 {
		out = append(out, "Fester Termin außerhalb der Startzeiten – die Plätze sind an den überlappenden Terminen abgezogen: "+names.list(info.offGridFixed)+".")
	}
	out = append(out, "Die Raumzuordnung ist ein Vorschlag. Beim Speichern wird er als vorgeplante Räume abgelegt und von der Raumplanung übernommen; von Hand vorgeplante Räume bleiben unverändert.")
	return out
}

// roomsPhaseOverTimeWarnings checks the EXaHM exams against the bookings over TIME rather
// than per start time: an exam with a long Vor- or Nachlauf keeps its rooms into the
// neighbouring start time, and a booking may be shorter than the exam's own buffers ask
// for. These are hints, not hard violations -- a planner who fixed such an exam by hand
// has decided it, and blocking the whole run for it would help nobody.
func (p *Plexams) roomsPhaseOverTimeWarnings(prob *examplan.Problem, st *examplan.State, info *examPlanBuildInfo, names examNamer) []string {
	var exams []cumExam
	for u := range prob.Units {
		s := st.SlotOf[u]
		if s < 0 {
			continue
		}
		for _, a := range prob.Units[u].Ancodes {
			ei, ok := info.exams[a]
			if !ok || !ei.exahm || ei.durMin == 0 {
				continue
			}
			start := prob.Slots[s].Start
			exams = append(exams, cumExam{id: a, seats: ei.seats, exahm: true,
				from: start.Add(-ei.occPre), to: start.Add(time.Duration(ei.durMin)*time.Minute + ei.occPost)})
		}
	}
	seen := make(map[string]bool)
	var out []string
	for _, o := range cumulativeOverloads(exams, info.exahmIntervals, false) {
		if !o.exahm {
			continue
		}
		ids := append([]int(nil), o.examIDs...)
		sort.Ints(ids)
		msg := fmt.Sprintf("%s, %s–%s: %d EXaHM-Plätze gleichzeitig belegt, gebucht und nutzbar sind dann %d (%s). Vor-/Nachlauf oder Buchungszeit prüfen.",
			slotLabelDE(o.from), o.from.Format("15:04"), o.to.Format("15:04"), o.demand, o.seats, names.list(ids))
		key := fmt.Sprintf("%s|%v", o.from.Format("2006-01-02"), ids)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, msg)
	}
	return out
}

// RememberExamRoomsPhaseRun keeps the report of an EXaHM/SEB phase run that just
// finished, dry or written, so the page can show it again after it was closed. It
// replaces the report of the run before it.
func (p *Plexams) RememberExamRoomsPhaseRun(ctx context.Context, report *model.ExamScheduleReport, startedBy string) error {
	return p.dbClient.SaveExamRoomsPhaseRun(ctx, &model.ExamRoomsPhaseRun{
		FinishedAt: time.Now(),
		StartedBy:  startedBy,
		Report:     report,
	})
}

// LastExamRoomsPhaseRun returns the kept report of the last EXaHM/SEB phase run, or
// nil when there was none in this semester.
func (p *Plexams) LastExamRoomsPhaseRun(ctx context.Context) (*model.ExamRoomsPhaseRun, error) {
	return p.dbClient.ExamRoomsPhaseRun(ctx)
}
