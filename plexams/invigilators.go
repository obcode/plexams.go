package plexams

import (
	"context"
	"errors"
	"math"
	"slices"
	"sort"
	"time"

	set "github.com/deckarep/golang-set/v2"
	"github.com/jackc/pgx/v5"
	"github.com/obcode/plexams.go/db"
	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/invigcalc"
	"github.com/obcode/plexams.go/plexams/invigplan"
	"github.com/obcode/plexams.go/zpa"
	"github.com/rs/zerolog/log"
)

// --- time-keyed lookup helpers (slotless migration) ---------------------------
//
// These derive their results from the entity's absolute Starttime instead of the
// day/slot ordinals. They filter the existing "get all" DB reads by Starttime, so
// no day/slot coordinate is needed. They are the local stand-ins for the shared
// p.PlannedRoomsAt / p.ExamsAt / db.GetInvigilationsAt / db.GetInvigilatorAt
// methods that other clusters will eventually provide.

// plannedRoomsAt returns all planned rooms whose exam starts at start.
func (p *Plexams) plannedRoomsAt(ctx context.Context, start time.Time) ([]*model.PlannedRoom, error) {
	all, err := p.dbClient.PlannedRooms(ctx)
	if err != nil {
		return nil, err
	}
	rooms := make([]*model.PlannedRoom, 0)
	for _, r := range all {
		if r.Starttime != nil && r.Starttime.Equal(start) {
			rooms = append(rooms, r)
		}
	}
	return rooms, nil
}

// plannedRoomNamesAt returns the distinct room names planned at start.
func (p *Plexams) plannedRoomNamesAt(ctx context.Context, start time.Time) ([]string, error) {
	rooms, err := p.plannedRoomsAt(ctx, start)
	if err != nil {
		return nil, err
	}
	names := set.NewSet[string]()
	for _, r := range rooms {
		names.Add(r.RoomName)
	}
	namesSlice := names.ToSlice()
	sort.Strings(namesSlice)
	return namesSlice, nil
}

// examsAt returns the planned exams starting at start (mirrors db.ExamsInSlot,
// keyed by absolute time instead of day/slot).
func (p *Plexams) examsAt(ctx context.Context, start time.Time) ([]*model.PlannedExam, error) {
	planEntries, err := p.dbClient.PlanEntries(ctx)
	if err != nil {
		return nil, err
	}
	exams := make([]*model.PlannedExam, 0)
	for _, planEntry := range planEntries {
		if planEntry.Starttime == nil || !planEntry.Starttime.Equal(start) {
			continue
		}
		exam, err := p.dbClient.GetAssembledExam(ctx, planEntry.Ancode)
		if errors.Is(err, pgx.ErrNoRows) {
			// one orphan plan entry must not take down the whole slot (see
			// db.ExamsAt); ValidateDBPlanEntries reports it to the planner.
			log.Warn().Int("ancode", planEntry.Ancode).Time("starttime", start).
				Msg("plan entry without assembled exam, skipping it")
			continue
		}
		if err != nil {
			log.Error().Err(err).Int("ancode", planEntry.Ancode).Msg("cannot get exam")
			return nil, err
		}
		rooms, err := p.dbClient.PlannedRoomsForAncode(ctx, planEntry.Ancode)
		if err != nil {
			log.Error().Err(err).Int("ancode", planEntry.Ancode).Msg("cannot get rooms")
			return nil, err
		}
		exams = append(exams, &model.PlannedExam{
			Ancode:           exam.Ancode,
			ZpaExam:          exam.ZpaExam,
			PrimussExams:     exam.PrimussExams,
			Constraints:      exam.Constraints,
			Conflicts:        exam.Conflicts,
			StudentRegsCount: exam.StudentRegsCount,
			Ntas:             exam.Ntas,
			MaxDuration:      exam.MaxDuration,
			DuplicateRegs:    exam.DuplicateRegs,
			PlanEntry:        planEntry,
			PlannedRooms:     rooms,
		})
	}
	return exams, nil
}

