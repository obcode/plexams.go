package plexams

import (
	"context"
	"sort"
	"time"

	set "github.com/deckarep/golang-set/v2"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/conflictcalc"
	"github.com/rs/zerolog/log"
)

// SetExternalExamTime sets the external date/time of an exam (e.g. a MUC.DAI exam
// planned by another faculty): it computes the matching slot and stores it as the
// plan entry's externalTime. date is dd.mm.yyyy, t is HH:MM (Europe/Berlin).
func (p *Plexams) SetExternalExamTime(ctx context.Context, ancode int, date, t string) (bool, error) {
	slottime, err := time.ParseInLocation("02.01.2006 15:04", date+" "+t, time.Local)
	if err != nil {
		return false, apierr.Newf(apierr.CodeInvalidInput, "„%s %s“ ist kein gültiger Termin. Datum als TT.MM.JJJJ und Uhrzeit als SS:MM angeben, z. B. 25.01.2027 10:30.", date, t)
	}
	return p.AddExamToSlottime(ctx, ancode, slottime)
}

// SetExamTime places one of our own exams at an absolute start time (the source of
// truth). Any time is accepted; the derived day/slot follow from the current slot grid
// (0 when the time is outside the exam period). The GUI warns for non-standard times.
func (p *Plexams) SetExamTime(ctx context.Context, ancode int, starttime time.Time) (bool, error) {
	exam, err := p.AssembledExam(ctx, ancode)
	if err != nil || exam == nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("exam does not exist or does not need to be planned")
		return false, apierr.Newf(apierr.CodeNotFound, "Ancode %d ist keine aufbereitete Prüfung und lässt sich deshalb nicht einplanen. Unter „Aufbereitete Prüfungen“ neu generieren; fehlt sie dann noch, unter „Prüfungen auswählen & Vorgaben“ prüfen, ob sie geplant werden soll.", ancode)
	}
	if err := p.refuseFollower(ctx, ancode); err != nil {
		return false, err
	}
	before, err := p.dbClient.PlanEntry(ctx, ancode)
	if err != nil {
		return false, err
	}
	// A lock survives a move by hand: it says "the generator keeps this exam where
	// the planner put it", and moving it is exactly that. The generator never calls
	// this for a locked exam, so its runs are unaffected.
	entry, err := p.placeExam(ctx, ancode, starttime, false)
	if err != nil {
		return false, err
	}
	p.recordExamTimeChange(ctx, opSetExamTime, ancode, before, entry, nil)
	if entry.Locked {
		if err := p.syncLinkedPreplanExam(ctx, ancode, &starttime, true); err != nil {
			return false, err
		}
	}
	return true, nil
}

// placeExam writes the plan entry of one of our own exams at an absolute start time
// and returns what it wrote. An existing lock is kept; lock sets one. The room
// proposal of the EXaHM/SEB phase belongs to the old time and goes when the time
// changes; the phase freeze itself survives only a write that leaves the time alone.
func (p *Plexams) placeExam(ctx context.Context, ancode int, starttime time.Time, lock bool) (*model.PlanEntry, error) {
	existing, err := p.dbClient.PlanEntry(ctx, ancode)
	if err != nil {
		return nil, err
	}
	entry := &model.PlanEntry{Starttime: &starttime, Ancode: ancode, Locked: lock}
	if existing != nil {
		entry.Locked = lock || existing.Locked
		switch {
		case existing.Starttime == nil:
		case existing.Starttime.Equal(starttime):
			// Fixing an exam where it already is must not undo the phase freeze.
			entry.PhaseFixed = lock && existing.PhaseFixed
		default:
			if _, err := p.dbClient.DeleteGeneratedPrePlannedRoomsForExam(ctx, ancode); err != nil {
				log.Error().Err(err).Int("ancode", ancode).Msg("cannot remove the room proposal of a moved exam")
			}
		}
	}
	if _, err := p.dbClient.AddExamToSlot(ctx, entry); err != nil {
		return nil, err
	}
	p.syncFollowers(ctx)
	return entry, nil
}

