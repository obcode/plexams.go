package plexams

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/obcode/plexams.go/plexams/pdfgen"
	"github.com/rs/zerolog/log"
)

// examRoom is one room used by one exam I planned, with everything the cover page
// and the planned-rooms export need. Several planned_room rows of the same exam in
// the same room (regular students plus NTA bookings) are merged into one.
type examRoom struct {
	exam        *model.PlannedExam
	examer      *model.Teacher // nil if the teacher is unknown locally
	start       time.Time
	room        string
	reserve     bool
	students    int
	maxDuration int
	ntas        []ExportNtas
	invigilator *model.Teacher // nil if no invigilator is planned yet
}

// examRooms collects the rooms of all placed exams I planned (not NotPlannedByMe),
// sorted by start time, module and room. Reserve rooms are included: they hold
// planned students, too, and only stay unpublished in the ZPA.
func (p *Plexams) examRooms(ctx context.Context) ([]*examRoom, error) {
	plannedExams, err := p.PlannedExams(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get planned exams")
		return nil, err
	}
	teachers, err := p.teacherIndex(ctx)
	if err != nil {
		return nil, err
	}
	invigilators, err := p.invigilatorIndex(ctx)
	if err != nil {
		return nil, err
	}

	rooms := make([]*examRoom, 0)
	for _, exam := range plannedExams {
		if exam.Constraints != nil && exam.Constraints.NotPlannedByMe {
			continue
		}
		start, ok := planEntryStart(exam.PlanEntry)
		if !ok || exam.ZpaExam == nil {
			continue
		}

		byRoom := make(map[string]*examRoom)
		for _, pr := range exam.PlannedRooms {
			er, ok := byRoom[pr.RoomName]
			if !ok {
				er = &examRoom{
					exam:        exam,
					examer:      teachers[exam.ZpaExam.MainExamerID],
					start:       start,
					room:        pr.RoomName,
					ntas:        make([]ExportNtas, 0),
					invigilator: teachers[invigilators[invigilationKey{start.Unix(), pr.RoomName}]],
				}
				byRoom[pr.RoomName] = er
				rooms = append(rooms, er)
			}
			er.reserve = er.reserve || pr.Reserve
			er.students += len(pr.StudentsInRoom)
			er.maxDuration = max(er.maxDuration, pr.Duration)
			if pr.NtaMtknr != nil && *pr.NtaMtknr != "" {
				nta, err := p.NtaByMtknr(ctx, *pr.NtaMtknr)
				if err != nil || nta == nil {
					log.Error().Err(err).Int("ancode", exam.Ancode).Str("room", pr.RoomName).Msg("cannot get nta of planned room")
					return nil, fmt.Errorf("NTA in Raum %s (Prüfung %d) nicht gefunden: %w", pr.RoomName, exam.Ancode, err)
				}
				er.ntas = append(er.ntas, ExportNtas{Name: nta.Name, Duration: pr.Duration})
			}
		}
	}

	slices.SortStableFunc(rooms, func(a, b *examRoom) int {
		return cmp.Or(a.start.Compare(b.start),
			cmp.Compare(a.exam.ZpaExam.Module, b.exam.ZpaExam.Module),
			cmp.Compare(a.exam.Ancode, b.exam.Ancode),
			cmp.Compare(a.room, b.room))
	})
	return rooms, nil
}

func (p *Plexams) teacherIndex(ctx context.Context) (map[int]*model.Teacher, error) {
	all := false
	teachers, err := p.GetTeachers(ctx, &all)
	if err != nil {
		log.Error().Err(err).Msg("cannot get teachers")
		return nil, err
	}
	index := make(map[int]*model.Teacher, len(teachers))
	for _, t := range teachers {
		index[t.ID] = t
	}
	return index, nil
}

type invigilationKey struct {
	start int64
	room  string
}

// invigilatorIndex maps (start, room) to the invigilator on duty there, loading the
// invigilations once instead of once per room (cf. invigilatorForRoomAtTime). The
// reserve invigilator of a slot (RoomName nil) is not included: they stand in for
// all invigilators of the slot and do not belong to a single room.
func (p *Plexams) invigilatorIndex(ctx context.Context) (map[invigilationKey]int, error) {
	invigilations, err := p.dbClient.GetAllInvigilations(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get invigilations")
		return nil, err
	}
	index := make(map[invigilationKey]int, len(invigilations))
	for _, inv := range invigilations {
		if inv.Starttime == nil || inv.RoomName == nil {
			continue
		}
		index[invigilationKey{inv.Starttime.Unix(), *inv.RoomName}] = inv.InvigilatorID
	}
	return index, nil
}

