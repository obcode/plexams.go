package plexams

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/obcode/plexams.go/graph/model"
	"github.com/obcode/plexams.go/plexams/apierr"
	"github.com/rs/zerolog/log"
)

func (p *Plexams) PostStudentRegsToZPA(ctx context.Context, jsonOutputFile string, reporter Reporter) ([]*model.ZPAStudentReg, []*model.RegWithError, error) {
	reporter.Step("stelle die Anmeldungen zusammen")
	if err := p.SetZPA(); err != nil {
		return nil, nil, err
	}

	zpaStudentRegs := make([]*model.ZPAStudentReg, 0)
	studentNames := make(map[string]string)

	programs, err := p.dbClient.StudyPrograms(ctx)
	if err != nil {
		return nil, nil, err
	}
	degrees, err := p.dbClient.AaspfDegrees(ctx)
	if err != nil {
		return nil, nil, err
	}
	// The ZPA checks a registration against the student's enrolment, so it gets
	// the student's own program (Primuss column Stg), not the program of the
	// Sammelliste the registration came with.
	programChanged := 0

	// Registrations go to the ZPA exam their Primuss exam is connected to (incl.
	// manual mappings), not to the ZPA exam that happens to carry the Primuss
	// number. Unconnected ones are not sent but reported as rejected.
	allZpaExams, err := p.dbClient.GetZPAExams(ctx)
	if err != nil {
		return nil, nil, err
	}
	examsToPlan, err := p.dbClient.GetZPAExamsToPlan(ctx)
	if err != nil {
		return nil, nil, err
	}
	toPlan := make(map[int]bool, len(examsToPlan))
	for _, e := range examsToPlan {
		toPlan[e.AnCode] = true
	}
	router := newRegRouter(zpaAncodeMap(allZpaExams, toPlan))

	for _, program := range p.zpa.fk07programs {
		studentRegs, err := p.dbClient.StudentRegsForProgram(ctx, program)
		if err != nil {
			log.Error().Err(err).Str("program", program).Msg("error while getting student regs")
			return nil, nil, err
		}
		// The program's ZPA code may differ from its shortname; ZPA wants its own.
		zpaCode := p.zpaCodeForProgram(ctx, program)
		for _, studentReg := range studentRegs {
			zpaStudentReg := p.zpa.client.StudentReg2ZPAStudentReg(studentReg)
			zpaStudentReg.Program = zpaProgramForReg(studentReg, zpaCode, degrees, programs)
			studentNames[studentReg.Mtknr] = studentReg.Name
			if !router.route(program, zpaStudentReg) {
				continue
			}
			if zpaStudentReg.Program != zpaCode {
				programChanged++
			}
			zpaStudentRegs = append(zpaStudentRegs, zpaStudentReg)
		}
	}

	// A student in two Sammellisten for the same exam (e.g. WD and WT) is two
	// registrations in Plexams but one in the ZPA, which keeps a duplicate silently.
	// Send each (ancode, mtknr) once and say so, so the counts can be explained.
	zpaStudentRegs, duplicates := dedupeZPAStudentRegs(zpaStudentRegs)
	if duplicates > 0 {
		reporter.Printf("%d Anmeldungen sind doppelt (dieselbe Person für dieselbe Prüfung aus zwei Sammellisten) und gehen nur einmal ins ZPA\n", duplicates)
	}

	for _, mv := range sortedMoves(router.moves) {
		reporter.Printf("Zuordnung %s\n", mv)
	}
	if len(router.notConnected) > 0 {
		reporter.Printf("%d Anmeldungen gehören zu keiner zugeordneten ZPA-Prüfung und werden nicht gesendet\n", len(router.notConnected))
	}

	if programChanged > 0 {
		reporter.Printf("%d Anmeldungen gehen mit dem Studiengang der Einschreibung statt dem der Sammelliste ins ZPA\n", programChanged)
	}

	// Delete the old applications of every exam we send to, and of the Primuss
	// numbers whose registrations now go elsewhere — but only exams the ZPA knows.
	inZPA := make(map[int]bool, len(allZpaExams))
	for _, e := range allZpaExams {
		inZPA[e.AnCode] = true
	}
	ancodesSet := router.staleAncodes.Clone()
	for _, reg := range zpaStudentRegs {
		ancodesSet.Add(reg.AnCode)
	}
	toDelete := make([]int, 0, ancodesSet.Cardinality())
	for ancode := range ancodesSet.Iter() {
		if inZPA[ancode] {
			toDelete = append(toDelete, ancode)
		}
	}
	reporter.Step(fmt.Sprintf("lösche die bisherigen Anmeldungen von %d Prüfungen im ZPA", len(toDelete)))
	failedDeletes, deleteErr := deleteOldApplications(p.zpa.client.DeleteStudentRegsFromZPA, p.semester, toDelete)
	switch {
	case deleteErr == nil:
		reporter.Printf("bisherige Anmeldungen von %d Prüfungen im ZPA gelöscht\n", len(toDelete))
	case len(failedDeletes) == 0:
		reporter.Printf("bisherige Anmeldungen von %d Prüfungen im ZPA gelöscht (einzeln, weil das ZPA die Liste abgelehnt hat)\n", len(toDelete))
	default:
		log.Error().Err(deleteErr).Ints("ancodes", failedDeletes).Msg("cannot delete student regs in ZPA")
		reporter.Warnf("Bei %d Prüfungen konnten die bisherigen Anmeldungen im ZPA nicht gelöscht werden (%s); dort können alte Anmeldungen stehen bleiben. %v",
			len(failedDeletes), joinInts(failedDeletes), deleteErr)
	}

	regsWithErrors := router.notConnected
	notConnected := len(router.notConnected)
	chunkSize := 77
	stored := 0

	// Writing a local JSON copy is optional: the CLI passes a filename, the
	// GraphQL mutation passes "" to skip it.
	if jsonOutputFile != "" {
		zpaStudentRegsJson, err := json.MarshalIndent(zpaStudentRegs, "", " ")
		if err != nil {
			log.Error().Err(err).Msg("cannot marshal studentregs into json")
		}
		err = os.WriteFile(jsonOutputFile, zpaStudentRegsJson, 0644)
		if err != nil {
			log.Error().Err(err).Msg("cannot write studentregs to file")
		} else {
			fmt.Printf(" saved copy to %s\n", jsonOutputFile)
		}
	}

	reporter.Step(fmt.Sprintf("übertrage %d Anmeldungen in Paketen zu je %d ins ZPA", len(zpaStudentRegs), chunkSize))

	for from := 0; from < len(zpaStudentRegs); from += chunkSize {
		to := from + chunkSize
		if to > len(zpaStudentRegs) {
			to = len(zpaStudentRegs)
		}

		reporter.Step(fmt.Sprintf("übertrage Anmeldungen %d bis %d", from, to-1))

		res, err := uploadStudentRegChunk(p.zpa.client.PostStudentRegsToZPA, zpaStudentRegs[from:to])
		if err != nil {
			log.Error().Err(err).Int("from", from).Msg("error while posting student regs to zpa")
			return nil, nil, err
		}
		for _, line := range res.log {
			reporter.Printf("Anmeldungen %d bis %d: %s\n", from, to-1, line)
		}
		stored += res.stored
		regsWithErrors = append(regsWithErrors, res.rejected...)
	}

	err = p.dbClient.SetRegsWithErrors(ctx, regsWithErrors)
	if err != nil {
		return nil, nil, err
	}

	p.reportRejectedRegs(ctx, reporter, regsWithErrors, studentNames)

	p.markCondition(ctx, condStudentRegsUploaded)
	reporter.StopProgress(fmt.Sprintf("%d Anmeldungen übertragen: %d im ZPA gespeichert, %d hat das ZPA nicht angenommen; %d ohne zugeordnete ZPA-Prüfung nicht gesendet",
		len(zpaStudentRegs), stored, len(regsWithErrors)-notConnected, notConnected))

	p.logSync(ctx, &model.SyncLogEntry{
		Operation: "zpa-upload-studentregs",
		Label:     "Anmeldungen ins ZPA hochgeladen",
		Direction: "upload",
		System:    "ZPA",
		OK:        true,
		Summary: fmt.Sprintf("%d Anmeldungen hochgeladen, %d gespeichert, %d mit Fehlern, %d ohne zugeordnete ZPA-Prüfung",
			len(zpaStudentRegs), stored, len(regsWithErrors)-notConnected, notConnected),
	})

	return zpaStudentRegs, regsWithErrors, nil
}