// invigilationsAt returns the invigilations for a room (or "reserve") at start,
// mirroring db.GetInvigilationInSlot but keyed by absolute time.
func (p *Plexams) invigilationsAt(ctx context.Context, roomname string, start time.Time) ([]*model.Invigilation, error) {
	all, err := p.dbClient.GetAllInvigilations(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]*model.Invigilation, 0)
	for _, inv := range all {
		if inv.Starttime == nil || !inv.Starttime.Equal(start) {
			continue
		}
		if roomname == "reserve" {
			if inv.RoomName == nil && inv.IsReserve {
				result = append(result, inv)
			}
			continue
		}
		if inv.RoomName != nil && *inv.RoomName == roomname && !inv.IsReserve {
			result = append(result, inv)
		}
	}
	return result, nil
}

// invigilatorAt returns the invigilator (teacher) assigned to a room at start,
// mirroring db.GetInvigilatorForRoom but keyed by absolute time.
func (p *Plexams) invigilatorAt(ctx context.Context, roomname string, start time.Time) (*model.Teacher, error) {
	all, err := p.dbClient.GetAllInvigilations(ctx)
	if err != nil {
		return nil, err
	}
	for _, inv := range all {
		if inv.Starttime == nil || !inv.Starttime.Equal(start) {
			continue
		}
		if inv.RoomName != nil && *inv.RoomName == roomname {
			return p.dbClient.GetTeacher(ctx, inv.InvigilatorID)
		}
	}
	return nil, nil
}

func (p *Plexams) InvigilatorsWithReq(ctx context.Context) ([]*model.Invigilator, error) {
	teachers, err := p.getInvigilators(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get teachers")
		return nil, err
	}

	isNotInvigilator, constraintsMap, err := p.notInvigilating(ctx)
	if err != nil {
		return nil, err
	}

	invigilators := make([]*model.Invigilator, 0, len(teachers))
	for _, teacher := range teachers {
		if isNotInvigilator(teacher.ID) {
			log.Debug().Str("name", teacher.Shortname).Msg("is not invigilator")
			continue
		}

		invigilator, err := p.buildInvigilator(ctx, teacher, constraintsMap[teacher.ID])
		if err != nil {
			return nil, err
		}
		invigilators = append(invigilators, invigilator)
	}

	return invigilators, nil
}

// InvigilatorsExcludedByConfig returns the invigilators who WOULD do invigilation
// duty (they are in the pool and their computed factor is > 0) but are excluded
// solely because invigilatorConstraints.<id>.isNotInvigilator is set in the
// semester config. People who are out anyway (factor 0, e.g. full free semester)
// are not returned here.
func (p *Plexams) InvigilatorsExcludedByConfig(ctx context.Context) ([]*model.Invigilator, error) {
	teachers, err := p.getInvigilators(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get teachers")
		return nil, err
	}

	isNotInvigilator, constraintsMap, err := p.notInvigilating(ctx)
	if err != nil {
		return nil, err
	}

	excluded := make([]*model.Invigilator, 0)
	for _, teacher := range teachers {
		if !isNotInvigilator(teacher.ID) {
			continue
		}
		invigilator, err := p.buildInvigilator(ctx, teacher, constraintsMap[teacher.ID])
		if err != nil {
			return nil, err
		}
		if invigilator.Requirements != nil && invigilator.Requirements.Factor > 0 {
			excluded = append(excluded, invigilator)
		}
	}

	return excluded, nil
}