// FixExamTime places one of our own exams at an absolute start time and locks it there
// in one step: "Terminplan generieren" keeps it. Unlike SetExamTime it does not need an
// assembled exam, so a fixed time can be set while the exams are still being selected
// -- the same locked plan entry a fixed pre-planned exam gets when it is linked to its
// ancode, without the detour through the Vorplanung.
func (p *Plexams) FixExamTime(ctx context.Context, ancode int, starttime time.Time) (*model.PlanEntry, error) {
	toPlan, err := p.dbClient.GetZPAExamsToPlan(ctx)
	if err != nil {
		return nil, err
	}
	found := false
	for _, exam := range toPlan {
		if exam.AnCode == ancode {
			found = true
			break
		}
	}
	if !found {
		return nil, apierr.Newf(apierr.CodeNotFound, "Ancode %d ist keine zu planende Prüfung und lässt sich deshalb nicht fixieren. Unter „Prüfungen auswählen & Vorgaben“ erst auf „planen“ stellen.", ancode)
	}
	constraints, err := p.dbClient.GetConstraintsForAncode(ctx, ancode)
	if err != nil {
		return nil, err
	}
	if constraints != nil && constraints.NotPlannedByMe {
		return nil, apierr.Newf(apierr.CodeInvalidInput, "Ancode %d hat die Vorgabe „nicht von mir geplant“. Den von außen vorgegebenen Termin trägst du unter „Prüfungen anderer FKs“ ein; fixieren lässt sich nur, was wir selbst planen.", ancode)
	}
	if err := p.refuseFollower(ctx, ancode); err != nil {
		return nil, err
	}
	before, err := p.dbClient.PlanEntry(ctx, ancode)
	if err != nil {
		return nil, err
	}
	entry, err := p.placeExam(ctx, ancode, starttime, true)
	if err != nil {
		return nil, wrapGerman(err, "Ancode %d ließ sich nicht fest auf %s setzen", ancode, slotLabelDE(starttime))
	}
	p.recordExamTimeChange(ctx, opFixExamTime, ancode, before, entry, nil)
	if err := p.syncLinkedPreplanExam(ctx, ancode, &starttime, true); err != nil {
		return nil, err
	}
	return entry, nil
}

// SetExamLocked locks or unlocks the time of a planned exam: "Terminplan generieren"
// keeps a locked exam where it is. An exam without a time cannot be locked.
func (p *Plexams) SetExamLocked(ctx context.Context, ancode int, locked bool) (*model.PlanEntry, error) {
	entry, err := p.dbClient.PlanEntry(ctx, ancode)
	if err != nil {
		return nil, err
	}
	if entry == nil || entry.Starttime == nil {
		return nil, apierr.Newf(apierr.CodeNotFound, "Ancode %d hat noch keinen Termin. Erst einen Termin setzen, dann fixieren: im Prüfungsplan oder in den Vorgaben der Prüfung unter „Termin fixieren“.", ancode)
	}
	if err := p.refuseFollower(ctx, ancode); err != nil {
		return nil, err
	}
	if locked {
		entry, err = p.dbClient.LockExam(ctx, ancode)
	} else {
		entry, err = p.dbClient.UnlockExam(ctx, ancode)
	}
	if err != nil {
		return nil, err
	}
	p.syncFollowers(ctx)
	if entry != nil {
		if err := p.syncLinkedPreplanExam(ctx, ancode, entry.Starttime, locked); err != nil {
			return nil, err
		}
	}
	return entry, nil
}

// syncLinkedPreplanExam carries a fix made in the plan back to the pre-planned exam
// linked to the ancode, if there is one: fixed and at the same time, or released.
// Without it the Vorplanung keeps showing a fix the planner has already released, and
// counts the exam at a time it has left. A released pre-exam keeps its time -- like
// the plan entry it is only no longer pinned.
func (p *Plexams) syncLinkedPreplanExam(ctx context.Context, ancode int, starttime *time.Time, fixed bool) error {
	all, err := p.dbClient.PreplanExams(ctx)
	if err != nil {
		return err
	}
	for _, pe := range all {
		if pe.Ancode == nil || *pe.Ancode != ancode {
			continue
		}
		sameTime := pe.PlannedStarttime != nil && starttime != nil && pe.PlannedStarttime.Equal(*starttime)
		if pe.IsFixed == fixed && (!fixed || sameTime) {
			return nil
		}
		// Read the one row again: the write replaces the whole pre-exam.
		preExam, err := p.dbClient.PreplanExam(ctx, pe.ID)
		if err != nil {
			return err
		}
		if preExam == nil {
			return nil
		}
		preExam.IsFixed = fixed
		if fixed && starttime != nil {
			t := *starttime
			preExam.PlannedStarttime = &t
		}
		if _, err := p.dbClient.ReplacePreplanExam(ctx, preExam); err != nil {
			return wrapGerman(err, "Der Termin von Ancode %d ist gespeichert, aber die verknüpfte Vorplanungs-Prüfung „%s“ ließ sich nicht angleichen", ancode, preExam.Module)
		}
		return nil
	}
	return nil
}