func noZPAStudRegError(zpaStudentRegError *model.ZPAStudentRegError) bool {
	return len(zpaStudentRegError.Semester) == 0 &&
		len(zpaStudentRegError.AnCode) == 0 &&
		len(zpaStudentRegError.Exam) == 0 &&
		len(zpaStudentRegError.Mtknr) == 0 &&
		len(zpaStudentRegError.Program) == 0
}

// uploadPlanCondition is the start-page step a successful plan upload ticks off. The
// exams alone go up twice: before the draft mail as the preliminary plan, after it as
// the final one.
func uploadPlanCondition(withRooms, withInvigilators, draftSent bool) string {
	switch {
	case withInvigilators:
		return condInvigilationPlanUploaded
	case withRooms:
		return condRoomPlanUploaded
	case draftSent:
		return condExamPlanUploaded
	default:
		return condDraftUploaded
	}
}

// zpaUploadStart says whether a planned exam goes to the ZPA with the plan and at which
// time: not without a time, not if another faculty plans it, not for local pseudo exams
// (ancode >= 1000) and not when marked "do not publish" (doNotPublish then reports that).
// The plan comparison (zpaPlanChanges) uses the same rule, so both see the same exams.
func zpaUploadStart(exam *model.PlannedExam) (start time.Time, ok, doNotPublish bool) {
	if exam.PlanEntry == nil {
		return time.Time{}, false, false
	}
	if exam.Constraints != nil && exam.Constraints.NotPlannedByMe {
		return time.Time{}, false, false
	}
	if exam.Ancode >= 1000 {
		return time.Time{}, false, false
	}
	if exam.Constraints != nil && exam.Constraints.DoNotPublish {
		return time.Time{}, false, true
	}
	// absolute start time is the source of truth in the time-based model
	start, ok = planEntryStart(exam.PlanEntry)
	return start, ok, false
}