// buildInvigilator assembles the full invigilator (requirements, factor, exam
// times, config time windows) for one teacher, independent of whether the
// teacher is excluded by config.
func (p *Plexams) buildInvigilator(ctx context.Context, teacher *model.Teacher, constraints *model.InvigilatorConstraints) (*model.Invigilator, error) {
	reqs, err := p.dbClient.GetInvigilatorRequirements(ctx, teacher.ID)
	if err != nil {
		log.Error().Err(err).Str("teacher", teacher.Shortname).Msg("cannot get requirements for teacher")
	}

	// Requirements aus dem ZPA können noch fehlen. Dann planen wir mit
	// Standard-Anforderungen (Vollzeit, keine angerechneten Beiträge) und
	// merken uns über FromZpa, dass die echten Anforderungen noch fehlen.
	fromZPA := reqs != nil
	if reqs == nil {
		reqs = &zpa.SupervisorRequirements{PartTime: 1.0}
	}

	// Additional per-invigilator constraints come from the DB (managed via the
	// GUI), merged on top of the ZPA requirements.
	var timeWindows []*model.InvigilationTimeWindow
	if constraints != nil {
		timeWindows = constraints.TimeWindows
	}

	// ExcludedDates: the (≤3) whole days from the ZPA (stored as "02.01.06"
	// strings) plus the additional ones from the DB constraints.
	loc, _ := time.LoadLocation("Europe/Berlin")
	excludedDates := make([]*time.Time, 0, len(reqs.ExcludedDates))
	for _, day := range reqs.ExcludedDates {
		t, err := time.ParseInLocation("02.01.06", day, loc)
		if err != nil {
			log.Error().Err(err).Str("day", day).Msg("cannot parse date")
		} else {
			excludedDates = append(excludedDates, &t)
		}
	}
	if constraints != nil {
		for i := range constraints.ExcludedDates {
			d := constraints.ExcludedDates[i]
			excludedDates = append(excludedDates, &d)
		}
	}

	excludedDays := p.datesToDay(excludedDates)

	examTimes := make([]*model.ExamTime, 0)
	examStarttimes := make([]*time.Time, 0)
	exams, err := p.AssembledExamsForExamer(ctx, teacher.ID)
	if err != nil {
		log.Error().Err(err).Str("name", teacher.Shortname).Msg("cannit get exams by main examer")
	} else {
		for _, exam := range exams {
			planEntry, err := p.dbClient.PlanEntry(ctx, exam.Ancode)
			if err != nil {
				log.Error().Err(err).Int("ancode", exam.Ancode).Msg("cannot get plan entry for ancode")
			}
			if planEntry != nil {
				// An exam outside the exam period (außerhalb des
				// Prüfungszeitraums) is either not placed at all or placed by
				// another faculty; it has no slot time of ours and contributes no
				// exam time for the invigilator.
				if planEntry.Starttime == nil || planEntry.External {
					continue
				}
				starttime := *planEntry.Starttime
				endtime := starttime.Add(time.Duration(exam.MaxDuration) * time.Minute)
				examTimes = append(examTimes, &model.ExamTime{
					From:  starttime,
					Until: endtime,
				})
				examStarttimes = append(examStarttimes, &starttime)
			}
		}
	}

	factor := 1.0 * reqs.PartTime

	if reqs.OvertimeThisSemester != 0 {
		factor *= reqs.OvertimeThisSemester
	}

	if reqs.FreeSemester == 0.5 {
		factor *= 0.5
	}

	if reqs.FreeSemester == 1.0 ||
		reqs.OvertimeLastSemester != 0 && reqs.FreeSemester == 0.5 {
		factor = 0.0
	}

	log.Debug().Str("name", teacher.Shortname).Float64("faktor", factor).
		Msg("Faktor für Aufsichten")

	return &model.Invigilator{
		Teacher: teacher,
		Requirements: &model.InvigilatorRequirements{
			ExcludedDates:          excludedDates,
			ExcludedDays:           excludedDays,
			ExamTimes:              examTimes,
			ExamDays:               p.datesToDay(examStarttimes),
			PartTime:               reqs.PartTime,
			OralExamsContribution:  reqs.OralExamsContribution,
			LiveCodingContribution: reqs.LivecodingContribution,
			MasterContribution:     reqs.MasterContribution,
			FreeSemester:           reqs.FreeSemester,
			OvertimeLastSemester:   reqs.OvertimeLastSemester,
			OvertimeThisSemester:   reqs.OvertimeThisSemester,
			AllContributions:       reqs.OralExamsContribution + reqs.LivecodingContribution + reqs.MasterContribution,
			Factor:                 factor,
			FromZpa:                fromZPA,
			TimeWindows:            timeWindows,
		},
	}, nil
}

