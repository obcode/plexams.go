package plexams

import (
	"context"
	"sort"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/preplancalc"
	"github.com/rs/zerolog/log"
)

// BuildingLoadPerSlot returns, for every slot of the exam period, how many students of our
// own exams sit in the R- and in the T-building and how many seats the rooms allowed in
// that slot offer there. Before the room plan exists the split is estimated; Source says
// how each slot was computed.
func (p *Plexams) BuildingLoadPerSlot(ctx context.Context) ([]*model.BuildingLoad, error) {
	roomsForSlots, err := p.roomsForSlotsMap(ctx)
	if err != nil {
		return nil, err
	}
	rooms, err := p.dbClient.Rooms(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get rooms")
		return nil, err
	}
	roomByName := make(map[string]*model.Room, len(rooms))
	for _, r := range rooms {
		roomByName[preplancalc.NormRoomName(r.Name)] = r
	}
	isTbau := func(name string) bool {
		r := roomByName[preplancalc.NormRoomName(name)]
		return r != nil && r.RequestWith == model.RoomRequestTypeAnny
	}
	isPlain := func(name string) bool {
		return isPlainRoom(roomByName[preplancalc.NormRoomName(name)])
	}

	exams, err := p.PlannedExams(ctx)
	if err != nil {
		return nil, err
	}
	prePlanned, err := p.dbClient.PrePlannedRooms(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get pre-planned rooms")
		return nil, err
	}
	prePlannedTbau := make(map[int]int)
	for _, pr := range prePlanned {
		if pr.Mtknr != nil || pr.Reserve || pr.Seats == nil || !isTbau(pr.RoomName) {
			continue
		}
		prePlannedTbau[pr.Ancode] += *pr.Seats
	}

	reduction := p.tbauReductionPercent(ctx)

	loads := make([]*model.BuildingLoad, 0, len(p.semesterConfig.Slots))
	byStart := make(map[int64]*model.BuildingLoad, len(p.semesterConfig.Slots))
	for _, slot := range p.semesterConfig.Slots {
		load := &model.BuildingLoad{Starttime: slot.Starttime, Source: model.BuildingLoadSourceRooms}
		for _, name := range roomsForSlots[slot.Starttime] {
			r := roomByName[preplancalc.NormRoomName(name)]
			if r == nil {
				continue
			}
			if r.RequestWith == model.RoomRequestTypeAnny {
				load.TbauSeats += tbauUsableSeats(r.Seats, reduction)
				load.TbauSeatsPhysical += r.Seats
			} else {
				load.RbauSeats += r.Seats
				if isPlainRoom(r) {
					load.RbauPlainSeats += r.Seats
				}
			}
		}
		loads = append(loads, load)
		byStart[slot.Starttime.Unix()] = load
	}

	for _, exam := range exams {
		if exam.PlanEntry == nil || exam.PlanEntry.Starttime == nil {
			continue
		}
		load := byStart[exam.PlanEntry.Starttime.Unix()]
		if load == nil {
			continue // not on the slot grid
		}
		r, t, src, counted := splitExamByBuilding(exam, isTbau, prePlannedTbau[exam.Ancode], load.TbauSeats > 0)
		if !counted {
			continue
		}
		load.RbauStudents += r
		load.TbauStudents += t
		load.RbauPlainStudents += plainRbauStudents(exam, isPlain, r)
		load.Source = weakerBuildingLoadSource(load.Source, src)
	}

	sort.Slice(loads, func(i, j int) bool { return loads[i].Starttime.Before(loads[j].Starttime) })
	return loads, nil
}

// splitExamByBuilding splits the students of one exam between the R- and the T-building.
// counted is false for exams that are not ours or are written online. The room plan wins;
// without it, seats pre-planned in T-building rooms go there and the rest to the R-building;
// without those, an EXaHM/SEB exam sits in the T-building when the slot has a booking.
func splitExamByBuilding(exam *model.PlannedExam, isTbau func(string) bool, prePlannedTbauSeats int, slotHasTbau bool) (rbau, tbau int, source model.BuildingLoadSource, counted bool) {
	c := exam.Constraints
	if c != nil && (c.NotPlannedByMe || c.Online) {
		return 0, 0, model.BuildingLoadSourceRooms, false
	}

	if len(exam.PlannedRooms) > 0 {
		for _, pr := range exam.PlannedRooms {
			if isTbau(pr.RoomName) {
				tbau += len(pr.StudentsInRoom)
			} else {
				rbau += len(pr.StudentsInRoom)
			}
		}
		return rbau, tbau, model.BuildingLoadSourceRooms, true
	}

	students := exam.StudentRegsCount
	if prePlannedTbauSeats > 0 {
		tbau = min(prePlannedTbauSeats, students)
		return students - tbau, tbau, model.BuildingLoadSourcePreplan, true
	}

	if slotHasTbau && c != nil && c.RoomConstraints != nil && (c.RoomConstraints.Exahm || c.RoomConstraints.Seb) {
		return 0, students, model.BuildingLoadSourceInferred, true
	}
	return students, 0, model.BuildingLoadSourceInferred, true
}

// isPlainRoom reports whether an exam without special room needs may use the room: an
// R-building room that is neither a lab, SEB, EXaHM nor NTA room (roomcalc.SatisfiesConstraints
// for an exam without room constraints, and handicap rooms are kept for NTAs).
func isPlainRoom(r *model.Room) bool {
	return r != nil && r.RequestWith != model.RoomRequestTypeAnny &&
		!r.Lab && !r.Seb && !r.Exahm && !r.Handicap
}

// plainRbauStudents is the part of an exam's R-building students (rbau, from
// splitExamByBuilding) that needs ordinary rooms: 0 for an exam with lab/EXaHM/SEB needs;
// from the room plan the students in plain rooms; otherwise rbau without the NTAs that get
// a room of their own.
func plainRbauStudents(exam *model.PlannedExam, isPlain func(string) bool, rbau int) int {
	if rc := exam.Constraints; rc != nil && rc.RoomConstraints != nil &&
		(rc.RoomConstraints.Lab || rc.RoomConstraints.Exahm || rc.RoomConstraints.Seb) {
		return 0
	}
	if len(exam.PlannedRooms) > 0 {
		n := 0
		for _, pr := range exam.PlannedRooms {
			if isPlain(pr.RoomName) {
				n += len(pr.StudentsInRoom)
			}
		}
		return n
	}
	for _, nta := range exam.Ntas {
		if nta != nil && nta.NeedsRoomAlone {
			rbau--
		}
	}
	return max(rbau, 0)
}

func buildingLoadSourceRank(s model.BuildingLoadSource) int {
	switch s {
	case model.BuildingLoadSourceInferred:
		return 2
	case model.BuildingLoadSourcePreplan:
		return 1
	default:
		return 0
	}
}

// weakerBuildingLoadSource returns the less certain of two sources.
func weakerBuildingLoadSource(a, b model.BuildingLoadSource) model.BuildingLoadSource {
	if buildingLoadSourceRank(b) > buildingLoadSourceRank(a) {
		return b
	}
	return a
}