func (p *Plexams) AddExamToSlottime(ctx context.Context, ancode int, slottime time.Time) (bool, error) {
	// Externally owned exams (joint programs, other faculties) take any external
	// time; a ZPA exam only with the constraint "nicht von mir geplant".
	exam, err := p.dbClient.ExternalExam(ctx, ancode)
	if err != nil || exam == nil {
		exam, err = p.GetZpaExamByAncode(ctx, ancode)
		if err != nil {
			return false, apierr.Newf(apierr.CodeNotFound, "Eine Prüfung mit Ancode %d gibt es nicht.", ancode)
		}
		// ZPA exam
		constraints, err := p.ConstraintForAncode(ctx, ancode)
		if err != nil {
			log.Error().Err(err).Int("ancode", ancode).
				Msg("error while trying to get constraints")
			return false, err
		}
		// No constraints row means nobody marked the exam as planned elsewhere --
		// the same answer as an explicit false, not a nil dereference.
		if constraints == nil || !constraints.NotPlannedByMe {
			err := apierr.Newf(apierr.CodeInvalidInput, "Ancode %d plant unsere Fakultät selbst. Einen von außen vorgegebenen Termin gibt es nur für Prüfungen mit der Vorgabe „nicht von mir geplant“.", ancode)
			return false, err
		}
	}
	if exam == nil {
		err = apierr.Newf(apierr.CodeNotFound, "Eine Prüfung mit Ancode %d gibt es nicht.", ancode)
		return false, err
	}
	log.Debug().Str("module", exam.Module).Str("main-examer", exam.MainExamer).
		Time("time", slottime).Msg("adding exam to external time")

	// External exam: the absolute time is the source of truth. Its day/slot are
	// derived on read; a time outside our exam period simply has no slot.
	return p.dbClient.AddExamToSlot(ctx, &model.PlanEntry{
		Starttime: &slottime,
		Ancode:    ancode,
		Locked:    false,
		External:  true,
	})
}

// placedExamInfo is the absolute time window and campus of an exam that already has a
// place in the plan, plus whether that placement is time-fixed (locked / external /
// not-planned-by-me / phase-fixed → it will not move during generation). It is the input
// to the time-based allowed-slots computation, which must reason about a conflicting
// exam's real time window — NOT its (possibly non-existent) grid-slot ordinal, so that
// exams placed at off-grid times (e.g. an 11:00 exam of another faculty) are honoured.
type placedExamInfo struct {
	start    time.Time
	duration int // NTA-aware maximum duration (minutes)
	location string
	fixed    bool
}

// placedExamInfos returns, per ancode that is placed at an absolute time, its time window,
// campus and whether its time is fixed. Off-grid times are included (that is the whole
// point — a foreign exam at 11:00 must still block the overlapping grid slots).
func (p *Plexams) placedExamInfos(ctx context.Context) (map[int]placedExamInfo, error) {
	planEntries, err := p.PlanEntries(ctx)
	if err != nil {
		return nil, err
	}
	assembled, err := p.dbClient.GetAssembledExams(ctx)
	if err != nil {
		return nil, err
	}
	durByAncode := make(map[int]int, len(assembled))
	for _, e := range assembled {
		durByAncode[e.Ancode] = e.MaxDuration
	}
	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return nil, err
	}
	infos := make(map[int]placedExamInfo, len(planEntries))
	for _, pe := range planEntries {
		if pe.Starttime == nil {
			continue
		}
		c := constraints[pe.Ancode]
		infos[pe.Ancode] = placedExamInfo{
			start:    *pe.Starttime,
			duration: durByAncode[pe.Ancode],
			location: locationOf(c),
			fixed:    (c != nil && c.NotPlannedByMe) || pe.External || pe.Locked || pe.PhaseFixed || pe.Ancode >= externalAncodeBase,
		}
	}
	return infos, nil
}