func (p *Plexams) datesToDay(dates []*time.Time) []int {
	days := set.NewSet[int]()
	for _, date := range dates {
		for i, day := range p.semesterConfig.Days {
			if sameDate(day.Date, date.In(time.Local)) {
				days.Add(i + 1)
			}
		}
	}
	daysSlice := days.ToSlice()
	sort.Ints(daysSlice)
	return daysSlice
}

func (p *Plexams) GetInvigilationTodos(ctx context.Context) (*model.InvigilationTodos, error) {
	todos, err := p.dbClient.GetInvigilationTodos(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get invigilation todos")
		return nil, err
	}
	if todos == nil {
		return p.PrepareInvigilationTodos(ctx)
	}

	err = p.AddInvigilatorsToInvigilationTodos(ctx, todos)
	if err != nil {
		log.Error().Err(err).Msg("cannot add invigilators to invigilation todos")
		return nil, err
	}

	err = p.dbClient.CacheInvigilatorTodos(ctx, todos)
	if err != nil {
		log.Error().Err(err).Msg("cannot cache invigilation todos")
		return nil, err
	}

	return todos, nil
}

func (p *Plexams) PrepareInvigilationTodos(ctx context.Context) (*model.InvigilationTodos, error) {
	selfInvigilations, err := p.MakeSelfInvigilations(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get self invigilations")
	}

	todos := model.InvigilationTodos{}

	for _, slot := range p.semesterConfig.Slots {
		roomsInSlot, err := p.plannedRoomsAt(ctx, slot.Starttime)
		if err != nil {
			log.Error().Err(err).Time("start", slot.Starttime).
				Msg("cannot get rooms for slot")
		} else {
			if len(roomsInSlot) == 0 {
				continue
			}
			roomMap := make(map[string]int)
		OUTER:
			for _, room := range roomsInSlot {
				for _, selfInvigilation := range selfInvigilations {
					if selfInvigilation.Starttime != nil &&
						selfInvigilation.Starttime.Equal(slot.Starttime) &&
						selfInvigilation.RoomName != nil &&
						*selfInvigilation.RoomName == room.RoomName {
						log.Debug().Time("start", slot.Starttime).Str("room", room.RoomName).
							Msg("found self invigilation")
						continue OUTER
					}
				}
				maxDuration, ok := roomMap[room.RoomName]
				if !ok || maxDuration < room.Duration {
					roomMap[room.RoomName] = room.Duration
				}
			}

			for _, maxDuration := range roomMap {
				todos.SumExamRooms += maxDuration
			}
			todos.SumReserve += 60 // FIXME: Maybe some other time? half of max duration in slot?
		}
	}

	reqs, err := p.InvigilatorsWithReq(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get invigilators with regs")
	}

	todos.Invigilators = reqs

	for _, invigilator := range reqs {
		if invigilator.Requirements != nil {
			todos.SumOtherContributions += invigilator.Requirements.AllContributions
		}
	}

	todos.InvigilatorCount = len(reqs)
	adjustedInvigilatorCount := 0.0

	for _, invigilator := range reqs {
		if invigilator.Requirements != nil {
			adjustedInvigilatorCount += invigilator.Requirements.Factor
		}
	}

	todos.TodoPerInvigilator = int(math.Ceil(float64(todos.SumExamRooms+todos.SumReserve+todos.SumOtherContributions) / adjustedInvigilatorCount))

	// Verteile nur die tatsächlich zu leistenden Minuten (SumExamRooms +
	// SumReserve) faktorgewichtet auf die Aufsichten und rechne dabei die bereits
	// erbrachten Beiträge an. Wer mehr beigetragen hat als seinen Anteil, fällt
	// komplett heraus (Über-Beitrag ist "Schicksal" und lässt sich nicht auf die
	// anderen umlegen) -- siehe fairInvigilationTargets.
	var targets map[int]int
	var enough map[int]bool
	todos.TodoPerInvigilatorOvertimeCutted, todos.SumOtherContributionsOvertimeCutted, targets, enough =
		invigcalc.FairTargets(todos.SumExamRooms+todos.SumReserve, reqs)

	for _, invigilator := range todos.Invigilators {
		invigilationsForInvigilator, err := p.dbClient.InvigilationsForInvigilator(ctx, invigilator.Teacher.ID)
		if err != nil {
			log.Error().Err(err).Str("invigilator", invigilator.Teacher.Shortname).
				Msg("cannot get invigilations")
		}

		invigilator.Todos = invigcalc.Todos(invigilationsForInvigilator,
			targets[invigilator.Teacher.ID], enough[invigilator.Teacher.ID], p.dayNumberForDate)
	}

	err = p.dbClient.CacheInvigilatorTodos(ctx, &todos)
	if err != nil {
		log.Error().Err(err).Msg("cannot cache invigilation todos")
		return &todos, err
	}

	return &todos, nil
}