func (p *Plexams) UploadPlan(ctx context.Context, withRooms, withInvigilators, upload bool, reporter Reporter) ([]*model.ZPAExamPlan, error) {
	what := "Prüfungen"
	if withInvigilators {
		what = "Prüfungen mit Räumen und Aufsichten"
	} else if withRooms {
		what = "Prüfungen mit Räumen"
	}
	reporter.Step("stelle den Plan zusammen: " + what)

	if err := p.SetZPA(); err != nil {
		return nil, err
	}

	plannedExams, err := p.PlannedExams(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get exam groups")
		return nil, err
	}

	exams := make([]*model.ZPAExamPlan, 0)
	for _, exam := range plannedExams {
		start, ok, doNotPublish := zpaUploadStart(exam)
		if doNotPublish {
			reporter.Printf("wird nicht übertragen (als „nicht veröffentlichen“ markiert): Ancode %d", exam.Ancode)
		}
		if !ok {
			continue
		}

		// FIXME: with rooms -> zpa
		var rooms []*model.ZPAExamPlanRoom
		reserveInvigilatorID := 0
		if withInvigilators {
			invigilator, err := p.invigilatorForRoomAtTime(ctx, "reserve", start)
			if err != nil {
				log.Error().Err(err).Int("ancode", exam.Ancode).Time("starttime", start).
					Msg("cannot get reserve invigilator for slot")
				return nil, err
			}
			if invigilator == nil {
				return nil, apierr.Newf(apierr.CodeInvalidInput, "Für %s ist keine Reserveaufsicht geplant. Erst die Aufsichtenplanung vervollständigen, dann mit Aufsichten übertragen.", slotLabelDE(start))
			}
			reserveInvigilatorID = invigilator.ID
		}

		if withRooms {
			roomsForAncode, err := p.dbClient.PlannedRoomsForAncode(ctx, exam.Ancode)
			if err != nil {
				log.Error().Err(err).Int("ancode", exam.Ancode).Msg("cannot get rooms for ancode")
			} else {
				if len(roomsForAncode) > 0 {
					type roomNameWithDuration struct {
						name     string
						duration int
					}
					roomsMap := make(map[roomNameWithDuration][]*model.ZPAExamPlanRoom)

					for _, roomForAncode := range roomsForAncode {
						invigilatorID := 0
						if withInvigilators {
							invigilator, err := p.invigilatorForRoomAtTime(ctx, roomForAncode.RoomName, start)
							if err != nil {
								log.Error().Err(err).Int("ancode", exam.Ancode).Str("room", roomForAncode.RoomName).
									Msg("cannot get invigilator for room")
								return nil, err
							}
							if invigilator == nil {
								return nil, apierr.Newf(apierr.CodeInvalidInput, "Für Raum %s am %s (Ancode %d) ist keine Aufsicht geplant. Erst die Aufsichten neu generieren oder ergänzen, dann mit Aufsichten übertragen.", roomForAncode.RoomName, slotLabelDE(start), exam.Ancode)
							}
							invigilatorID = invigilator.ID
						}

						roomName := roomForAncode.RoomName
						if strings.HasPrefix(roomName, "ONLINE") {
							roomName = "ONLINE"
						}

						roomNameWithDuration := roomNameWithDuration{
							name:     roomName,
							duration: roomForAncode.Duration,
						}

						roomWithDuration, ok := roomsMap[roomNameWithDuration]
						if !ok {
							roomWithDuration = make([]*model.ZPAExamPlanRoom, 0, 1)
						}
						roomsMap[roomNameWithDuration] = append(roomWithDuration, &model.ZPAExamPlanRoom{
							RoomName:      roomName,
							InvigilatorID: invigilatorID,
							Duration:      roomForAncode.Duration,
							IsReserve:     roomForAncode.Reserve,
							StudentCount:  len(roomForAncode.StudentsInRoom),
							IsHandicap:    roomForAncode.Handicap,
						})
					}

					mergeRooms := func(roomWithSameDuration []*model.ZPAExamPlanRoom) []*model.ZPAExamPlanRoom {
						for i := 0; i < len(roomWithSameDuration); i++ {
							current := roomWithSameDuration[i]
							if current == nil {
								continue
							}
							for j := i + 1; j < len(roomWithSameDuration); j++ {
								other := roomWithSameDuration[j]
								if other == nil {
									continue
								}
								if current.IsHandicap && other.IsHandicap ||
									!current.IsHandicap && !other.IsHandicap {
									log.Debug().Int("ancode", exam.Ancode).Str("room", current.RoomName).Msg("found rooms to merge")
									roomWithSameDuration[i].StudentCount += other.StudentCount
									roomWithSameDuration[i].IsReserve = false
									roomWithSameDuration[j] = nil
								}
							}
						}

						rooms := make([]*model.ZPAExamPlanRoom, 0)
						for _, room := range roomWithSameDuration {
							if room != nil {
								rooms = append(rooms, room)
							}
						}
						return rooms
					}
					rooms = make([]*model.ZPAExamPlanRoom, 0, len(roomsForAncode))
					for _, roomWithSameDuration := range roomsMap {
						if len(roomWithSameDuration) == 0 {
							continue
						}
						if len(roomWithSameDuration) == 1 {
							rooms = append(rooms, roomWithSameDuration...)
						} else {
							log.Debug().Int("ancode", exam.Ancode).Interface("roomWithSameDuration", roomWithSameDuration).Msg("more than one room with same duration")
							rooms = append(rooms, mergeRooms(roomWithSameDuration)...)
						}
					}
				}
			}
		}

		exams = append(exams, &model.ZPAExamPlan{
			Semester:             p.semester,
			AnCode:               exam.ZpaExam.AnCode,
			Date:                 start.Format("02.01.2006"),
			Time:                 start.Format("15:04"),
			StudentCount:         exam.StudentRegsCount,
			ReserveInvigilatorID: reserveInvigilatorID,
			Rooms:                rooms,
		})
	}

	// publish - additionalExams (publish-only entries from the DB)
	additionalExams, err := p.additionalExamPlans(ctx)
	if err != nil {
		log.Error().Err(err).Msg("cannot get additional exams")
		return nil, err
	}
	for _, exam := range additionalExams {
		reporter.Printf("zusätzliche Prüfung: Ancode %d am %s um %s", exam.AnCode, exam.Date, exam.Time)
		exams = append(exams, exam)
	}

	if upload {
		// post to ZPA
		reporter.Step(fmt.Sprintf("übertrage %d Prüfungen ins ZPA", len(exams)))
		status, body, postErr := p.zpa.client.PostExams(exams)
		if postErr != nil {
			// a rejected upload (non-2xx) or a transport error: surface ZPA's
			// response as an error so it is not mistaken for success — both in the
			// CLI and, via the streaming reporter, in the GUI.
			log.Error().Err(postErr).Str("status", status).Msg("error while posting exams on zpa")
			if msg := strings.TrimSpace(string(body)); msg != "" {
				reporter.Warnf("Antwort des ZPA: %s", msg)
			}
			reporter.StopProgressFail(fmt.Sprintf("Die Übertragung ins ZPA ist fehlgeschlagen (%s). Prüfe mit der ZPA-Validierung, was im ZPA steht, bevor du es erneut versuchst.", status))
			return exams, fmt.Errorf("Übertragung ins ZPA fehlgeschlagen: %w", postErr)
		}

		log.Info().Str("status", status).Msg("exams posted to zpa")
		reporter.StopProgress(fmt.Sprintf("%d Prüfungen ins ZPA übertragen (%s)", len(exams), status))
		reporter.Println(string(body))

		scope := "exams"
		if withInvigilators {
			scope = "exams-rooms-invigilators"
		} else if withRooms {
			scope = "exams-rooms"
		}
		p.logSync(ctx, &model.SyncLogEntry{
			Operation: "zpa-upload-plan-" + scope,
			Label:     "Prüfungsplan ins ZPA hochgeladen (" + what + ")",
			Direction: "upload",
			System:    "ZPA",
			OK:        true,
			Summary:   fmt.Sprintf("%d Prüfungen hochgeladen (%s)", len(exams), what),
		})
		p.recordZPAPlanUpload(ctx, scope, withRooms, exams, reporter)
		p.markCondition(ctx, uploadPlanCondition(withRooms, withInvigilators, p.conditionDone(ctx, condDraftSent)))
	} else {
		reporter.StopProgress(fmt.Sprintf("Probelauf: %d Prüfungen zusammengestellt, nichts übertragen", len(exams)))
	}

	return exams, err
}