// examGapMinutes is the configured travel/break buffer a student needs between two of
// their exams (same campus), falling back to the built-in default when unset.
func (p *Plexams) examGapMinutes() int {
	if p.semesterConfig != nil && p.semesterConfig.ExamGapMinutes > 0 {
		return p.semesterConfig.ExamGapMinutes
	}
	return defaultExamGapMinutes
}

// crossCampusGapMinutes is the configured end-to-start travel buffer a student needs between
// two exams at different campuses, falling back to the built-in default when unset.
func (p *Plexams) crossCampusGapMinutes() int {
	if p.semesterConfig != nil && p.semesterConfig.CrossCampusGapMinutes > 0 {
		return p.semesterConfig.CrossCampusGapMinutes
	}
	return defaultCrossCampusGapMinutes
}

func (p *Plexams) AllowedSlots(ctx context.Context, ancode int) ([]*model.Slot, error) {
	exam, err := p.AssembledExam(ctx, ancode)
	if err != nil || exam == nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("exam does not exist")
		return nil, err
	}
	placed, err := p.placedExamInfos(ctx)
	if err != nil {
		return nil, err
	}
	return p.allowedSlotsFor(exam, placed, p.examGapMinutes()), nil
}

// allowedSlotsFor computes the grid slots into which exam may be placed without a HARD
// time conflict, given a precomputed set of already-placed exams. It applies the exam's
// day/time constraints and then removes every candidate slot whose placement would make
// the exam's time window overlap a conflicting exam's window (location-aware travel
// buffer) — the time-based generalisation of the former "same slot" exclusion. It does no
// I/O, so a caller placing many exams (the schedule generator) can build `placed` once.
func (p *Plexams) allowedSlotsFor(exam *model.AssembledExam, placed map[int]placedExamInfo, examGap int) []*model.Slot {
	allSlots := p.semesterConfig.Slots

	if exam.Constraints != nil && exam.Constraints.FixedTime != nil {
		return []*model.Slot{matchSlotForFixedTime(allSlots, exam.Constraints.FixedTime)}
	}
	if exam.Constraints != nil && exam.Constraints.FixedDay != nil {
		return getSlotsForDay(allSlots, exam.Constraints.FixedDay)
	}

	allowedSlots := make([]*model.Slot, 0)
	if exam.Constraints != nil && exam.Constraints.PossibleDays != nil {
		for _, day := range exam.Constraints.PossibleDays {
			allowedSlots = append(allowedSlots, getSlotsForDay(allSlots, day)...)
		}
	} else {
		allowedSlots = allSlots
	}
	if exam.Constraints != nil && exam.Constraints.ExcludeDays != nil {
		for _, day := range exam.Constraints.ExcludeDays {
			allowedSlots = removeSlotsForDay(allowedSlots, day)
		}
	}

	excluded := p.overlapSlots(exam, placed, examGap)
	for _, slot := range p.semesterConfig.ForbiddenSlots {
		excluded.Add(*slot)
	}

	allowedSlotsWithConflicts := make([]*model.Slot, 0, len(allowedSlots))
	for _, slot := range allowedSlots {
		if !excluded.Contains(*slot) {
			allowedSlotsWithConflicts = append(allowedSlotsWithConflicts, slot)
		}
	}
	return allowedSlotsWithConflicts
}

func (p *Plexams) AwkwardSlots(ctx context.Context, ancode int) ([]*model.Slot, error) {
	exam, err := p.AssembledExam(ctx, ancode)
	if err != nil || exam == nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("exam does not exist")
		return nil, err
	}

	// Group the configured slots by calendar day and order each day by start time. The
	// time-neighbours (previous / next start time on the same day) replace the former
	// slot-ordinal ±1 adjacency — identical on the fixed grid, but derived purely from time.
	slotsByDay := make(map[string][]*model.Slot)
	for _, slot := range p.semesterConfig.Slots {
		key := slot.Starttime.Format("2006-01-02")
		slotsByDay[key] = append(slotsByDay[key], slot)
	}
	for key := range slotsByDay {
		day := slotsByDay[key]
		sort.Slice(day, func(i, j int) bool { return day[i].Starttime.Before(day[j].Starttime) })
	}

	placed, err := p.placedExamInfos(ctx)
	if err != nil {
		log.Error().Err(err).Int("ancode", exam.Ancode).Msg("cannot get placed exam infos")
		return nil, err
	}
	slotsWithConflicts := p.overlapSlots(exam, placed, p.examGapMinutes())

	awkwardSlots := make([]*model.Slot, 0)
	for _, slot := range slotsWithConflicts.ToSlice() {
		day := slotsByDay[slot.Starttime.Format("2006-01-02")]
		idx := -1
		for i, s := range day {
			if s.Starttime.Equal(slot.Starttime) {
				idx = i
				break
			}
		}
		if idx < 0 {
			continue
		}
		if idx-1 >= 0 {
			awkwardSlots = append(awkwardSlots, day[idx-1])
		}
		if idx+1 < len(day) {
			awkwardSlots = append(awkwardSlots, day[idx+1])
		}
	}

	return awkwardSlots, nil
}