func (p *Plexams) AddInvigilatorsToInvigilationTodos(ctx context.Context, todos *model.InvigilationTodos) error {
	reqs, err := p.InvigilatorsWithReq(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get invigilators with regs")
		return err
	}

	todos.Invigilators = reqs

	// Re-derive the fair targets from the cached work minutes and the current
	// requirements, so the per-invigilator targets sum to exactly the work to be
	// covered (see fairInvigilationTargets).
	todoPerInvigilator, countedContributions, targets, enough :=
		invigcalc.FairTargets(todos.SumExamRooms+todos.SumReserve, reqs)
	todos.TodoPerInvigilatorOvertimeCutted = todoPerInvigilator
	todos.SumOtherContributionsOvertimeCutted = countedContributions

	for _, invigilator := range todos.Invigilators {
		invigilationsForInvigilator, err := p.dbClient.InvigilationsForInvigilator(ctx, invigilator.Teacher.ID)
		if err != nil {
			log.Error().Err(err).Str("invigilator", invigilator.Teacher.Shortname).
				Msg("cannot get invigilations")
			return err
		}

		invigilator.Todos = invigcalc.Todos(invigilationsForInvigilator,
			targets[invigilator.Teacher.ID], enough[invigilator.Teacher.ID], p.dayNumberForDate)
	}

	return nil
}

func (p *Plexams) InvigilatorsForDay(ctx context.Context, date time.Time) (*model.InvigilatorsForDay, error) {
	day := p.dayNumberForDate(date)
	invigilationTodos, err := p.dbClient.GetInvigilationTodos(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get invigilation todos")
		return nil, err
	}

	want := make([]*model.Invigilator, 0)
	can := make([]*model.Invigilator, 0)

	for _, invigilator := range invigilationTodos.Invigilators {
		wantDay, canDay := dayOkForInvigilator(day, invigilator)
		if wantDay {
			want = append(want, invigilator)
		} else if canDay {
			can = append(can, invigilator)
		}
	}

	return &model.InvigilatorsForDay{
		Want: want,
		Can:  can,
	}, nil
}

func dayOkForInvigilator(day int, invigilator *model.Invigilator) (wantDay, canDay bool) {
	// day in exlude days?
	if invigilator.Requirements != nil {
		for _, excludedDay := range invigilator.Requirements.ExcludedDays {
			if day == excludedDay {
				return false, false
			}
		}
		for _, examDay := range invigilator.Requirements.ExamDays {
			if day == examDay {
				return true, true
			}
		}
		for _, invigilationDay := range invigilator.Todos.InvigilationDays {
			if day == invigilationDay {
				return true, true
			}
		}
	}
	return false, true
}

