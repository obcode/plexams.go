package plexams

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/rs/zerolog/log"
)

// planEntryStart returns the absolute start time of a plan entry, or false when the
// exam is not (yet) placed. In the time-based model the absolute Starttime is the
// source of truth; there is no slot-ordinal-to-time derivation anymore.
func planEntryStart(pe *model.PlanEntry) (time.Time, bool) {
	if pe == nil || pe.Starttime == nil {
		return time.Time{}, false
	}
	return *pe.Starttime, true
}

// invigilatorForRoomAtTime resolves the invigilator on duty in a room (or the
// reserve, roomName == "reserve") at the given absolute start time by matching the
// persisted invigilation Starttime. It replaces the slot-based
// GetInvigilatorForRoom / GetInvigilatorInSlot lookups. Returns (nil, nil) when no
// invigilation covers that room at that time.
func (p *Plexams) invigilatorForRoomAtTime(ctx context.Context, roomName string, start time.Time) (*model.Teacher, error) {
	invigilations, err := p.dbClient.GetAllInvigilations(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get invigilations")
		return nil, err
	}
	for _, inv := range invigilations {
		if inv.Starttime == nil || !inv.Starttime.Equal(start) {
			continue
		}
		if roomName == "reserve" {
			if inv.RoomName == nil && inv.IsReserve {
				return p.GetTeacher(ctx, inv.InvigilatorID)
			}
			continue
		}
		if inv.RoomName != nil && *inv.RoomName == roomName {
			return p.GetTeacher(ctx, inv.InvigilatorID)
		}
	}
	return nil, nil
}

type ExportNtas struct {
	Name     string `json:"name"`
	Duration int    `json:"duration"`
}

type ExportPlannedRooms struct {
	MainExamer       string       `json:"mainExamer"`
	MainExamerID     int          `json:"mainExamerID"`
	Module           string       `json:"module"`
	Room             string       `json:"room"`
	Date             string       `json:"date"`
	Starttime        string       `json:"starttime"`
	NumberOfStudents int          `json:"numberOfStudents"`
	Duration         int          `json:"duration"`
	MaxDuration      int          `json:"maxDuration"`
	Invigilator      string       `json:"invigilator"`
	Reserve          bool         `json:"reserve"`
	Ntas             []ExportNtas `json:"ntas"`
}

// PlannedRoomsForExport builds the planned-rooms export data (one entry per
// room of each exam I planned, with examer, time, students, durations,
// invigilator and NTAs). It used to feed the external cover-page generator; the
// cover pages are generated in plexams now (cover_pages.go).
func (p *Plexams) PlannedRoomsForExport(ctx context.Context) ([]*ExportPlannedRooms, error) {
	rooms, err := p.examRooms(ctx)
	if err != nil {
		return nil, err
	}
	export := make([]*ExportPlannedRooms, 0, len(rooms))
	for _, er := range rooms {
		export = append(export, &ExportPlannedRooms{
			MainExamer:       teacherName(er.examer, er.exam.ZpaExam.MainExamer),
			MainExamerID:     er.exam.ZpaExam.MainExamerID,
			Module:           er.exam.ZpaExam.Module,
			Room:             er.room,
			Date:             er.start.Format("02.01.2006"),
			Starttime:        er.start.Format("15:04"),
			NumberOfStudents: er.students,
			Duration:         er.exam.ZpaExam.Duration,
			MaxDuration:      er.maxDuration,
			Invigilator:      teacherName(er.invigilator, ""),
			Reserve:          er.reserve,
			Ntas:             er.ntas,
		})
	}
	return export, nil
}

// PlannedRoomsJSON returns the planned-rooms export as indented JSON bytes.
func (p *Plexams) PlannedRoomsJSON(ctx context.Context) ([]byte, error) {
	data, err := p.PlannedRoomsForExport(ctx)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(data, "", "  ")
}

// HTTPDownloadPlannedRooms serves the planned-rooms export JSON as a file
// download, so the GUI can fetch it to generate the cover pages externally.
func (p *Plexams) HTTPDownloadPlannedRooms(w http.ResponseWriter, r *http.Request) {
	b, err := p.PlannedRoomsJSON(r.Context())
	if err != nil {
		log.Error().Err(err).Msg("cannot build planned-rooms export")
		http.Error(w, "Der Export der Raumplanung ließ sich nicht erzeugen. Details stehen im Server-Log.", http.StatusInternalServerError)
		return
	}
	filename := fmt.Sprintf("%s_planned-rooms.json", strings.ReplaceAll(p.semester, " ", "_"))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	if _, err := w.Write(b); err != nil {
		log.Error().Err(err).Msg("cannot write planned-rooms download")
	}
}