// overlapSlots returns the grid slots into which exam may NOT be placed because doing so
// would make its time window overlap the window of one of its (already-placed)
// conflicting exams — i.e. leave a shared student less than the required travel/break
// buffer (location-aware) between the two. Unlike the former grid-ordinal lookup, it
// compares absolute time windows, so a conflicting exam placed at an off-grid time (e.g.
// 11:00) correctly blocks every grid slot that would overlap it, not just the — possibly
// non-existent — grid slot at its exact start. `placed` selects which conflicting exams
// count: the caller passes every placed exam (manual placement / GUI) or only the
// time-fixed ones (the generator, which lets its own hard separations govern the movable
// exams that can still move).
func (p *Plexams) overlapSlots(exam *model.AssembledExam, placed map[int]placedExamInfo, examGap int) set.Set[model.Slot] {
	slotSet := set.NewSet[model.Slot]()
	if exam == nil {
		return slotSet
	}
	examDur := time.Duration(exam.MaxDuration) * time.Minute
	examLoc := locationOf(exam.Constraints)
	for _, conflict := range exam.Conflicts {
		c, ok := placed[conflict.Ancode]
		if !ok {
			continue // conflicting exam not placed at an absolute time → no window to avoid
		}
		gap := effectiveGapMinutes(examGap, p.crossCampusGapMinutes(), examLoc, c.location)
		cEnd := c.start.Add(time.Duration(c.duration) * time.Minute)
		for _, slot := range p.semesterConfig.Slots {
			examEnd := slot.Starttime.Add(examDur)
			if rank, _ := conflictcalc.TimeProximity(slot.Starttime, examEnd, c.start, cEnd, gap, 0); rank == conflictcalc.ProximityRank(conflictcalc.Overlap) {
				slotSet.Add(*slot)
			}
		}
	}
	return slotSet
}

// matchSlotForFixedTime returns the grid slot whose start time matches the given
// fixed time (by day, month, hour and minute), or nil. It compares start times only;
// there is no day/slot ordinal involved.
func matchSlotForFixedTime(slots []*model.Slot, time *time.Time) *model.Slot {
	for _, slot := range slots {
		if time.Day() == slot.Starttime.Day() && time.Month() == slot.Starttime.Month() &&
			time.Hour() == slot.Starttime.Hour() && time.Minute() == slot.Starttime.Minute() {
			return slot
		}
	}
	return nil
}

func getSlotsForDay(allSlots []*model.Slot, day *time.Time) []*model.Slot {
	slots := make([]*model.Slot, 0)

	for _, slot := range allSlots {
		if day.Day() == slot.Starttime.Day() && day.Month() == slot.Starttime.Month() {
			slots = append(slots, slot)
		}
	}
	return slots
}

func removeSlotsForDay(allSlots []*model.Slot, day *time.Time) []*model.Slot {
	slots := make([]*model.Slot, 0)

	for _, slot := range allSlots {
		if day.Day() != slot.Starttime.Day() || day.Month() != slot.Starttime.Month() {
			slots = append(slots, slot)
		}
	}
	return slots
}