func (p *Plexams) PrepareSelfInvigilation() error {
	ctx := context.Background()
	selfInvigilations, err := p.MakeSelfInvigilations(ctx)
	if err != nil {
		return err
	}

	toSave := make([]interface{}, 0, len(selfInvigilations))
	for _, invig := range selfInvigilations {
		log.Debug().Interface("invigilation", invig).Msg("adding invigilation to slice")
		toSave = append(toSave, invig)
	}

	log.Debug().Interface("ivigilations", toSave).Msg("saving invigilations")

	return p.dbClient.ReplaceAll(ctx, db.TargetSelfInvigilations, toSave)
}

// MakeSelfInvigilations lets the main examiners invigilate their own exams: everyone whose
// exams at a start time take place in one room only. Not on excluded days or outside the
// person's time windows, and not in rooms the planner gave to somebody else
// (see roomsTakenFromExaminers).
func (p *Plexams) MakeSelfInvigilations(ctx context.Context) ([]*model.Invigilation, error) {
	invigilators, err := p.InvigilatorsWithReq(ctx)
	if err != nil || invigilators == nil {
		log.Error().Err(err).Msg("cannot get invigilators")
		return nil, err
	}

	log.Debug().Interface("invigilators", invigilators).Msg("got invigilators")

	invigilatorMap := make(map[int]*model.Invigilator)
	for _, invigilator := range invigilators {
		invigilatorMap[invigilator.Teacher.ID] = invigilator
	}

	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return nil, err
	}
	required := requiredInvigilators(constraints)
	prePlanned, err := p.dbClient.PrePlannedInvigilations(ctx)
	if err != nil {
		return nil, err
	}

	type key struct {
		roomName string
		start    int64 // Unix seconds of the slot start (stable map key)
	}

	invigilationsMap := make(map[key][]*model.Invigilation)

	for _, slot := range p.semesterConfig.Slots {
		examsInSlot, err := p.examsAt(ctx, slot.Starttime)
		if err != nil {
			log.Error().Err(err).Time("start", slot.Starttime).
				Msg("cannot get exams in slot")
			continue
		}
		examerWithExams := make(map[int][]*model.PlannedExam)
	OUTER:
		for _, exam := range examsInSlot {
			invigilator, ok := invigilatorMap[exam.ZpaExam.MainExamerID]

			if !ok {
				log.Debug().Str("name", exam.ZpaExam.MainExamer).Msg("ist keine Aufsicht")
				continue
			}
			if exam.Constraints != nil && exam.Constraints.NotPlannedByMe {
				continue
			}
			if len(exam.PlannedRooms) == 0 {
				continue
			}
			if invigilator.Requirements != nil && exam.PlanEntry != nil && exam.PlanEntry.Starttime != nil {
				for _, excludedDate := range invigilator.Requirements.ExcludedDates {
					if excludedDate != nil && sameCalendarDay(*excludedDate, *exam.PlanEntry.Starttime) {
						log.Debug().Str("name", exam.ZpaExam.MainExamer).Time("start", *exam.PlanEntry.Starttime).
							Msg("Tag ist gesperrt für Aufsicht")
						continue OUTER
					}
				}
			}
			exams, ok := examerWithExams[exam.ZpaExam.MainExamerID]
			if !ok {
				examerWithExams[exam.ZpaExam.MainExamerID] = []*model.PlannedExam{exam}
			} else {
				examerWithExams[exam.ZpaExam.MainExamerID] = append(exams, exam)
			}
		}

		taken := roomsTakenFromExaminers(slot.Starttime, examsInSlot, required, prePlanned)
		for examer, exams := range examerWithExams {
			roomNames := set.NewSet[string]()
			for _, exam := range exams {
				for _, room := range exam.PlannedRooms {
					roomNames.Add(room.RoomName)
				}
			}

			if roomNames.Cardinality() == 1 {
				roomName := roomNames.ToSlice()[0]
				if taken[roomName] || !p.inTimeWindows(invigilatorMap[examer], slot.Starttime, roomMinutes(examsInSlot, roomName)) {
					log.Debug().Int("examerid", examer).Str("room", roomName).Time("start", slot.Starttime).
						Msg("no self invigilation: room taken by somebody else or outside the time windows")
					continue
				}
				log.Debug().Int("examerid", examer).Interface("room", roomNames).Time("start", slot.Starttime).
					Msg("found self invigilation")
				key := key{
					roomName: roomName,
					start:    slot.Starttime.Unix(),
				}
				invigilationsForKey, ok := invigilationsMap[key]
				if !ok {
					invigilationsForKey = make([]*model.Invigilation, 0, 1)
				}
				invigilationsMap[key] = append(invigilationsForKey, &model.Invigilation{
					Starttime:          &slot.Starttime, // source of truth; slot (day/slot) derived on read
					RoomName:           &roomName,
					Duration:           0, // FIXME: ?? self-invigilation does not count
					InvigilatorID:      examer,
					IsReserve:          false,
					IsSelfInvigilation: true,
				})
			}
		}

	}

	invigilations := make([]*model.Invigilation, 0)
	for _, invigs := range invigilationsMap {
		// if len(invigs) == 1 {
		// 	invigilations = append(invigilations, invigs...)
		// } else {
		if len(invigs) > 1 {
			log.Debug().Interface("invigs", invigs).Msg("found more self invigs")
		}
		// 	// TODO: find examer with most studs in room
		// 	// for _, invig := range invigs {

		// 	// }
		// }
		invigilations = append(invigilations, invigs[0])
	}

	log.Debug().Int("count", len(invigilations)).Msg("found self invigilations")

	return invigilations, nil
}