// examKind turns the ZPA exam type ("benotete schriftliche Prüfung 90 Minuten")
// into the wording of the cover page title.
func examKind(examTypeFull string) string {
	if strings.Contains(strings.ToLower(examTypeFull), "praktische") {
		return "praktische Prüfung"
	}
	return "schriftliche Prüfung"
}

func teacherName(t *model.Teacher, fallback string) string {
	if t == nil {
		return fallback
	}
	return t.Shortname
}

func (er *examRoom) coverPage() pdfgen.CoverPage {
	ntas := make([]pdfgen.CoverPageNta, 0, len(er.ntas))
	for _, n := range er.ntas {
		ntas = append(ntas, pdfgen.CoverPageNta{Name: n.Name, Duration: n.Duration})
	}
	zpa := er.exam.ZpaExam
	return pdfgen.CoverPage{
		Examer:        teacherName(er.examer, zpa.MainExamer),
		Module:        zpa.Module,
		ExamKind:      examKind(zpa.ExamTypeFull),
		Invigilator:   teacherName(er.invigilator, ""),
		Room:          er.room,
		Reserve:       er.reserve,
		Registrations: er.students,
		Date:          er.start.Format("02.01.2006"),
		Begin:         er.start.Format("15:04"),
		Duration:      zpa.Duration,
		RoomDuration:  er.maxDuration,
		Ntas:          ntas,
	}
}

// coverPagesByExamer builds the cover pages of all examers I planned exams for.
func (p *Plexams) coverPagesByExamer(ctx context.Context) (map[int][]pdfgen.CoverPage, error) {
	rooms, err := p.examRooms(ctx)
	if err != nil {
		return nil, err
	}
	byExamer := make(map[int][]pdfgen.CoverPage)
	for _, er := range rooms {
		if er.invigilator == nil {
			log.Warn().Int("ancode", er.exam.Ancode).Str("room", er.room).Time("start", er.start).
				Msg("cover page without invigilator")
		}
		id := er.exam.ZpaExam.MainExamerID
		byExamer[id] = append(byExamer[id], er.coverPage())
	}
	return byExamer, nil
}

// CoverPagesPDFForExamer renders the cover pages of one examer: one page per room
// of each of their exams I planned.
func (p *Plexams) CoverPagesPDFForExamer(ctx context.Context, examerID int) ([]byte, error) {
	byExamer, err := p.coverPagesByExamer(ctx)
	if err != nil {
		return nil, err
	}
	pages := byExamer[examerID]
	if len(pages) == 0 {
		return nil, apierr.New(apierr.CodeNotFound, "Für diese Person gibt es keine geplanten Prüfungen mit Räumen, also auch keine Deckblätter.")
	}
	return pdfgen.CoverPagesPDF(pages)
}

// CoverPagesZipBytes renders the cover pages of all examers as a ZIP with one PDF
// per examer, named deckblatt-<examerID>.pdf (the trailing id is the key the
// cover-page attachment upload expects, so the ZIP can be re-uploaded as is).
func (p *Plexams) CoverPagesZipBytes(ctx context.Context) ([]byte, error) {
	byExamer, err := p.coverPagesByExamer(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(byExamer))
	for id := range byExamer {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, id := range ids {
		data, err := pdfgen.CoverPagesPDF(byExamer[id])
		if err != nil {
			return nil, fmt.Errorf("cover pages of examer %d: %w", id, err)
		}
		w, err := zw.Create(fmt.Sprintf("deckblatt-%d.pdf", id))
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// httpDownloadCoverPage serves the cover pages of a single examer:
// GET /download/pdf/cover-pages?examer=<id>
func (p *Plexams) httpDownloadCoverPage(w http.ResponseWriter, r *http.Request) {
	examerID, err := strconv.Atoi(r.URL.Query().Get("examer"))
	if err != nil {
		http.Error(w, "Der Parameter „examer“ muss die ZPA-ID der prüfenden Person sein.", http.StatusBadRequest)
		return
	}
	data, err := p.CoverPagesPDFForExamer(r.Context(), examerID)
	if err != nil {
		if ae, ok := apierr.As(err); ok && ae.Code == apierr.CodeNotFound {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		log.Error().Err(err).Int("examerID", examerID).Msg("cannot generate cover pages")
		http.Error(w, "Die Deckblätter ließen sich nicht erzeugen. Details stehen im Server-Log.", http.StatusInternalServerError)
		return
	}
	filename := fmt.Sprintf("%s_deckblatt-%d.pdf", strings.ReplaceAll(p.semester, " ", "_"), examerID)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	if _, err := w.Write(data); err != nil {
		log.Error().Err(err).Msg("cannot write cover page download")
	}
}