func (p *Plexams) ExamsWithoutSlot(ctx context.Context) ([]*model.PlannedExam, error) {
	exams, err := p.dbClient.GetAssembledExams(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get assembled exams")
		return nil, err
	}

	planEntries, err := p.dbClient.PlannedAncodes(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get planned ancodes")
		return nil, err
	}

	examsWithotSlots := make([]*model.PlannedExam, 0)

OUTER:
	for _, exam := range exams {
		for _, planEntry := range planEntries {
			if exam.Ancode == planEntry.Ancode {
				continue OUTER
			}
		}
		examsWithotSlots = append(examsWithotSlots, &model.PlannedExam{
			Ancode:           exam.Ancode,
			ZpaExam:          exam.ZpaExam,
			PrimussExams:     exam.PrimussExams,
			Constraints:      exam.Constraints,
			Conflicts:        exam.Conflicts,
			StudentRegsCount: exam.StudentRegsCount,
			Ntas:             exam.Ntas,
			MaxDuration:      exam.MaxDuration,
			DuplicateRegs:    exam.DuplicateRegs,
		})
	}

	// sort by student regs
	examsMap := make(map[int][]*model.PlannedExam)
	for _, exam := range examsWithotSlots {
		exams, ok := examsMap[exam.StudentRegsCount]
		if !ok {
			exams = make([]*model.PlannedExam, 0, 1)
		}
		examsMap[exam.StudentRegsCount] = append(exams, exam)
	}

	keys := make([]int, 0, len(examsMap))
	for key := range examsMap {
		keys = append(keys, key)
	}

	sort.Sort(sort.Reverse(sort.IntSlice(keys)))

	examsWithotSlotsSorted := make([]*model.PlannedExam, 0, len(examsWithotSlots))
	for _, key := range keys {
		examsWithotSlotsSorted = append(examsWithotSlotsSorted, examsMap[key]...)
	}

	return examsWithotSlotsSorted, nil
}

func (p *Plexams) AncodesInPlan(ctx context.Context) ([]int, error) {
	return p.dbClient.AncodesInPlan(ctx)
}

// ExamsAt returns all planned exams whose PlanEntry.Starttime equals starttime.
func (p *Plexams) ExamsAt(ctx context.Context, starttime time.Time) ([]*model.PlannedExam, error) {
	return p.dbClient.ExamsAt(ctx, starttime)
}

func (p *Plexams) PreExamsAt(ctx context.Context, starttime time.Time) ([]*model.PreExam, error) {
	planEntries, err := p.dbClient.PlanEntriesAt(ctx, starttime)
	if err != nil {
		log.Error().Err(err).Time("starttime", starttime).Msg("cannot get plan entries in slot")
		return nil, err
	}
	if len(planEntries) == 0 {
		return nil, nil
	}

	preExams := make([]*model.PreExam, 0, len(planEntries))
	for _, planEntry := range planEntries {
		exam, err := p.ExamByAncode(ctx, planEntry.Ancode)
		if err != nil {
			log.Error().Err(err).Int("ancode", planEntry.Ancode).Msg("cannot get exam (neither ZPA nor non-ZPA)")
			return nil, err
		}
		constraints, err := p.ConstraintForAncode(ctx, planEntry.Ancode)
		if err != nil {
			log.Error().Err(err).Int("ancode", planEntry.Ancode).Msg("cannot get constraints")
			return nil, err
		}
		planEntry, err := p.dbClient.PlanEntry(ctx, exam.AnCode)
		if err != nil {
			log.Error().Err(err).Int("ancode", exam.AnCode).Msg("cannot get plan entry")
		}
		preExams = append(preExams, &model.PreExam{
			ZpaExam:     exam,
			Constraints: constraints,
			PlanEntry:   planEntry,
		})
	}

	return preExams, nil
}

func (p *Plexams) SlotForAncode(ctx context.Context, ancode int) (*model.Slot, error) {
	planEntry, err := p.dbClient.PlanEntry(ctx, ancode)
	if err != nil {
		log.Error().Err(err).Int("ancode", ancode).Msg("cannot get plan entry for exam")
		return nil, err
	}
	if planEntry == nil || planEntry.Starttime == nil {
		return nil, nil
	}
	// A start time not on the grid (e.g. an external exam whose time lies outside our
	// exam period) is not an error — the exam simply has no slot.
	for _, slot := range p.semesterConfig.Slots {
		if slot.Starttime.Equal(*planEntry.Starttime) {
			return slot, nil
		}
	}

	return nil, nil
}

func (p *Plexams) LockPlan(ctx context.Context) error {
	return p.dbClient.LockPlan(ctx)
}