// roomsTakenFromExaminers returns the rooms at start in which the examiner must not
// invigilate because the planner wants somebody else there: the pre-planned rooms, and all
// rooms of an exam that needs every one of them for its required invigilators.
func roomsTakenFromExaminers(
	start time.Time, exams []*model.PlannedExam, required map[int][]int, prePlanned []*model.PrePlannedInvigilation,
) map[string]bool {
	taken := make(map[string]bool)
	for _, pp := range prePlanned {
		if pp.RoomName != nil && pp.Starttime != nil && pp.Starttime.Equal(start) {
			taken[*pp.RoomName] = true
		}
	}
	for _, exam := range exams {
		rooms := set.NewSet[string]()
		for _, room := range exam.PlannedRooms {
			rooms.Add(room.RoomName)
		}
		if len(required[exam.Ancode]) < rooms.Cardinality() {
			continue // a room is left for the examiner
		}
		for _, room := range rooms.ToSlice() {
			taken[room] = true
		}
	}
	return taken
}

// roomMinutes is how long the room is in use by the given exams.
func roomMinutes(exams []*model.PlannedExam, roomName string) int {
	minutes := 0
	for _, exam := range exams {
		for _, room := range exam.PlannedRooms {
			if room.RoomName == roomName {
				minutes = max(minutes, room.Duration)
			}
		}
	}
	return minutes
}

// inTimeWindows reports whether an invigilation fits the person's time windows.
func (p *Plexams) inTimeWindows(invigilator *model.Invigilator, start time.Time, minutes int) bool {
	if invigilator == nil || invigilator.Requirements == nil {
		return true
	}
	in := &invigplan.Invigilator{ExcludedDays: make(map[int]bool)}
	p.applyAvailability(in, invigilator.Requirements)
	return in.AllowsTime(invigplan.Position{Start: start, Block: minutes})
}

// GetInvigilatorForRoom returns the invigilator assigned to a room at the given
// absolute start time (nil when none is assigned).
func (p *Plexams) GetInvigilatorForRoom(ctx context.Context, name string, start time.Time) (*model.Teacher, error) {
	return p.dbClient.GetInvigilatorAt(ctx, name, start)
}

func (p *Plexams) RoomsWithInvigilationsForSlot(ctx context.Context, starttime time.Time) (*model.InvigilationSlot, error) {
	rooms, err := p.PlannedRoomsInSlot(ctx, starttime)
	if err != nil {
		log.Error().Err(err).Time("starttime", starttime).
			Msg("cannot get rooms for slot")
		return nil, err
	}

	if len(rooms) == 0 {
		return nil, nil // okay?
	}

	reserve, err := p.dbClient.GetInvigilatorAt(ctx, "reserve", starttime)
	if err != nil {
		log.Error().Err(err).Time("starttime", starttime).
			Msg("cannot get reserve for slot")
		return nil, err
	}

	// which rooms (and the reserve) are pre-planned in this slot
	prePlannedInvigilations, err := p.dbClient.PrePlannedInvigilations(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get pre-planned invigilations")
		return nil, err
	}
	prePlannedRooms := make(map[string]bool)
	reservePrePlanned := false
	for _, ppi := range prePlannedInvigilations {
		if ppi.Starttime == nil || !ppi.Starttime.Equal(starttime) {
			continue
		}
		if ppi.RoomName == nil {
			reservePrePlanned = true
		} else {
			prePlannedRooms[*ppi.RoomName] = true
		}
	}

	constraints, err := p.ConstraintsMap(ctx)
	if err != nil {
		return nil, err
	}
	requiredBy := requiredInvigilators(constraints)

	slot := &model.InvigilationSlot{
		Reserve:               reserve,
		ReservePrePlanned:     reservePrePlanned,
		RoomsWithInvigilators: []*model.RoomWithInvigilator{},
	}

	roomMap := make(map[string][]*model.PlannedRoom)

	for _, room := range rooms {
		roomsForExam, ok := roomMap[room.RoomName]
		if !ok {
			roomsForExam = make([]*model.PlannedRoom, 0, 1)
		}
		roomMap[room.RoomName] = append(roomsForExam, room)
	}

	keys := make([]string, 0, len(roomMap))
	for k := range roomMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, name := range keys {
		roomsForExam := roomMap[name]
		invigilator, err := p.GetInvigilatorForRoom(ctx, name, starttime)
		if err != nil {
			log.Error().Err(err).Time("starttime", starttime).Str("room", name).
				Msg("cannot get invigilator for rooms in slot")
		}

		roomAndExams := make([]*model.RoomAndExam, 0)
		maxDuration := 0
		studentCount := 0
		for _, roomForExam := range roomsForExam {
			exam, err := p.ExamByAncode(ctx, roomForExam.Ancode)
			if err != nil {
				log.Error().Err(err).Int("ancode", roomForExam.Ancode).
					Msg("cannot get exam")
				return nil, err
			}
			roomAndExams = append(roomAndExams, &model.RoomAndExam{
				Room: roomForExam,
				Exam: exam,
			})
			if roomForExam.Duration > maxDuration {
				maxDuration = roomForExam.Duration
			}
			studentCount += len(roomForExam.StudentsInRoom)
		}

		required := false
		for _, roomForExam := range roomsForExam {
			if invigilator != nil && slices.Contains(requiredBy[roomForExam.Ancode], invigilator.ID) {
				required = true
			}
		}

		slot.RoomsWithInvigilators = append(slot.RoomsWithInvigilators, &model.RoomWithInvigilator{
			Name:         name,
			MaxDuration:  maxDuration,
			StudentCount: studentCount,
			RoomAndExams: roomAndExams,
			Invigilator:  invigilator,
			PrePlanned:   prePlannedRooms[name],
			Required:     required,
		})
	}
	return slot, nil
}

func (p *Plexams) Invigilator(ctx context.Context, room string, starttime time.Time) (*model.Teacher, error) {
	return p.dbClient.GetInvigilatorAt(ctx, room, starttime)
}
